package scraper

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"strings"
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
	upstreamTLS *tls.Config // 连上游时的 TLS 配置;nil=正常校验。主要给测试用。

	onCapture func(CaptureEvent)
	webhookCl *http.Client

	addr    string
	srv     *http.Server
	running bool
	paused  bool
	log     *slog.Logger
}

// DefaultAddr 默认监听地址。端口取一个冷门的高位端口,避免和 Charles(8888)
// 这类常见抓包工具撞上。
const DefaultAddr = "127.0.0.1:18789"

// SetPaused 暂停/恢复抓取。暂停期间代理照常转发流量(网络不受影响),
// 只是不再读取 body、不做命中判断,也就不会抓值和回传。
func (e *Engine) SetPaused(p bool) {
	e.mu.Lock()
	e.paused = p
	e.mu.Unlock()
}

// Paused 当前是否暂停抓取。
func (e *Engine) Paused() bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.paused
}

// Options 构造 Engine 的参数。
type Options struct {
	CA          tls.Certificate
	Rules       []Rule
	Addr        string // 监听地址,默认 DefaultAddr
	OnCapture   func(CaptureEvent)
	Logger      *slog.Logger
	UpstreamTLS *tls.Config // 可选,连上游的 TLS 配置
}

// New 创建 Engine(不启动监听)。
func New(opts Options) *Engine {
	addr := opts.Addr
	if addr == "" {
		addr = DefaultAddr
	}
	lg := opts.Logger
	if lg == nil {
		lg = slog.Default()
	}
	return &Engine{
		rules:       opts.Rules,
		lastSent:    map[string]string{},
		ca:          opts.CA,
		upstreamTLS: opts.UpstreamTLS,
		onCapture:   opts.OnCapture,
		webhookCl:   &http.Client{Timeout: 10 * time.Second},
		addr:        addr,
		log:         lg,
	}
}

