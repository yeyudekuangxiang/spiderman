package scraper

import (
	"context"
	"crypto/tls"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/elazarl/goproxy"
)

// Engine 持有规则 + CA + 代理,负责拦截流量、抓取 token、去重、回传 webhook
// 并通知前端。面向单实例桌面应用设计。
type Engine struct {
	mu       sync.RWMutex
	rules    []Rule
	lastSent map[string]string // ruleID -> 上次已处理的值,用于去重

	ca          tls.Certificate
	caPath      string
	upstreamTLS *tls.Config // 连上游时的 TLS 配置;nil=默认校验。主要给测试用。

	onCapture func(CaptureEvent)
	webhookCl *http.Client

	addr    string
	srv     *http.Server
	running bool
	log     *slog.Logger
}

// Options 构造 Engine 的参数。
type Options struct {
	CA          tls.Certificate
	CAPath      string
	Rules       []Rule
	Addr        string // 监听地址,默认 127.0.0.1:8888
	OnCapture   func(CaptureEvent)
	Logger      *slog.Logger
	UpstreamTLS *tls.Config // 可选,连上游的 TLS 配置
}

// New 创建 Engine(不启动监听)。
func New(opts Options) *Engine {
	addr := opts.Addr
	if addr == "" {
		addr = "127.0.0.1:8888"
	}
	lg := opts.Logger
	if lg == nil {
		lg = slog.Default()
	}
	return &Engine{
		rules:       opts.Rules,
		lastSent:    map[string]string{},
		ca:          opts.CA,
		caPath:      opts.CAPath,
		upstreamTLS: opts.UpstreamTLS,
		onCapture:   opts.OnCapture,
		webhookCl:   &http.Client{Timeout: 10 * time.Second},
		addr:        addr,
		log:         lg,
	}
}

// SetRules 原子替换规则并清空去重缓存。
func (e *Engine) SetRules(rules []Rule) {
	e.mu.Lock()
	e.rules = rules
	e.lastSent = map[string]string{}
	e.mu.Unlock()
}

// Rules 返回当前规则的副本。
func (e *Engine) Rules() []Rule {
	e.mu.RLock()
	defer e.mu.RUnlock()
	out := make([]Rule, len(e.rules))
	copy(out, e.rules)
	return out
}

func (e *Engine) Addr() string   { return e.addr }
func (e *Engine) CAPath() string { return e.caPath }

func (e *Engine) Running() bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.running
}

// Start 启动代理监听。幂等:已在运行则直接返回 nil。端口占用等错误同步返回。
func (e *Engine) Start() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.running {
		return nil
	}
	ln, err := net.Listen("tcp", e.addr)
	if err != nil {
		return err
	}
	e.addr = ln.Addr().String() // 记录实际地址(Addr 为 :0 时拿到随机端口)

	proxy := goproxy.NewProxyHttpServer()
	proxy.Logger = noopLogger{}
	if e.upstreamTLS != nil {
		proxy.Tr.TLSClientConfig = e.upstreamTLS
	}
	mitm := &goproxy.ConnectAction{Action: goproxy.ConnectMitm, TLSConfig: goproxy.TLSConfigFromCA(&e.ca)}

	proxy.OnRequest().HandleConnectFunc(func(host string, ctx *goproxy.ProxyCtx) (*goproxy.ConnectAction, string) {
		if e.shouldMITM(host) {
			return mitm, host
		}
		return goproxy.OkConnect, host
	})
	proxy.OnRequest().DoFunc(func(req *http.Request, ctx *goproxy.ProxyCtx) (*http.Request, *http.Response) {
		e.onRequest(req)
		return req, nil
	})
	proxy.OnResponse().DoFunc(func(resp *http.Response, ctx *goproxy.ProxyCtx) *http.Response {
		if resp != nil && resp.Request != nil {
			e.onResponse(resp)
		}
		return resp
	})

	srv := &http.Server{Handler: proxy}
	e.srv = srv
	e.running = true
	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			e.log.Warn("代理监听退出", "err", err)
		}
	}()
	e.log.Info("代理已启动", "addr", e.addr)
	return nil
}

