package main

import (
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/yeyudekuangxiang/spiderman/internal/scraper"
)

// Status 是前端展示用的运行状态。
type Status struct {
	Running   bool   `json:"running"`   // 代理是否在监听
	Paused    bool   `json:"paused"`    // 是否暂停抓取(代理照常转发)
	Addr      string `json:"addr"`      // 监听地址
	CATrusted bool   `json:"caTrusted"` // 本机 CA 是否已信任
	CAPath    string `json:"caPath"`
	ProxyOn   bool   `json:"proxyOn"` // 系统代理是否已指向本工具

	ConfigAddr   string `json:"configAddr"`         // 设置里保存的监听地址
	PendingAddr  bool   `json:"pendingAddr"`        // 保存的地址与正在监听的不一致,需重启生效
	AutoTakeover bool   `json:"autoTakeover"`       // 启动时自动接管系统代理
	PrevProxy    string `json:"prevProxy"`          // 接管前的原始代理设置(退出时还原成它)
	ProxyBy      string `json:"proxyBy,omitempty"`  // 系统代理当前指向别处时,那个地址
	Conflict     string `json:"conflict,omitempty"` // 端口被占用等阻碍抓取的问题
	Error        string `json:"error,omitempty"`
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

	toast      *application.WebviewWindow // 置顶悬浮提示窗(不抢焦点)
	toastTimer *time.Timer                // 自动隐藏计时器

	settings scraper.Settings      // 用户偏好(自动接管等)
	prev     scraper.ProxySnapshot // 接管前的系统代理设置,退出时还原成它
	conflict string                // 启动监听失败等问题,显示在界面上
}

const (
	// toastHideAfter 悬浮提示显示多久后自动隐藏。
	toastHideAfter = 5 * time.Second
	// toastWidth / toastHeight 悬浮提示窗尺寸,建窗与定位共用。
	toastWidth  = 380
	toastHeight = 104
	// toastParkY 提示"收起"时挪到的屏幕外纵坐标(仅 Windows 用,见 showToast)。
	toastParkY = -32000
)

// toastUsesParking 提示窗是否用"挪出屏幕"代替隐藏。
//
// macOS:窗口是非激活浮动面板,Show() 走 orderFrontRegardless,既置顶又不抢焦点,
// 直接显示/隐藏即可。
// Windows:Show() 走 SW_SHOW 会激活窗口,把焦点从微信抢走;而 ShowInactive 选项
// 虽然不激活,却会把窗口压到 Z 序最底(HWND_BOTTOM)、同时丢掉置顶,等于看不见。
// 所以 Windows 上让窗口常驻可见,用 SetPosition 把它挪进/挪出屏幕——
// 那条路径带 SWP_NOACTIVATE|SWP_NOZORDER,既不激活也不影响置顶。
var toastUsesParking = runtime.GOOS == "windows"