// SetRules 原子替换规则。去重记录按规则 ID 保留(仅丢弃已删除规则的),
// 这样编辑某条规则不会导致其它规则重新触发、也不会把相同的值重复回传。
func (e *Engine) SetRules(rules []Rule) {
	e.mu.Lock()
	keep := make(map[string]string, len(rules))
	for _, r := range rules {
		if v, ok := e.lastSent[r.ID]; ok {
			keep[r.ID] = v
		}
	}
	e.rules = rules
	e.lastSent = keep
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

func (e *Engine) Addr() string { return e.addr }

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
	// 显式固定连上游时的 TLS 校验。goproxy 默认那份配置的变量名叫
	// tlsClientSkipVerify,实际内容是空配置(即开启校验),但这名字太容易被后续版本
	// 改成真的跳过校验——我们是中间人,一旦不校验上游证书就等于把被代理的流量
	// 暴露给网络上的第三方,所以这里不依赖它的默认值。
	if e.upstreamTLS != nil {
		proxy.Tr.TLSClientConfig = e.upstreamTLS // 测试里用来连自签名的本地服务
	} else {
		proxy.Tr.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	}
	mitm := &goproxy.ConnectAction{Action: goproxy.ConnectMitm, TLSConfig: goproxy.TLSConfigFromCA(&e.ca)}

	proxy.OnRequest().HandleConnectFunc(func(host string, ctx *goproxy.ProxyCtx) (*goproxy.ConnectAction, string) {
		if e.shouldMITM(host) {
			return mitm, host
		}
		return goproxy.OkConnect, host
	})
	proxy.OnRequest().DoFunc(func(req *http.Request, ctx *goproxy.ProxyCtx) (*http.Request, *http.Response) {
		// 与任何规则都不相干的流量直接放行,连 body 都不读:既省内存,
		// 也避免把上传的大文件整个缓存下来。
		if e.Paused() || !e.anyRuleMatches(req) {
			return req, nil
		}
		body, truncated := readCapped(&req.Body, maxExtractBody)
		if truncated {
			e.log.Warn("请求体超过取值上限,跳过取值", "url", req.URL.String())
			return req, nil
		}
		// 暂存请求体供响应阶段取用(那时请求体已被转发掉)。ProxyCtx 是每请求一个,
		// 不会和同一连接上的其它请求串掉。
		ctx.UserData = body
		e.onRequest(req, body)
		return req, nil
	})
	proxy.OnResponse().DoFunc(func(resp *http.Response, ctx *goproxy.ProxyCtx) *http.Response {
		if resp != nil && resp.Request != nil {
			reqBody, _ := ctx.UserData.([]byte)
			e.onResponse(resp, reqBody)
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
	if e.paused { // 暂停期间不解密任何流量,全部隧道透传
		return false
	}
	for _, r := range e.rules {
		if r.Enabled && hostOnly(r.Domain) == h {
			return true
		}
	}
	return false
}

// anyRuleMatches 是否有启用的规则命中这个请求(只看域名/路径/方法,不取值)。
// 用来在读 body 之前先把无关流量挡掉。
func (e *Engine) anyRuleMatches(req *http.Request) bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	for _, r := range e.rules {
		if r.matches(req) {
			return true
		}
	}
	return false
}

// ruleUsesResponse 规则是否涉及响应来源。涉及则在 onResponse 阶段评估(那时请求
// 与响应都在手),否则在 onRequest 阶段评估(请求头与请求体都可用)。
func ruleUsesResponse(r Rule) bool {
	for _, c := range r.Conditions {
		if c.Source.needsResponse() {
			return true
		}
	}
	for _, f := range r.Fields {
		if f.Source.needsResponse() {
			return true
		}
	}
	return false
}

// onRequest 在请求阶段评估仅依赖请求的规则。body 由调用方读出并传入
// (响应阶段已拿不到请求体,所以读取统一放在 DoFunc 里)。
func (e *Engine) onRequest(req *http.Request, body []byte) {
	for _, r := range e.Rules() {
		if ruleUsesResponse(r) || !r.matches(req) {
			continue
		}
		e.evaluate(r, evalCtx{req: req, reqBody: body}, func() string { return dumpRequest(req, body) })
	}
}

// onResponse 在响应阶段评估涉及响应的规则。reqBody 是请求阶段暂存下来的请求体,
// 响应体在这里按需读出一次。
func (e *Engine) onResponse(resp *http.Response, reqBody []byte) {
	req := resp.Request
	var respBody []byte
	read := false
	for _, r := range e.Rules() {
		if !ruleUsesResponse(r) || !r.matches(req) {
			continue
		}
		if !read {
			read = true
			raw, truncated := readCapped(&resp.Body, maxExtractBody)
			if truncated {
				e.log.Warn("响应体超过取值上限,跳过取值", "url", req.URL.String())
				return
			}
			// 多数情况下 goproxy 会删掉客户端的 Accept-Encoding,由 Transport 自行
			// 协商并透明解压,这里拿到的已是明文。但服务端也可能不管有没有要求就压着返回,
			// 所以仍按 Content-Encoding 兜底解压一份副本用于取值(不动转发的 body)。
			respBody = decodeBody(resp.Header, raw)
		}
		e.evaluate(r, evalCtx{req: req, reqBody: reqBody, resp: resp, respBody: respBody}, func() string {
			return dumpRequest(req, reqBody) + "\n\n----- 响应 -----\n" + dumpResponse(resp, respBody)
		})
	}
}

// evaluate 判断条件 -> 取所有字段 -> 去重 -> 异步回传/通知。
// 条件任一不满足、或任一字段取不到(空值不算抓到)则跳过。
func (e *Engine) evaluate(r Rule, ctx evalCtx, detail func() string) {
	values := make(map[string]string, len(r.Conditions)+len(r.Fields))

	for _, c := range r.Conditions {
		v, ok := ctx.extract(c.Source, c.Key)
		if !ok || v != c.Equals {
			return // 条件不满足,不命中
		}
		name := c.Name
		if name == "" {
			name = c.Key
		}
		values[name] = v
	}

	if len(r.Fields) == 0 {
		return
	}
	primary := ""
	for _, f := range r.Fields {
		v, ok := ctx.extract(f.Source, f.Key)
		if (!ok || v == "") && !f.AllowEmpty { // 取不到/空值:除非该字段勾了"允许为空",否则整条不命中
			return
		}
		values[f.Name] = v // 允许为空时 v 为空串,照样带上一起回传
		if strings.EqualFold(f.Name, "token") {
			primary = v
		}
	}
	if primary == "" {
		primary = values[r.Fields[0].Name]
	}

	// 去重:所有值的组合变了才算新的一次。
	sig, _ := json.Marshal(values)
	e.mu.Lock()
	if e.lastSent[r.ID] == string(sig) {
		e.mu.Unlock()
		return
	}
	e.lastSent[r.ID] = string(sig)
	e.mu.Unlock()

	d := ""
	if detail != nil {
		d = detail()
	}
	ev := CaptureEvent{
		RuleID:     r.ID,
		RuleName:   r.Name,
		Domain:     r.Domain,
		Token:      primary,
		Values:     values,
		URL:        ctx.req.URL.String(),
		Method:     ctx.req.Method,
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
			Rule: r.Name, URL: ev.URL, CapturedAt: ev.CapturedAt,
			Token: ev.Token, Values: ev.Values,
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
	e.log.Info("抓到值", "rule", r.Name, "fields", len(ev.Values))
	if e.onCapture != nil {
		e.onCapture(ev)
	}
}

// noopLogger 吞掉 goproxy 自带日志(我们用自己的 slog)。
type noopLogger struct{}

func (noopLogger) Printf(string, ...interface{}) {}
