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
		"$d.Token":                "d.Token",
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

	if !base.matches(mk("GET", "https://api.crm.chamshare.cn/daySign?x=1#frag")) {
		t.Error("应命中:域名一致,忽略 query/fragment")
	}
	if !base.matches(mk("GET", "https://API.CRM.CHAMSHARE.CN:443/daySign")) {
		t.Error("应命中:忽略大小写与端口")
	}
	if base.matches(mk("GET", "https://other.example.com/daySign")) {
		t.Error("不应命中:域名不同")
	}

	disabled := base
	disabled.Enabled = false
	if disabled.matches(mk("GET", "https://api.crm.chamshare.cn/x")) {
		t.Error("禁用的规则不应命中")
	}

	withPath := base
	withPath.Path = "/daySign"
	if !withPath.matches(mk("POST", "https://api.crm.chamshare.cn/daySign?a=b")) {
		t.Error("应命中:path 精确匹配且忽略 query")
	}
	if withPath.matches(mk("POST", "https://api.crm.chamshare.cn/daySign/extra")) {
		t.Error("不应命中:path 是精确匹配,不是前缀")
	}

	withMethod := base
	withMethod.Method = "POST"
	if withMethod.matches(mk("GET", "https://api.crm.chamshare.cn/x")) {
		t.Error("不应命中:方法不符")
	}
	if !withMethod.matches(mk("post", "https://api.crm.chamshare.cn/x")) {
		t.Error("应命中:方法忽略大小写")
	}
}

func TestExtract(t *testing.T) {
	// 请求头
	req, _ := http.NewRequest("POST", "https://api.crm.chamshare.cn/daySign", nil)
	req.Header.Set("X-App-Token", "tok-123")
	if v, err := extractFromRequest(Rule{Source: SourceRequestHeader, Key: "X-App-Token"}, req); err != nil || v != "tok-123" {
		t.Errorf("请求头提取 = %q, %v", v, err)
	}

	// 请求 JSON body
	jreq, _ := http.NewRequest("POST", "https://x/y", strings.NewReader(`{"data":{"list":[{"token":"jtok"}]}}`))
	if v, err := extractFromRequest(Rule{Source: SourceRequestJSON, Key: "body.data.list[0].token"}, jreq); err != nil || v != "jtok" {
		t.Errorf("请求 JSON 提取 = %q, %v", v, err)
	}
	// body 应已复位,可再次读取
	if b, _ := io.ReadAll(jreq.Body); len(b) == 0 {
		t.Error("请求 body 未复位")
	}

	// 请求表单 body
	freq, _ := http.NewRequest("POST", "https://x/y", strings.NewReader("a=1&token=ftok&b=2"))
	if v, err := extractFromRequest(Rule{Source: SourceRequestForm, Key: "token"}, freq); err != nil || v != "ftok" {
		t.Errorf("请求表单提取 = %q, %v", v, err)
	}

	// 响应 JSON body
	resp := &http.Response{
		Header: http.Header{},
		Body:   io.NopCloser(strings.NewReader(`{"d":{"Token":"rtok"}}`)),
	}
	if v, err := extractFromResponse(Rule{Source: SourceResponseJSON, Key: "d.Token"}, resp); err != nil || v != "rtok" {
		t.Errorf("响应 JSON 提取 = %q, %v", v, err)
	}
}

// tokenSink 返回一个记录收到的 webhook token 的测试服务器和一个读取通道。
func tokenSink(t *testing.T) (*httptest.Server, <-chan string) {
	t.Helper()
	ch := make(chan string, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p struct {
			Token string `json:"token"`
		}
		_ = json.NewDecoder(r.Body).Decode(&p)
		ch <- p.Token
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)
	return srv, ch
}

func waitToken(t *testing.T, ch <-chan string) string {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(3 * time.Second):
		t.Fatal("超时:未收到 webhook 回传")
		return ""
	}
}

func proxyClient(t *testing.T, proxyAddr string, tlsCfg *tls.Config) *http.Client {
	t.Helper()
	pu, _ := url.Parse("http://" + proxyAddr)
	return &http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{
			Proxy:           http.ProxyURL(pu),
			TLSClientConfig: tlsCfg,
		},
	}
}

// 纯 HTTP:验证代理 + 规则命中(请求头)+ webhook 回传 + 去重。
func TestEngineHTTP(t *testing.T) {
	sink, ch := tokenSink(t)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(upstream.Close)
	upHost := strings.TrimPrefix(upstream.URL, "http://") // 127.0.0.1:port

	captured := make(chan CaptureEvent, 8)
	e := New(Options{
		Addr: "127.0.0.1:0",
		Rules: []Rule{{
			ID: "t", Name: "test", Domain: hostOnly(upHost),
			Source: SourceRequestHeader, Key: "X-App-Token",
			Webhook: sink.URL, Enabled: true,
		}},
		OnCapture: func(ev CaptureEvent) { captured <- ev },
	})
	// 用随机端口:直接监听拿到实际地址
	startOnRandomPort(t, e)
	t.Cleanup(func() { _ = e.Stop() })

	cl := proxyClient(t, e.Addr(), nil)

	do := func(tok string) {
		req, _ := http.NewRequest("GET", upstream.URL+"/daySign", nil)
		req.Header.Set("X-App-Token", tok)
		resp, err := cl.Do(req)
		if err != nil {
			t.Fatalf("请求失败: %v", err)
		}
		resp.Body.Close()
	}

	do("tok-1")
	if got := waitToken(t, ch); got != "tok-1" {
		t.Fatalf("webhook token = %q, 期望 tok-1", got)
	}
	if ev := <-captured; !ev.WebhookOK || ev.Token != "tok-1" {
		t.Fatalf("capture 事件异常: %+v", ev)
	}

	// 相同 token:应被去重,不再回传
	do("tok-1")
	select {
	case got := <-ch:
		t.Fatalf("去重失败,又收到 %q", got)
	case <-time.After(400 * time.Millisecond):
	}

	// 新 token:应再次回传
	do("tok-2")
	if got := waitToken(t, ch); got != "tok-2" {
		t.Fatalf("webhook token = %q, 期望 tok-2", got)
	}
}

// HTTPS MITM:验证用自建 CA 动态签证书解密,并从响应 JSON 提取 token。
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
		t.Fatalf("生成 CA 失败: %v", err)
	}

	e := New(Options{
		Addr:        "127.0.0.1:0",
		CA:          ca,
		UpstreamTLS: &tls.Config{InsecureSkipVerify: true}, // 接受 httptest 自签上游
		Rules: []Rule{{
			ID: "m", Name: "mitm", Domain: hostOnly(upHost),
			Source: SourceResponseJSON, Key: "d.token",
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
	if got := waitToken(t, ch); got != "mitm-abc" {
		t.Fatalf("webhook token = %q, 期望 mitm-abc", got)
	}
}

func startOnRandomPort(t *testing.T, e *Engine) {
	t.Helper()
	if err := e.Start(); err != nil {
		t.Fatalf("启动代理失败: %v", err)
	}
}