// Stop 停止代理监听。
func (e *Engine) Stop() error {
	e.mu.Lock()
	srv := e.srv
	e.srv = nil
	e.running = false
	e.mu.Unlock()
	if srv == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	e.log.Info("代理已停止", "addr", e.addr)
	return srv.Shutdown(ctx)
}

// shouldMITM 仅对命中某条启用规则域名的 host 做 MITM,其余直接隧道透传,
// 既少打扰其它流量,也避免给无关站点签证书。
func (e *Engine) shouldMITM(host string) bool {
	h := hostOnly(host)
	e.mu.RLock()
	defer e.mu.RUnlock()
	for _, r := range e.rules {
		if r.Enabled && hostOnly(r.Domain) == h {
			return true
		}
	}
	return false
}

func (e *Engine) onRequest(req *http.Request) {
	for _, r := range e.Rules() {
		if !r.Source.isRequestSource() || !r.matches(req) {
			continue
		}
		if val, err := extractFromRequest(r, req); err != nil {
			e.log.Debug("请求未取到值", "rule", r.Name, "err", err)
		} else {
			e.handleToken(r, req, val, func() string { return dumpRequest(req) })
		}
	}
}

func (e *Engine) onResponse(resp *http.Response) {
	req := resp.Request
	for _, r := range e.Rules() {
		if r.Source.isRequestSource() || !r.matches(req) {
			continue
		}
		if val, err := extractFromResponse(r, resp); err != nil {
			e.log.Debug("响应未取到值", "rule", r.Name, "err", err)
		} else {
			e.handleToken(r, req, val, func() string {
				return dumpRequest(req) + "\n\n----- 响应 -----\n" + dumpResponse(resp)
			})
		}
	}
}

// handleToken 去重(同一规则同一值只处理一次),然后异步回传 webhook、通知前端,
// 避免阻塞被拦截的那条请求。
func (e *Engine) handleToken(r Rule, req *http.Request, token string, detail func() string) {
	if token == "" { // 空值不算抓到
		return
	}
	e.mu.Lock()
	if e.lastSent[r.ID] == token { // 相同 token 只处理一次,有新值才再处理
		e.mu.Unlock()
		return
	}
	e.lastSent[r.ID] = token
	e.mu.Unlock()

	d := ""
	if detail != nil {
		d = detail()
	}
	ev := CaptureEvent{
		RuleID:     r.ID,
		RuleName:   r.Name,
		Domain:     r.Domain,
		Source:     r.Source,
		Key:        r.Key,
		Token:      token,
		URL:        req.URL.String(),
		Method:     req.Method,
		Detail:     d,
		CapturedAt: time.Now(),
		Webhook:    r.Webhook,
		WebhookOK:  true,
	}
	go e.dispatch(r, ev)
}

// dispatch 回传 webhook(若配置)并通知前端。
func (e *Engine) dispatch(r Rule, ev CaptureEvent) {
	if r.Webhook != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		err := sendWebhook(ctx, e.webhookCl, r.Webhook, webhookPayload{
			Token: ev.Token, Rule: r.Name, Source: r.Source, URL: ev.URL, CapturedAt: ev.CapturedAt,
		})
		cancel()
		if err != nil {
			ev.WebhookOK = false
			ev.WebhookErr = err.Error()
			e.log.Warn("webhook 回传失败", "rule", r.Name, "err", err)
		} else {
			e.log.Info("webhook 回传成功", "rule", r.Name)
		}
	}
	e.log.Info("抓到 token", "rule", r.Name, "source", r.Source)
	if e.onCapture != nil {
		e.onCapture(ev)
	}
}

// noopLogger 吞掉 goproxy 自带日志(我们用自己的 slog)。
type noopLogger struct{}

func (noopLogger) Printf(string, ...interface{}) {}
