package scraper

import (
	"bytes"
	"compress/gzip"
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
	base := Rule{Domain: "api.example.com", Enabled: true}
	mk := func(method, rawurl string) *http.Request {
		r, _ := http.NewRequest(method, rawurl, nil)
		return r
	}
	if !base.matches(mk("GET", "https://api.example.com/api/sign?x=1#f")) {
		t.Error("应命中:域名一致,忽略 query/fragment")
	}
	if !base.matches(mk("GET", "https://API.EXAMPLE.COM:443/api/sign")) {
		t.Error("应命中:忽略大小写与端口")
	}
	if base.matches(mk("GET", "https://other.example.com/api/sign")) {
		t.Error("不应命中:域名不同")
	}
	wp := base
	wp.Path = "/api/sign"
	if wp.matches(mk("POST", "https://api.example.com/api/sign/extra")) {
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
			Token  string            `json:"token"` // 已废弃:断言它必须为空,防止顶层主值被改回来
			Values map[string]string `json:"values"`
		}
		_ = json.NewDecoder(r.Body).Decode(&p)
		if p.Token != "" {
			t.Errorf("webhook 不应再有顶层 token 字段,实际 %q", p.Token)
		}
		if p.Values == nil {
			p.Values = map[string]string{}
		}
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
			Fields:  []Field{{Name: "token", Source: SourceRequestHeader, Key: "X-App-Token", Primary: true}},
			Webhook: sink.URL, Enabled: true,
		}},
	})
	startOnRandomPort(t, e)
	t.Cleanup(func() { _ = e.Stop() })
	cl := proxyClient(t, e.Addr(), nil)

	do := func(tok string) {
		req, _ := http.NewRequest("GET", upstream.URL+"/api/sign", nil)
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
	if v := waitWebhook(t, ch)["token"]; v != "tok-1" {
		t.Fatalf("token = %q,期望 tok-1", v)
	}
	do("tok-1") // 相同 -> 去重
	select {
	case got := <-ch:
		t.Fatalf("去重失败,又收到 %v", got)
	case <-time.After(400 * time.Millisecond):
	}
	do("tok-2") // 新值 -> 再回传
	if v := waitWebhook(t, ch)["token"]; v != "tok-2" {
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
	if v["token"] != "yes" || v["mallId"] != "10024" {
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

	req, _ := http.NewRequest("GET", upstream.URL+"/api/sign", nil)
	req.Header.Set("X-App-Token", "tok-1")
	resp, err := cl.Do(req)
	if err != nil {
		t.Fatalf("请求失败: %v", err)
	}
	resp.Body.Close()

	v := waitWebhook(t, ch)
	if v["token"] != "tok-1" || v["accountId"] != "user-01" {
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
	if v := waitWebhook(t, ch)["token"]; v != "mitm-abc" {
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
			ID: "mix", Name: "混合来源", Domain: hostOnly(upHost),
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
	if v["token"] != "req-token-xyz" {
		t.Fatalf("token 应取自请求体 = %q,期望 req-token-xyz", v["token"])
	}
	if v["nickName"] != "小明" || v["mobile"] != "13800000000" || v["cardNo"] != "VIP888" {
		t.Fatalf("响应体字段不对: %v", v)
	}
	if v["mallId"] != "10024" {
		t.Fatalf("条件值应回传 mallId=10024,实际 %q", v["mallId"])
	}
}

// gzip 响应:服务端按 Accept-Encoding 返回压缩 JSON 时，response.json 仍要取到值。
// 转发给客户端的 body 必须保持压缩原样，由客户端自己解压。
func TestEngineGzipResponse(t *testing.T) {
	sink, ch := tokenSink(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var buf bytes.Buffer
		zw := gzip.NewWriter(&buf)
		_, _ = zw.Write([]byte(`{"d":{"token":"gz-token-1"}}`))
		_ = zw.Close()
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Encoding", "gzip")
		_, _ = w.Write(buf.Bytes())
	}))
	t.Cleanup(upstream.Close)
	upHost := strings.TrimPrefix(upstream.URL, "http://")

	e := New(Options{
		Addr: "127.0.0.1:0",
		Rules: []Rule{{
			ID: "gz", Name: "gzip", Domain: hostOnly(upHost),
			Fields:  []Field{{Name: "token", Source: SourceResponseJSON, Key: "d.token"}},
			Webhook: sink.URL, Enabled: true,
		}},
	})
	startOnRandomPort(t, e)
	t.Cleanup(func() { _ = e.Stop() })

	// 关掉 Transport 的自动解压,模拟真实客户端(自带 Accept-Encoding: gzip)。
	pu, _ := url.Parse("http://" + e.Addr())
	cl := &http.Client{Timeout: 5 * time.Second,
		Transport: &http.Transport{Proxy: http.ProxyURL(pu), DisableCompression: true}}
	req, _ := http.NewRequest("GET", upstream.URL+"/api/user", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	resp, err := cl.Do(req)
	if err != nil {
		t.Fatalf("请求失败: %v", err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()

	if v := waitWebhook(t, ch)["token"]; v != "gz-token-1" {
		t.Fatalf("压缩响应也应取到 token,实际 %q", v)
	}
	// goproxy 默认会删掉客户端的 Accept-Encoding,由 Transport 自己协商并透明解压,
	// 同时去掉 Content-Encoding。所以客户端这里拿到的是明文,且内容完整。
	if ce := resp.Header.Get("Content-Encoding"); ce != "" {
		t.Fatalf("代理应已解压并去掉 Content-Encoding,实际 %q", ce)
	}
	if !strings.Contains(string(raw), "gz-token-1") {
		t.Fatalf("客户端应收到完整响应,实际: %s", raw)
	}
}

// 超大响应体:不缓存、不取值，但必须原样转发，不能截断或卡住。
func TestEngineOversizedResponseForwardedIntact(t *testing.T) {
	size := maxExtractBody + 1024
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(bytes.Repeat([]byte("x"), size))
	}))
	t.Cleanup(upstream.Close)
	upHost := strings.TrimPrefix(upstream.URL, "http://")

	captured := 0
	e := New(Options{
		Addr: "127.0.0.1:0",
		Rules: []Rule{{
			ID: "big", Name: "big", Domain: hostOnly(upHost),
			Fields:  []Field{{Name: "token", Source: SourceResponseJSON, Key: "d.token"}},
			Enabled: true,
		}},
		OnCapture: func(CaptureEvent) { captured++ },
	})
	startOnRandomPort(t, e)
	t.Cleanup(func() { _ = e.Stop() })

	cl := proxyClient(t, e.Addr(), nil)
	resp, err := cl.Get(upstream.URL + "/big")
	if err != nil {
		t.Fatalf("请求失败: %v", err)
	}
	n, err := io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatalf("读取响应失败: %v", err)
	}
	if n != int64(size) {
		t.Fatalf("超限响应应完整转发,期望 %d 字节,实际 %d", size, n)
	}
	if captured != 0 {
		t.Fatalf("超限响应不应触发抓取,实际 %d 次", captured)
	}
}

// Windows 的 reg query 输出解析。没有 Windows 机器时这部分最容易写错，
// 这里按 reg.exe 的真实输出格式固化下来（解析逻辑本身与平台无关）。
func TestRegQueryParsing(t *testing.T) {
	enabled := "\r\nHKEY_CURRENT_USER\\Software\\Microsoft\\Windows\\CurrentVersion\\Internet Settings\r\n" +
		"    ProxyEnable    REG_DWORD    0x1\r\n\r\n"
	disabled := "\r\nHKEY_CURRENT_USER\\Software\\Microsoft\\Windows\\CurrentVersion\\Internet Settings\r\n" +
		"    ProxyEnable    REG_DWORD    0x0\r\n\r\n"
	// 0x10 曾经会被 strings.Contains(out, "0x1") 误判成「已开启」。
	sixteen := "    ProxyEnable    REG_DWORD    0x10\r\n"

	if !regDWORDIsOne(enabled) {
		t.Error("0x1 应判为已开启")
	}
	if regDWORDIsOne(disabled) {
		t.Error("0x0 应判为未开启")
	}
	if regDWORDIsOne(sixteen) {
		t.Error("0x10 不应判为已开启")
	}
	if regDWORDIsOne("") {
		t.Error("空输出(键不存在)应判为未开启")
	}

	server := "\r\nHKEY_CURRENT_USER\\Software\\Microsoft\\Windows\\CurrentVersion\\Internet Settings\r\n" +
		"    ProxyServer    REG_SZ    127.0.0.1:18789\r\n\r\n"
	if got := regSZValue(server); got != "127.0.0.1:18789" {
		t.Errorf("代理地址 = %q,期望 127.0.0.1:18789", got)
	}
	if got := regSZValue(""); got != "" {
		t.Errorf("空输出应返回空串,实际 %q", got)
	}
}

// 去重由"主值"控制:没有任何字段设为主值时，相同的值也每次都回传;
// 有主值时，主值不变则去重、主值变了才再发。
func TestEnginePrimaryDedup(t *testing.T) {
	sink, ch := tokenSink(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(upstream.Close)
	upHost := strings.TrimPrefix(upstream.URL, "http://")

	// 无主值：token 字段不设 Primary。
	e := New(Options{
		Addr: "127.0.0.1:0",
		Rules: []Rule{{
			ID: "np", Name: "noprimary", Domain: hostOnly(upHost),
			Fields:  []Field{{Name: "token", Source: SourceRequestHeader, Key: "X-App-Token"}},
			Webhook: sink.URL, Enabled: true,
		}},
	})
	startOnRandomPort(t, e)
	t.Cleanup(func() { _ = e.Stop() })
	cl := proxyClient(t, e.Addr(), nil)

	do := func(tok string) {
		req, _ := http.NewRequest("GET", upstream.URL+"/api/sign", nil)
		req.Header.Set("X-App-Token", tok)
		resp, err := cl.Do(req)
		if err != nil {
			t.Fatalf("请求失败: %v", err)
		}
		resp.Body.Close()
	}

	// 无主值：同一个值连发两次，两次都应回传。
	do("same")
	if v := waitWebhook(t, ch)["token"]; v != "same" {
		t.Fatalf("第一次应回传 same，实际 %q", v)
	}
	do("same")
	if v := waitWebhook(t, ch)["token"]; v != "same" {
		t.Fatalf("无主值时相同值也应再次回传，实际 %q", v)
	}

	// 改成有主值后：相同值去重，不同值才发。
	e.SetRules([]Rule{{
		ID: "np", Name: "noprimary", Domain: hostOnly(upHost),
		Fields:  []Field{{Name: "token", Source: SourceRequestHeader, Key: "X-App-Token", Primary: true}},
		Webhook: sink.URL, Enabled: true,
	}})
	do("p1")
	if v := waitWebhook(t, ch)["token"]; v != "p1" {
		t.Fatalf("主值首次应回传 p1，实际 %q", v)
	}
	do("p1") // 主值不变 -> 去重
	select {
	case got := <-ch:
		t.Fatalf("主值不变不应回传，却收到 %v", got)
	case <-time.After(400 * time.Millisecond):
	}
	do("p2") // 主值变了 -> 回传
	if v := waitWebhook(t, ch)["token"]; v != "p2" {
		t.Fatalf("主值变化应回传 p2，实际 %q", v)
	}
}
