package scraper

import (
	"crypto/tls"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestNormalizeJSONPath(t *testing.T) {
	cases := map[string]string{
		"body.data.list[0].token": "data.list.0.token",
		"data.list[2].token":      "data.list.2.token",
		"$.d.Token":               "d.Token",
		"token":                   "token",
		"a[0][1].b":               "a.0.1.b",
	}
	for in, want := range cases {
		if got := normalizeJSONPath(in); got != want {
			t.Errorf("normalizeJSONPath(%q) = %q, 期望 %q", in, got, want)
		}
	}
}

func TestMatches(t *testing.T) {
	base := Rule{Domain: "api.crm.chamshare.cn", Enabled: true}
	mk := func(method, rawurl string) *http.Request {
		r, _ := http.NewRequest(method, rawurl, nil)
		return r
	}
	if !base.matches(mk("GET", "https://api.crm.chamshare.cn/daySign?x=1#f")) {
		t.Error("应命中:域名一致,忽略 query/fragment")
	}
	if !base.matches(mk("GET", "https://API.CRM.CHAMSHARE.CN:443/daySign")) {
		t.Error("应命中:忽略大小写与端口")
	}
	if base.matches(mk("GET", "https://other.example.com/daySign")) {
		t.Error("不应命中:域名不同")
	}
	wp := base
	wp.Path = "/daySign"
	if wp.matches(mk("POST", "https://api.crm.chamshare.cn/daySign/extra")) {
		t.Error("不应命中:path 精确匹配而非前缀")
	}
}

func TestExtract(t *testing.T) {
	jsonBody := `{"data":{"list":[{"token":"jtok"}]},"MallID":10024}`
	req, _ := http.NewRequest("POST", "https://x/y", strings.NewReader(jsonBody))
	req.Header.Set("X-App-Token", "htok")
	c := evalCtx{req: req, reqBody: []byte(jsonBody)}

	if v, ok := c.extract(SourceRequestHeader, "X-App-Token"); !ok || v != "htok" {
		t.Errorf("请求头 = %q,%v", v, ok)
	}
	if v, ok := c.extract(SourceRequestJSON, "body.data.list[0].token"); !ok || v != "jtok" {
		t.Errorf("请求 JSON = %q,%v", v, ok)
	}
	if v, ok := c.extract(SourceRequestJSON, "MallID"); !ok || v != "10024" {
		t.Errorf("请求 JSON(数字)= %q,%v", v, ok)
	}
	if _, ok := c.extract(SourceRequestHeader, "Missing"); ok {
		t.Error("缺失的头应返回 ok=false")
	}
	fc := evalCtx{reqBody: []byte("a=1&token=ftok")}
	if v, ok := fc.extract(SourceRequestForm, "token"); !ok || v != "ftok" {
		t.Errorf("表单 = %q,%v", v, ok)
	}
	rc := evalCtx{respBody: []byte(`{"d":{"Token":"rtok"}}`)}
	if v, ok := rc.extract(SourceResponseJSON, "d.Token"); !ok || v != "rtok" {
		t.Errorf("响应 JSON = %q,%v", v, ok)
	}
	if v, ok := c.extract(SourceConst, " user-01 "); !ok || v != " user-01 " {
		t.Errorf("固定值应原样返回,得到 %q,%v", v, ok)
	}
	if _, ok := c.extract(SourceConst, ""); ok {
		t.Error("空的固定值应返回 ok=false")
	}
}

func tokenSink(t *testing.T) (*httptest.Server, <-chan map[string]string) {
	t.Helper()
	ch := make(chan map[string]string, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p struct {
			Token  string            `json:"token"`
			Values map[string]string `json:"values"`
		}
		_ = json.NewDecoder(r.Body).Decode(&p)
		if p.Values == nil {
			p.Values = map[string]string{}
		}
		p.Values["_token"] = p.Token
		ch <- p.Values
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)
	return srv, ch
}

func waitWebhook(t *testing.T, ch <-chan map[string]string) map[string]string {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(3 * time.Second):
		t.Fatal("超时:未收到 webhook 回传")
		return nil
	}
}

func proxyClient(t *testing.T, proxyAddr string, tlsCfg *tls.Config) *http.Client {
	t.Helper()
	pu, _ := url.Parse("http://" + proxyAddr)
	return &http.Client{
		Timeout:   5 * time.Second,
		Transport: &http.Transport{Proxy: http.ProxyURL(pu), TLSClientConfig: tlsCfg},
	}
}

func startOnRandomPort(t *testing.T, e *Engine) {
	t.Helper()
	if err := e.Start(); err != nil {
		t.Fatalf("启动代理失败: %v", err)
	}
}

