package scraper

import (
	"fmt"
	"runtime"
	"strings"
)

// ProxyEntry 一条代理设置(macOS 的 web / secure 各一条)。
type ProxyEntry struct {
	Enabled bool   `json:"enabled"`
	Host    string `json:"host,omitempty"`
	Port    string `json:"port,omitempty"`
}

// ProxySnapshot 接管系统代理之前的原始设置。退出时按它原样还原,
// 而不是简单地把代理关掉——否则会把用户自己配的代理(如 Charles)一并关了。
type ProxySnapshot struct {
	OS      string     `json:"os"`
	Service string     `json:"service,omitempty"` // macOS 的网络服务名
	Web     ProxyEntry `json:"web,omitempty"`
	Secure  ProxyEntry `json:"secure,omitempty"`

	WinEnabled  bool   `json:"winEnabled,omitempty"`
	WinServer   string `json:"winServer,omitempty"`
	WinOverride string `json:"winOverride,omitempty"`
}

// Describe 给界面展示用的一句话描述。
func (s ProxySnapshot) Describe() string {
	switch s.OS {
	case "darwin":
		if !s.Web.Enabled && !s.Secure.Enabled {
			return "未开启代理"
		}
		e := s.Web
		if !e.Enabled {
			e = s.Secure
		}
		return fmt.Sprintf("%s:%s", e.Host, e.Port)
	case "windows":
		if !s.WinEnabled {
			return "未开启代理"
		}
		return s.WinServer
	}
	return ""
}

// ReadSystemProxy 读出当前系统代理设置(只读,不需要任何权限)。
func ReadSystemProxy() (ProxySnapshot, error) {
	s := ProxySnapshot{OS: runtime.GOOS}
	switch runtime.GOOS {
	case "darwin":
		svc, err := primaryNetworkService()
		if err != nil {
			return s, err
		}
		s.Service = svc
		web, _ := command("networksetup", "-getwebproxy", svc).Output()
		sec, _ := command("networksetup", "-getsecurewebproxy", svc).Output()
		s.Web = parseDarwinProxy(string(web))
		s.Secure = parseDarwinProxy(string(sec))
		return s, nil
	case "windows":
		en, _ := command("reg", "query", winProxyKey, "/v", "ProxyEnable").Output()
		sv, _ := command("reg", "query", winProxyKey, "/v", "ProxyServer").Output()
		ov, _ := command("reg", "query", winProxyKey, "/v", "ProxyOverride").Output()
		s.WinEnabled = regDWORDIsOne(string(en))
		s.WinServer = regSZValue(string(sv))
		s.WinOverride = regSZValue(string(ov))
		return s, nil
	}
	return s, fmt.Errorf("暂不支持该系统: %s", runtime.GOOS)
}

// parseDarwinProxy 解析 networksetup -getwebproxy 的输出。
func parseDarwinProxy(out string) ProxyEntry {
	var e ProxyEntry
	for _, ln := range strings.Split(out, "\n") {
		ln = strings.TrimSpace(ln)
		switch {
		case strings.HasPrefix(ln, "Enabled:"):
			e.Enabled = strings.Contains(ln, "Yes")
		case strings.HasPrefix(ln, "Server:"):
			e.Host = strings.TrimSpace(strings.TrimPrefix(ln, "Server:"))
		case strings.HasPrefix(ln, "Port:"):
			e.Port = strings.TrimSpace(strings.TrimPrefix(ln, "Port:"))
		}
	}
	return e
}

// ApplySystemProxy 把系统代理恢复成快照记录的样子。
func ApplySystemProxy(s ProxySnapshot) error {
	switch runtime.GOOS {
	case "darwin":
		svc := s.Service
		if svc == "" {
			v, err := primaryNetworkService()
			if err != nil {
				return err
			}
			svc = v
		}
		argv := append(
			darwinRestoreArgs(svc, "-setwebproxy", "-setwebproxystate", s.Web),
			darwinRestoreArgs(svc, "-setsecurewebproxy", "-setsecurewebproxystate", s.Secure)...,
		)
		return darwinNetworksetup("Spiderman 需要还原系统代理设置，请输入电脑登录密码", argv...)
	case "windows":
		return applyWindowsProxy(s)
	}
	return fmt.Errorf("暂不支持该系统: %s", runtime.GOOS)
}

// darwinRestoreArgs 生成还原一条 macOS 代理设置所需的 networksetup 调用。
// 原来开着就写回原来的地址并置为 on,原来关着就只置为 off。
func darwinRestoreArgs(svc, setCmd, stateCmd string, e ProxyEntry) [][]string {
	if !e.Enabled || e.Host == "" {
		return [][]string{{stateCmd, svc, "off"}}
	}
	port := e.Port
	if port == "" {
		port = "0"
	}
	return [][]string{
		{setCmd, svc, e.Host, port},
		{stateCmd, svc, "on"},
	}
}

// applyWindowsProxy 还原 Windows 的代理设置。
func applyWindowsProxy(s ProxySnapshot) error {
	if s.WinServer != "" {
		if err := run(command("reg", "add", winProxyKey, "/v", "ProxyServer",
			"/t", "REG_SZ", "/d", s.WinServer, "/f")); err != nil {
			return err
		}
	}
	if s.WinOverride != "" {
		if err := run(command("reg", "add", winProxyKey, "/v", "ProxyOverride",
			"/t", "REG_SZ", "/d", s.WinOverride, "/f")); err != nil {
			return err
		}
	}
	enabled := "0"
	if s.WinEnabled {
		enabled = "1"
	}
	if err := run(command("reg", "add", winProxyKey, "/v", "ProxyEnable",
		"/t", "REG_DWORD", "/d", enabled, "/f")); err != nil {
		return err
	}
	notifyProxyChanged()
	return nil
}
