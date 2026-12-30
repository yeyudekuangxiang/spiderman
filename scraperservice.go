package main

import (
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"fmt"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/yeyudekuangxiang/spiderman/internal/scraper"
)

// Status 是前端展示用的运行状态。
type Status struct {
	Running   bool   `json:"running"`
	Addr      string `json:"addr"`
	CATrusted bool   `json:"caTrusted"`
	CAPath    string `json:"caPath"`
	Error     string `json:"error,omitempty"`
}

// ScraperService 把 scraper.Engine 包装成 Wails 服务,方法暴露给前端调用。
type ScraperService struct {
	mu     sync.Mutex
	app    *application.App
	rules  []scraper.Rule
	ca     tls.Certificate
	caPath string
	caErr  string // 生成/加载 CA 时的错误(罕见,比如磁盘不可写)
	addr   string
	engine *scraper.Engine
}

// NewScraperService 加载规则,并加载或生成持久化 CA。
func NewScraperService() *ScraperService {
	s := &ScraperService{addr: "127.0.0.1:8888"}
	rules, err := scraper.LoadRules()
	if err != nil {
		rules = scraper.DefaultRules()
	}
	s.rules = rules

	ca, path, err := scraper.LoadOrCreateCA()
	if err != nil {
		s.caErr = err.Error()
	} else {
		s.ca, s.caPath = ca, path
	}
	return s
}

// SetApp 由 main 在创建 app 后注入,用于抓到 token 时向前端发事件。
func (s *ScraperService) SetApp(app *application.App) {
	s.mu.Lock()
	s.app = app
	s.mu.Unlock()
}

// GetStatus 返回当前运行状态(含 CA 是否已被系统信任)。
func (s *ScraperService) GetStatus() Status {
	s.mu.Lock()
	st := Status{
		Running: s.engine != nil && s.engine.Running(),
		Addr:    s.addr,
		CAPath:  s.caPath,
		Error:   s.caErr,
	}
	if s.engine != nil {
		st.Addr = s.engine.Addr()
	}
	s.mu.Unlock()

	// 信任检测要起子进程,放在锁外做,避免卡住其它方法。
	if trusted, err := scraper.IsCATrusted(); err == nil {
		st.CATrusted = trusted
	}
	return st
}

// GetRules 返回全部规则。
func (s *ScraperService) GetRules() []scraper.Rule {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rulesCopyLocked()
}

func (s *ScraperService) rulesCopyLocked() []scraper.Rule {
	out := make([]scraper.Rule, len(s.rules))
	copy(out, s.rules)
	return out
}

// SaveRule 新增或(按 ID)更新一条规则,落盘并同步给运行中的引擎。返回最新列表。
func (s *ScraperService) SaveRule(r scraper.Rule) ([]scraper.Rule, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.ID == "" {
		r.ID = newID()
	}
	found := false
	for i := range s.rules {
		if s.rules[i].ID == r.ID {
			s.rules[i] = r
			found = true
			break
		}
	}
	if !found {
		s.rules = append(s.rules, r)
	}
	if err := scraper.SaveRules(s.rules); err != nil {
		return nil, err
	}
	if s.engine != nil {
		s.engine.SetRules(s.rules)
	}
	return s.rulesCopyLocked(), nil
}

// DeleteRule 删除指定 ID 的规则。返回最新列表。
func (s *ScraperService) DeleteRule(id string) ([]scraper.Rule, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := make([]scraper.Rule, 0, len(s.rules))
	for _, r := range s.rules {
		if r.ID != id {
			kept = append(kept, r)
		}
	}
	s.rules = kept
	if err := scraper.SaveRules(s.rules); err != nil {
		return nil, err
	}
	if s.engine != nil {
		s.engine.SetRules(s.rules)
	}
	return s.rulesCopyLocked(), nil
}

// SetListenAddr 修改监听地址,仅在未运行时允许。
func (s *ScraperService) SetListenAddr(addr string) (Status, error) {
	s.mu.Lock()
	running := s.engine != nil && s.engine.Running()
	if running {
		s.mu.Unlock()
		return s.GetStatus(), fmt.Errorf("请先停止代理再修改监听地址")
	}
	if addr != "" {
		s.addr = addr
	}
	s.mu.Unlock()
	return s.GetStatus(), nil
}

// StartProxy 启动代理。CA 若还没被系统信任,代理仍可启动,但被拦截的 HTTPS 会因
// "证书不被信任"而失败,所以界面会提示先点【信任证书】。
func (s *ScraperService) StartProxy() (Status, error) {
	s.mu.Lock()
	if s.engine != nil && s.engine.Running() {
		s.mu.Unlock()
		return s.GetStatus(), nil
	}
	if s.caErr != "" {
		s.mu.Unlock()
		return s.GetStatus(), fmt.Errorf("CA 不可用: %s", s.caErr)
	}
	e := scraper.New(scraper.Options{
		CA: s.ca, CAPath: s.caPath, Rules: s.rules, Addr: s.addr,
		OnCapture: s.emitCapture,
	})
	if err := e.Start(); err != nil {
		s.mu.Unlock()
		return s.GetStatus(), err
	}
	s.engine = e
	s.addr = e.Addr()
	s.mu.Unlock()
	return s.GetStatus(), nil
}

// StopProxy 停止代理。
func (s *ScraperService) StopProxy() (Status, error) {
	s.mu.Lock()
	e := s.engine
	s.engine = nil
	s.mu.Unlock()
	if e != nil {
		_ = e.Stop()
	}
	return s.GetStatus(), nil
}

// TrustCA 把自建 CA 装进系统信任库(弹系统授权框)。
func (s *ScraperService) TrustCA() (Status, error) {
	s.mu.Lock()
	path, caErr := s.caPath, s.caErr
	s.mu.Unlock()
	if caErr != "" {
		return s.GetStatus(), fmt.Errorf("CA 不可用: %s", caErr)
	}
	if err := scraper.TrustCA(path); err != nil {
		return s.GetStatus(), fmt.Errorf("信任证书失败(可能取消了授权): %w", err)
	}
	return s.GetStatus(), nil
}

// UntrustCA 从系统信任库移除自建 CA(弹系统授权框)。
func (s *ScraperService) UntrustCA() (Status, error) {
	if err := scraper.UntrustCA(); err != nil {
		return s.GetStatus(), fmt.Errorf("移除信任失败(可能取消了授权): %w", err)
	}
	return s.GetStatus(), nil
}

// SetSystemProxy 一键把系统代理指向本工具监听地址。
func (s *ScraperService) SetSystemProxy() (Status, error) {
	s.mu.Lock()
	addr := s.addr
	if s.engine != nil {
		addr = s.engine.Addr()
	}
	s.mu.Unlock()
	if err := scraper.SetSystemProxy(addr); err != nil {
		return s.GetStatus(), fmt.Errorf("设置系统代理失败: %w", err)
	}
	return s.GetStatus(), nil
}

// RestoreSystemProxy 一键关闭系统代理。
func (s *ScraperService) RestoreSystemProxy() (Status, error) {
	if err := scraper.RestoreSystemProxy(); err != nil {
		return s.GetStatus(), fmt.Errorf("还原系统代理失败: %w", err)
	}
	return s.GetStatus(), nil
}

func (s *ScraperService) emitCapture(ev scraper.CaptureEvent) {
	s.mu.Lock()
	app := s.app
	s.mu.Unlock()
	if app != nil {
		app.Event.Emit("token:captured", ev)
	}
}

// newID 生成一个短随机 ID 作为规则标识。
func newID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