// NewScraperService 加载规则,并加载或生成持久化 CA。
func NewScraperService() *ScraperService {
	st := scraper.LoadSettings()
	s := &ScraperService{addr: st.Addr, settings: st}

	// 上次若是崩溃/被强杀,还原逻辑没机会执行,系统代理会一直指着我们已经不在的端口
	// (表现为整机上不了网)。这里把那份"接管前的原始设置"接过来继续当还原目标;
	// 本次启动后我们又开始监听了,网络自然恢复。
	if old, ok := scraper.LoadTakeover(); ok {
		s.prev = old.Previous
		log.Printf("检测到上次未正常还原系统代理,已接管其原始设置: %s", old.Previous.Describe())
	}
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

// setToast 注入置顶悬浮提示窗(未导出,不暴露给前端)。
func (s *ScraperService) setToast(w *application.WebviewWindow) {
	s.mu.Lock()
	s.toast = w
	s.mu.Unlock()
}

// showToast 把悬浮提示窗挪到主屏右上角显示出来,到点自动收起。
// 全程不抢焦点:用户可以一边在微信里操作一边看到结果。
// 提示内容由窗口内的前端监听 token:captured 事件自行渲染,这里只管显示/收起。
func (s *ScraperService) showToast() {
	s.mu.Lock()
	w, app := s.toast, s.app
	s.mu.Unlock()
	if w == nil {
		return
	}

	// 定位:主屏工作区右上角,留出边距。拿不到屏幕信息时退回窗口当前位置。
	if app != nil {
		if sc := app.Screen.GetPrimary(); sc != nil {
			const margin = 18
			x := sc.WorkArea.X + sc.WorkArea.Width - toastWidth - margin
			y := sc.WorkArea.Y + margin
			w.SetPosition(x, y)
		}
	}
	if !toastUsesParking {
		w.Show()
	}

	s.mu.Lock()
	if s.toastTimer != nil {
		s.toastTimer.Stop() // 连续抓到多条时顺延,不要提前收起
	}
	s.toastTimer = time.AfterFunc(toastHideAfter, func() { s.hideToast() })
	s.mu.Unlock()
}

// hideToast 收起悬浮提示。
func (s *ScraperService) hideToast() {
	s.mu.Lock()
	w, app := s.toast, s.app
	s.mu.Unlock()
	if w == nil {
		return
	}
	if toastUsesParking {
		// 挪到屏幕外而不是隐藏:下次再显示时无需 Show(),也就不会抢焦点。
		x := 0
		if app != nil {
			if sc := app.Screen.GetPrimary(); sc != nil {
				x = sc.WorkArea.X + sc.WorkArea.Width - toastWidth - 18
			}
		}
		w.SetPosition(x, toastParkY)
		return
	}
	w.Hide()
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

// autoStart 应用启动时调用:开始监听,并按偏好自动接管系统代理。
// 失败不阻断启动,只把原因记在 Conflict 里显示到界面上。
func (s *ScraperService) autoStart() {
	if _, err := s.StartProxy(); err != nil {
		log.Printf("自动启动代理监听失败: %v", err)
		return
	}
	s.mu.Lock()
	auto := s.settings.AutoTakeover
	s.mu.Unlock()
	if !auto {
		return
	}
	if err := s.takeover(); err != nil {
		log.Printf("自动接管系统代理失败: %v", err)
		s.mu.Lock()
		s.conflict = "自动接管系统代理失败:" + err.Error()
		s.mu.Unlock()
	}
}

// onShutdown 应用关闭时调用:把系统代理还原成接管前的设置。
func (s *ScraperService) onShutdown() {
	s.mu.Lock()
	setByUs := s.proxySetByUs
	s.mu.Unlock()
	if setByUs {
		if err := s.release(); err != nil {
			log.Printf("退出时还原系统代理失败: %v", err)
		}
	}
}

// GetStatus 返回当前运行状态(含证书信任、系统代理是否已开)。
func (s *ScraperService) GetStatus() Status {
	s.mu.Lock()
	st := Status{
		Running:      s.engine != nil && s.engine.Running(),
		Addr:         s.addr,
		CAPath:       s.caPath,
		Error:        s.caErr,
		ConfigAddr:   s.settings.Addr,
		AutoTakeover: s.settings.AutoTakeover,
		PrevProxy:    s.prev.Describe(),
		Conflict:     s.conflict,
	}
	if s.engine != nil {
		st.Addr = s.engine.Addr()
		st.Paused = s.engine.Paused()
	}
	s.mu.Unlock()
	st.PendingAddr = st.ConfigAddr != "" && st.ConfigAddr != st.Addr

	// 两个检测都要起子进程,放锁外做。
	if trusted, err := scraper.IsCATrusted(); err == nil {
		st.CATrusted = trusted
	}
	st.ProxyOn = scraper.IsSystemProxyOn(st.Addr)
	// 系统代理指向别处时(例如 Charles 抢走了),把那个地址报出来,
	// 否则用户只会看到"抓不到",完全不知道流量去哪了。
	if !st.ProxyOn {
		if cur, err := scraper.ReadSystemProxy(); err == nil {
			if d := cur.Describe(); d != "未开启代理" {
				st.ProxyBy = d
			}
		}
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
	r.Migrate()
	if r.Name == "" || r.Domain == "" {
		return nil, fmt.Errorf("名称和域名必填")
	}
	if len(r.Fields) == 0 {
		return nil, fmt.Errorf("至少需要一个取值字段")
	}
	primaries := 0
	for _, f := range r.Fields {
		if f.Name == "" || f.Key == "" {
			return nil, fmt.Errorf("取值字段的名称和 Key 不能为空")
		}
		if f.Primary {
			primaries++
		}
	}
	if primaries > 1 {
		return nil, fmt.Errorf("只能把一个取值设为主值")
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

// SetListenAddr 保存监听地址。代理现在随应用常驻,改完要重启应用才生效,
// 所以这里只校验并落盘,不去动正在跑的监听。
func (s *ScraperService) SetListenAddr(addr string) (Status, error) {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return s.GetStatus(), fmt.Errorf("监听地址不能为空")
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return s.GetStatus(), fmt.Errorf("格式应为 host:port，例如 127.0.0.1:18789")
	}
	if host == "" {
		return s.GetStatus(), fmt.Errorf("请填写监听地址的主机部分，例如 127.0.0.1")
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return s.GetStatus(), fmt.Errorf("端口需在 1-65535 之间")
	}
	if n < 1024 {
		return s.GetStatus(), fmt.Errorf("1024 以下的端口需要管理员权限，请换一个更大的端口")
	}

	s.mu.Lock()
	s.settings.Addr = addr
	st := s.settings
	s.mu.Unlock()
	if err := scraper.SaveSettings(st); err != nil {
		return s.GetStatus(), err
	}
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
		CA: s.ca, Rules: s.rules, Addr: s.addr,
		OnCapture: s.emitCapture,
	})
	if err := e.Start(); err != nil {
		// 端口被占用是最常见的原因,单独记下来显示在界面上,不然用户只看到"抓不到"。
		s.conflict = fmt.Sprintf("监听 %s 失败(端口可能被其它程序占用):%v", s.addr, err)
		s.mu.Unlock()
		return s.GetStatus(), err
	}
	s.conflict = ""
	s.engine = e
	s.addr = e.Addr()
	s.mu.Unlock()
	return s.GetStatus(), nil
}

// SetPaused 暂停/恢复抓取。暂停期间代理仍在转发流量,网络不受影响,只是不抓值。
func (s *ScraperService) SetPaused(p bool) (Status, error) {
	s.mu.Lock()
	e := s.engine
	s.mu.Unlock()
	if e == nil {
		return s.GetStatus(), fmt.Errorf("代理未在运行")
	}
	e.SetPaused(p)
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
		return s.GetStatus(), authErr("信任证书", err)
	}
	return s.GetStatus(), nil
}

// UntrustCA 从信任库移除自建 CA(弹我们自己的密码框)。
func (s *ScraperService) UntrustCA() (Status, error) {
	s.focusUI()
	s.mu.Lock()
	path := s.caPath
	s.mu.Unlock()
	if err := scraper.UntrustCA(path); err != nil {
		return s.GetStatus(), authErr("移除信任", err)
	}
	return s.GetStatus(), nil
}

// TakeoverProxy 接管系统代理:先记下当前设置(退出时还原成它),再指向本工具。
func (s *ScraperService) TakeoverProxy() (Status, error) {
	if err := s.takeover(); err != nil {
		return s.GetStatus(), authErr("接管系统代理", err)
	}
	return s.GetStatus(), nil
}

// takeover 接管系统代理。已经指向我们时直接返回。
func (s *ScraperService) takeover() error {
	s.mu.Lock()
	addr := s.addr
	if s.engine != nil {
		addr = s.engine.Addr()
	}
	s.mu.Unlock()

	if scraper.IsSystemProxyOn(addr) {
		// 已经指向我们了(通常是上次崩溃留下的)。这里仍要认领所有权并补上落盘记录,
		// 否则退出时会以为"不是我们设的"而不做还原,代理就永远留在那儿了。
		s.mu.Lock()
		s.proxySetByUs = true
		s.conflict = ""
		prev := s.prev
		s.mu.Unlock()
		_ = scraper.SaveTakeover(scraper.TakeoverState{
			PID: os.Getpid(), Addr: addr, Previous: prev,
		})
		return nil
	}
	// 接管前先拍快照。注意不要把"我们自己"存成原始设置:
	// 崩溃重启后系统代理可能已经指向我们,那时应沿用上次记下的原始设置。
	cur, err := scraper.ReadSystemProxy()
	if err != nil {
		return err
	}
	s.mu.Lock()
	if s.prev.OS == "" {
		s.prev = cur
	}
	prev := s.prev
	s.mu.Unlock()

	if err := scraper.SetSystemProxy(addr); err != nil {
		return err
	}
	s.mu.Lock()
	s.proxySetByUs = true
	s.conflict = "" // 接管成功,清掉之前的失败提示,否则告警条会一直挂着
	s.mu.Unlock()
	// 落盘:崩溃时还原逻辑跑不到,下次启动靠这份记录找回原始设置。
	_ = scraper.SaveTakeover(scraper.TakeoverState{
		PID: os.Getpid(), Addr: addr, Previous: prev,
	})
	return nil
}

// ReleaseProxy 还原系统代理为接管前的设置。
func (s *ScraperService) ReleaseProxy() (Status, error) {
	if err := s.release(); err != nil {
		return s.GetStatus(), authErr("还原系统代理", err)
	}
	return s.GetStatus(), nil
}

// release 把系统代理还原成接管前的样子;没有快照时退回"关闭代理"。
func (s *ScraperService) release() error {
	s.mu.Lock()
	prev := s.prev
	s.mu.Unlock()

	var err error
	if prev.OS != "" {
		err = scraper.ApplySystemProxy(prev)
	} else {
		err = scraper.RestoreSystemProxy()
	}
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.proxySetByUs = false
	s.prev = scraper.ProxySnapshot{}
	s.mu.Unlock()
	scraper.ClearTakeover()
	return nil
}

// SetAutoTakeover 设置"启动时自动接管系统代理"并落盘。
func (s *ScraperService) SetAutoTakeover(on bool) (Status, error) {
	s.mu.Lock()
	s.settings.AutoTakeover = on
	st := s.settings
	s.mu.Unlock()
	if err := scraper.SaveSettings(st); err != nil {
		return s.GetStatus(), err
	}
	return s.GetStatus(), nil
}

// TestToast 弹一条示例悬浮提示,用来确认提示能浮在其它应用(如微信)之上。
// 走的是和真实抓取完全相同的通道,所以它能看到就代表抓到时也能看到。
func (s *ScraperService) TestToast() {
	s.emitCapture(scraper.CaptureEvent{
		RuleName:   "测试提示",
		Domain:     "example.com",
		Values:     map[string]string{"token": "示例 token 1234567890abcdef"},
		CapturedAt: time.Now(),
		Webhook:    "https://example.com/hook",
		WebhookOK:  true,
	})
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
	// 0600:导出的规则里带着 webhook 地址,那串密钥等同凭据,不要给同机其他用户读。
	if err := os.WriteFile(path, data, 0o600); err != nil {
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
	// 抓包时本软件多半在后台(用户正在微信里操作),所以把结果弹到所有应用最上层。
	s.showToast()
}

// authErr 把需要授权的操作的错误整理成给用户看的文案:
// 主动取消不算失败,其余照常报错。
func authErr(action string, err error) error {
	if errors.Is(err, scraper.ErrAuthCancelled) {
		return fmt.Errorf("%s已取消", action)
	}
	return fmt.Errorf("%s失败: %w", action, err)
}

// newID 生成一个短随机 ID 作为规则标识。
func newID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
