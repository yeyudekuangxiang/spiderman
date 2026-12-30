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
	Running bool   `json:"running"`
	Addr    string `json:"addr"`
	CAReady bool   `json:"caReady"`
	CAPath  string `json:"caPath"`
	CAError string `json:"caError"`
}

// ScraperService 把 scraper.Engine 包装成 Wails 服务,方法暴露给前端调用。
type ScraperService struct {
	mu      sync.Mutex
	app     *application.App
	rules   []scraper.Rule
	ca      tls.Certificate
	caPath  string
	caReady bool
	caErr   string
	addr    string
	engine  *scraper.Engine
}

// NewScraperService 加载规则与 CA(失败不阻塞启动,状态反映在 Status 里)。
func NewScraperService() *ScraperService {
	s := &ScraperService{addr: "127.0.0.1:8888"}
	rules, err := scraper.LoadRules()
	if err != nil {
		rules = scraper.DefaultRules()
	}
	s.rules = rules
	s.loadCALocked()
	return s
}

// SetApp 由 main 在创建 app 后注入,用于抓到 token 时向前端发事件。
func (s *ScraperService) SetApp(app *application.App) {
	s.mu.Lock()
	s.app = app
	s.mu.Unlock()
}

func (s *ScraperService) loadCALocked() {
	ca, path, err := scraper.LoadCA("", "")
	if err != nil {
		s.caReady, s.caErr, s.caPath = false, err.Error(), ""
		return
	}
	s.ca, s.caPath, s.caReady, s.caErr = ca, path, true, ""
}

func (s *ScraperService) statusLocked() Status {
	running := s.engine != nil && s.engine.Running()
	addr := s.addr
	if s.engine != nil {
		addr = s.engine.Addr()
	}
	return Status{Running: running, Addr: addr, CAReady: s.caReady, CAPath: s.caPath, CAError: s.caErr}
}

// GetStatus 返回当前运行状态。
func (s *ScraperService) GetStatus() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.statusLocked()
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
	defer s.mu.Unlock()
	if s.engine != nil && s.engine.Running() {
		return s.statusLocked(), fmt.Errorf("请先停止代理再修改监听地址")
	}
	if addr != "" {
		s.addr = addr
	}
	return s.statusLocked(), nil
}

// StartProxy 启动代理。证书未就绪时拒绝(MITM 需要可信 CA)。
func (s *ScraperService) StartProxy() (Status, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.engine != nil && s.engine.Running() {
		return s.statusLocked(), nil
	}
	if !s.caReady {
		return s.statusLocked(), fmt.Errorf("证书未就绪,请先点【准备证书】: %s", s.caErr)
	}
	e := scraper.New(scraper.Options{
		CA: s.ca, CAPath: s.caPath, Rules: s.rules, Addr: s.addr,
		OnCapture: s.emitCapture,
	})
	if err := e.Start(); err != nil {
		return s.statusLocked(), err
	}
	s.engine = e
	s.addr = e.Addr()
	return s.statusLocked(), nil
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

// InstallCA 运行 mkcert -install 把本地 CA 装进系统信任库,然后重新加载 CA。
func (s *ScraperService) InstallCA() (Status, error) {
	if err := scraper.EnsureMkcertInstalled(); err != nil {
		return s.GetStatus(), err
	}
	s.mu.Lock()
	s.loadCALocked()
	st := s.statusLocked()
	s.mu.Unlock()
	return st, nil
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
