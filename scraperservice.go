package main

import (
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"strings"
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
	ProxyOn   bool   `json:"proxyOn"` // 系统代理是否已指向本工具
	Error     string `json:"error,omitempty"`
}

// ImportResult 导入规则的结果,供前端决定是否刷新与提示。
type ImportResult struct {
	Rules     []scraper.Rule `json:"rules"`
	Count     int            `json:"count"`
	Cancelled bool           `json:"cancelled"`
}

// ScraperService 把 scraper.Engine 包装成 Wails 服务,方法暴露给前端调用。
type ScraperService struct {
	mu           sync.Mutex
	app          *application.App
	win          *application.WebviewWindow
	rules        []scraper.Rule
	ca           tls.Certificate
	caPath       string
	caErr        string
	addr         string
	engine       *scraper.Engine
	proxySetByUs bool // 本次运行是否由我们设过系统代理(用于关闭时自动还原)
}

// NewScraperService 加载规则,并加载或生成持久化 CA。
func NewScraperService() *ScraperService {
	s := &ScraperService{addr: "127.0.0.1:18789"}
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

// setUI 由 main 注入 app 与主窗口(未导出,不暴露给前端)。
func (s *ScraperService) setUI(app *application.App, win *application.WebviewWindow) {
	s.mu.Lock()
	s.app, s.win = app, win
	s.mu.Unlock()
}

// focusUI 把主窗口带到前台,让随后弹出的系统授权框获得焦点(指纹可直接点)。
func (s *ScraperService) focusUI() {
	s.mu.Lock()
	w := s.win
	s.mu.Unlock()
	if w != nil {
		w.Show()
		w.Focus()
	}
}

// onShutdown 应用关闭时调用:若本次由我们设过系统代理,则自动还原。
func (s *ScraperService) onShutdown() {
	s.mu.Lock()
	setByUs := s.proxySetByUs
	s.mu.Unlock()
	if setByUs {
		_ = scraper.RestoreSystemProxy()
	}
}

// GetStatus 返回当前运行状态(含证书信任、系统代理是否已开)。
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

	// 两个检测都要起子进程,放锁外做。
	if trusted, err := scraper.IsCATrusted(); err == nil {
		st.CATrusted = trusted
	}
	st.ProxyOn = scraper.IsSystemProxyOn(st.Addr)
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
	r.Migrate()
	if r.Name == "" || r.Domain == "" {
		return nil, fmt.Errorf("名称和域名必填")
	}
	if len(r.Fields) == 0 {
		return nil, fmt.Errorf("至少需要一个取值字段")
	}
	for _, f := range r.Fields {
		if f.Name == "" || f.Key == "" {
			return nil, fmt.Errorf("取值字段的名称和 Key 不能为空")
		}
	}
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

// StartProxy 启动代理。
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

// TrustCA 把自建 CA 装进当前用户信任域(弹系统授权框)。
func (s *ScraperService) TrustCA() (Status, error) {
	s.focusUI()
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

// UntrustCA 从当前用户信任域移除自建 CA(弹系统授权框)。
func (s *ScraperService) UntrustCA() (Status, error) {
	s.focusUI()
	if err := scraper.UntrustCA(); err != nil {
		return s.GetStatus(), fmt.Errorf("移除信任失败(可能取消了授权): %w", err)
	}
	return s.GetStatus(), nil
}

// SetSystemProxy 一键把系统代理指向本工具监听地址。
func (s *ScraperService) SetSystemProxy() (Status, error) {
	s.focusUI()
	s.mu.Lock()
	addr := s.addr
	if s.engine != nil {
		addr = s.engine.Addr()
	}
	s.mu.Unlock()
	if err := scraper.SetSystemProxy(addr); err != nil {
		return s.GetStatus(), fmt.Errorf("设置系统代理失败: %w", err)
	}
	s.mu.Lock()
	s.proxySetByUs = true
	s.mu.Unlock()
	return s.GetStatus(), nil
}

// RestoreSystemProxy 一键关闭系统代理。
func (s *ScraperService) RestoreSystemProxy() (Status, error) {
	s.focusUI()
	if err := scraper.RestoreSystemProxy(); err != nil {
		return s.GetStatus(), fmt.Errorf("还原系统代理失败: %w", err)
	}
	s.mu.Lock()
	s.proxySetByUs = false
	s.mu.Unlock()
	return s.GetStatus(), nil
}

// ExportRules 弹出保存对话框,把当前规则写成 JSON。返回所选路径(取消时为空)。
func (s *ScraperService) ExportRules() (string, error) {
	s.focusUI()
	s.mu.Lock()
	data, err := json.MarshalIndent(s.rulesCopyLocked(), "", "  ")
	s.mu.Unlock()
	if err != nil {
		return "", err
	}
	path, err := s.app.Dialog.SaveFile().
		SetMessage("导出规则").
		SetFilename("spiderman-rules.json").
		AddFilter("JSON", "*.json").
		AttachToWindow(s.win).
		PromptForSingleSelection()
	if err != nil {
		return "", err
	}
	if path == "" {
		return "", nil // 用户取消
	}
	if !strings.HasSuffix(strings.ToLower(path), ".json") {
		path += ".json"
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return "", fmt.Errorf("写入失败: %w", err)
	}
	return path, nil
}

// ImportRules 弹出打开对话框,读入规则 JSON 并按 ID 合并(存在则覆盖,否则新增)。
func (s *ScraperService) ImportRules() (ImportResult, error) {
	s.focusUI()
	path, err := s.app.Dialog.OpenFile().
		SetTitle("导入规则").
		CanChooseFiles(true).
		AddFilter("JSON", "*.json").
		AttachToWindow(s.win).
		PromptForSingleSelection()
	if err != nil {
		return ImportResult{}, err
	}
	if path == "" {
		return ImportResult{Cancelled: true}, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return ImportResult{}, fmt.Errorf("读取失败: %w", err)
	}
	var imported []scraper.Rule
	if err := json.Unmarshal(data, &imported); err != nil {
		return ImportResult{}, fmt.Errorf("解析失败,文件应为规则 JSON 数组: %w", err)
	}

	s.mu.Lock()
	n := 0
	for _, r := range imported {
		r.Migrate()
		if r.Domain == "" || len(r.Fields) == 0 { // 跳过明显无效的条目
			continue
		}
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
		n++
	}
	if err := scraper.SaveRules(s.rules); err != nil {
		s.mu.Unlock()
		return ImportResult{}, err
	}
	out := s.rulesCopyLocked()
	eng := s.engine
	s.mu.Unlock()
	if eng != nil {
		eng.SetRules(out)
	}
	return ImportResult{Rules: out, Count: n}, nil
}

func (s *ScraperService) emitCapture(ev scraper.CaptureEvent) {
	s.mu.Lock()
	app := s.app
	s.mu.Unlock()
	if app != nil {
		app.Event.Emit("token:captured", ev)
	}
	// 系统通知弹到所有应用最上层:抓包时本软件多半在后台,用户正在微信里操作。
	msg := "抓到「" + ev.RuleName + "」的值"
	if ev.Webhook != "" {
		if ev.WebhookOK {
			msg += "，已推送成功"
		} else {
			msg += "，推送失败：" + ev.WebhookErr
		}
	}
	scraper.Notify("Spiderman · Token 抓取", msg)
}

// newID 生成一个短随机 ID 作为规则标识。
func newID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