// 纯 HTTP:请求头取 token + webhook 回传 + 去重 + 空值不算。
func TestEngineHTTP(t *testing.T) {
	sink, ch := tokenSink(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(upstream.Close)
	upHost := strings.TrimPrefix(upstream.URL, "http://")

	e := New(Options{
		Addr: "127.0.0.1:0",
		Rules: []Rule{{
			ID: "t", Name: "test", Domain: hostOnly(upHost),
			Fields:  []Field{{Name: "token", Source: SourceRequestHeader, Key: "X-App-Token"}},
			Webhook: sink.URL, Enabled: true,
		}},
	})
	startOnRandomPort(t, e)
	t.Cleanup(func() { _ = e.Stop() })
	cl := proxyClient(t, e.Addr(), nil)

	do := func(tok string) {
		req, _ := http.NewRequest("GET", upstream.URL+"/daySign", nil)
		if tok != "" {
			req.Header.Set("X-App-Token", tok)
		}
		resp, err := cl.Do(req)
		if err != nil {
			t.Fatalf("请求失败: %v", err)
		}
		resp.Body.Close()
	}

	do("tok-1")
	if v := waitWebhook(t, ch)["_token"]; v != "tok-1" {
		t.Fatalf("token = %q,期望 tok-1", v)
	}
	do("tok-1") // 相同 -> 去重
	select {
	case got := <-ch:
		t.Fatalf("去重失败,又收到 %v", got)
	case <-time.After(400 * time.Millisecond):
	}
	do("tok-2") // 新值 -> 再回传
	if v := waitWebhook(t, ch)["_token"]; v != "tok-2" {
		t.Fatalf("token = %q,期望 tok-2", v)
	}
	do("") // 空值不算抓到
	select {
	case got := <-ch:
		t.Fatalf("空值不应回传,却收到 %v", got)
	case <-time.After(400 * time.Millisecond):
	}
}

// 条件判断 + 多字段:请求体 MallID 必须等于 10024 才命中,并同时抓 token 与 mallId。
func TestEngineConditionsAndFields(t *testing.T) {
	sink, ch := tokenSink(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(upstream.Close)
	upHost := strings.TrimPrefix(upstream.URL, "http://")

	e := New(Options{
		Addr: "127.0.0.1:0",
		Rules: []Rule{{
			ID: "c", Name: "cond", Domain: hostOnly(upHost),
			Conditions: []Condition{{Name: "mallId", Source: SourceRequestJSON, Key: "MallID", Equals: "10024"}},
			Fields:     []Field{{Name: "token", Source: SourceRequestHeader, Key: "X-App-Token"}},
			Webhook:    sink.URL, Enabled: true,
		}},
	})
	startOnRandomPort(t, e)
	t.Cleanup(func() { _ = e.Stop() })
	cl := proxyClient(t, e.Addr(), nil)

	post := func(mallID, tok string) {
		req, _ := http.NewRequest("POST", upstream.URL+"/x", strings.NewReader(`{"MallID":`+mallID+`}`))
		req.Header.Set("X-App-Token", tok)
		resp, err := cl.Do(req)
		if err != nil {
			t.Fatalf("请求失败: %v", err)
		}
		resp.Body.Close()
	}

	post("9999", "nope") // 条件不满足 -> 不命中
	select {
	case got := <-ch:
		t.Fatalf("条件不满足不应回传,却收到 %v", got)
	case <-time.After(400 * time.Millisecond):
	}
	post("10024", "yes") // 条件满足 -> 命中,带 token 与 mallId
	v := waitWebhook(t, ch)
	if v["_token"] != "yes" || v["token"] != "yes" || v["mallId"] != "10024" {
		t.Fatalf("回传值不对: %v", v)
	}
}

// 固定值:不查流量,填的 key/value 原样跟着抓到的值一起回传。
func TestEngineConstField(t *testing.T) {
	sink, ch := tokenSink(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(upstream.Close)
	upHost := strings.TrimPrefix(upstream.URL, "http://")

	e := New(Options{
		Addr: "127.0.0.1:0",
		Rules: []Rule{{
			ID: "k", Name: "const", Domain: hostOnly(upHost),
			Fields: []Field{
				{Name: "token", Source: SourceRequestHeader, Key: "X-App-Token"},
				{Name: "accountId", Source: SourceConst, Key: "user-01"},
			},
			Webhook: sink.URL, Enabled: true,
		}},
	})
	startOnRandomPort(t, e)
	t.Cleanup(func() { _ = e.Stop() })
	cl := proxyClient(t, e.Addr(), nil)

	req, _ := http.NewRequest("GET", upstream.URL+"/daySign", nil)
	req.Header.Set("X-App-Token", "tok-1")
	resp, err := cl.Do(req)
	if err != nil {
		t.Fatalf("请求失败: %v", err)
	}
	resp.Body.Close()

	v := waitWebhook(t, ch)
	if v["_token"] != "tok-1" || v["token"] != "tok-1" || v["accountId"] != "user-01" {
		t.Fatalf("回传值不对: %v", v)
	}
}

// HTTPS MITM:自建 CA 动态签证书解密,从响应 JSON 取 token。
func TestEngineMITM(t *testing.T) {
	sink, ch := tokenSink(t)
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"d":{"token":"mitm-abc"}}`)
	}))
	t.Cleanup(upstream.Close)
	upHost := strings.TrimPrefix(upstream.URL, "https://")

	ca, err := GenerateCA()
	if err != nil {
		t.Fatalf("生成 CA: %v", err)
	}
	e := New(Options{
		Addr: "127.0.0.1:0", CA: ca,
		UpstreamTLS: &tls.Config{InsecureSkipVerify: true},
		Rules: []Rule{{
			ID: "m", Name: "mitm", Domain: hostOnly(upHost),
			Fields:  []Field{{Name: "token", Source: SourceResponseJSON, Key: "d.token"}},
			Webhook: sink.URL, Enabled: true,
		}},
	})
	startOnRandomPort(t, e)
	t.Cleanup(func() { _ = e.Stop() })

	cl := proxyClient(t, e.Addr(), &tls.Config{InsecureSkipVerify: true})
	resp, err := cl.Get(upstream.URL + "/api/user/info")
	if err != nil {
		t.Fatalf("HTTPS 请求失败: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(body), "mitm-abc") {
		t.Fatalf("客户端应仍收到完整响应体,实际: %s", body)
	}
	if v := waitWebhook(t, ch)["_token"]; v != "mitm-abc" {
		t.Fatalf("token = %q,期望 mitm-abc", v)
	}
}

// 混合来源:条件与 token 字段取自请求体,其余字段取自响应体。
// 这类规则在响应阶段评估,但请求体已在请求阶段暂存(ctx.UserData),仍能取到。
// 用来锁定"请求体+响应体混合规则抓不到"的回归。
func TestEngineMixedReqResp(t *testing.T) {
	sink, ch := tokenSink(t)
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 读掉请求体,模拟上游消费——响应阶段再想读 req.Body 就是空的了。
		_, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"d":{"nickName":"小明","mobile":"13800000000","cardNo":"VIP888"}}`)
	}))
	t.Cleanup(upstream.Close)
	upHost := strings.TrimPrefix(upstream.URL, "https://")

	ca, err := GenerateCA()
	if err != nil {
		t.Fatalf("生成 CA: %v", err)
	}
	e := New(Options{
		Addr: "127.0.0.1:0", CA: ca,
		UpstreamTLS: &tls.Config{InsecureSkipVerify: true},
		Rules: []Rule{{
			ID: "mix", Name: "静安大悦城", Domain: hostOnly(upHost),
			Conditions: []Condition{{Name: "mallId", Source: SourceRequestJSON, Key: "body.MallId", Equals: "10024"}},
			Fields: []Field{
				{Name: "token", Source: SourceRequestJSON, Key: "body.Header.Token"},
				{Name: "nickName", Source: SourceResponseJSON, Key: "body.d.nickName"},
				{Name: "mobile", Source: SourceResponseJSON, Key: "body.d.mobile"},
				{Name: "cardNo", Source: SourceResponseJSON, Key: "body.d.cardNo"},
			},
			Webhook: sink.URL, Enabled: true,
		}},
	})
	startOnRandomPort(t, e)
	t.Cleanup(func() { _ = e.Stop() })

	cl := proxyClient(t, e.Addr(), &tls.Config{InsecureSkipVerify: true})
	reqBody := `{"MallId":10024,"Header":{"Token":"req-token-xyz"}}`
	resp, err := cl.Post(upstream.URL+"/api/GetUserAndMallCard", "application/json", strings.NewReader(reqBody))
	if err != nil {
		t.Fatalf("HTTPS 请求失败: %v", err)
	}
	resp.Body.Close()

	v := waitWebhook(t, ch)
	if v["_token"] != "req-token-xyz" || v["token"] != "req-token-xyz" {
		t.Fatalf("token 应取自请求体 = %q,期望 req-token-xyz", v["token"])
	}
	if v["nickName"] != "小明" || v["mobile"] != "13800000000" || v["cardNo"] != "VIP888" {
		t.Fatalf("响应体字段不对: %v", v)
	}
	if v["mallId"] != "10024" {
		t.Fatalf("条件值应回传 mallId=10024,实际 %q", v["mallId"])
	}
}
