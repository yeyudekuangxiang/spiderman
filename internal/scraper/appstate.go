package scraper

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// 接管系统代理有个绕不开的风险:正常退出能还原,但崩溃或被强杀(kill -9)时
// 还原逻辑根本不会执行,系统代理就会一直指着我们已经不存在的监听端口,
// 用户表现为"整机上不了网",而且完全不知道原因。
//
// 所以接管时把"接管前的原始设置"落盘,启动时若发现这份残留,说明上次是异常退出:
// 此时我们已经重新开始监听,网络自然恢复,同时把那份原始设置继续当作退出时要还原的目标。

// TakeoverState 接管系统代理期间落盘的状态。
type TakeoverState struct {
	PID      int           `json:"pid"`
	Addr     string        `json:"addr"`     // 我们接管时写入的代理地址
	Previous ProxySnapshot `json:"previous"` // 接管前的原始设置
}

func stateDir() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "spiderman"), nil
}

func takeoverPath() (string, error) {
	dir, err := stateDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "proxy-takeover.json"), nil
}

// SaveTakeover 记录接管状态。
func SaveTakeover(st TakeoverState) error {
	p, err := takeoverPath()
	if err != nil {
		return err
	}
	if err := ensureSecureDir(filepath.Dir(p)); err != nil {
		return err
	}
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(p, b, 0o600)
}

// LoadTakeover 读取上次的接管状态;没有则 ok=false。
func LoadTakeover() (TakeoverState, bool) {
	p, err := takeoverPath()
	if err != nil {
		return TakeoverState{}, false
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return TakeoverState{}, false
	}
	var st TakeoverState
	if err := json.Unmarshal(b, &st); err != nil {
		return TakeoverState{}, false
	}
	return st, true
}

// ClearTakeover 删除接管记录(已正常还原)。
func ClearTakeover() {
	if p, err := takeoverPath(); err == nil {
		_ = os.Remove(p)
	}
}

// Settings 用户可调的偏好,落盘保存。
type Settings struct {
	// AutoTakeover 启动时自动接管系统代理、退出时还原。默认开。
	AutoTakeover bool `json:"autoTakeover"`
	// Addr 代理监听地址。
	Addr string `json:"addr,omitempty"`
}

// DefaultSettings 默认偏好。
func DefaultSettings() Settings {
	return Settings{AutoTakeover: true, Addr: DefaultAddr}
}

func settingsPath() (string, error) {
	dir, err := stateDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "settings.json"), nil
}

// LoadSettings 读取偏好;文件不存在或损坏时返回默认值。
func LoadSettings() Settings {
	s := DefaultSettings()
	p, err := settingsPath()
	if err != nil {
		return s
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return s
	}
	if err := json.Unmarshal(b, &s); err != nil {
		return DefaultSettings()
	}
	if s.Addr == "" {
		s.Addr = DefaultAddr
	}
	return s
}

// SaveSettings 保存偏好。
func SaveSettings(s Settings) error {
	p, err := settingsPath()
	if err != nil {
		return err
	}
	if err := ensureSecureDir(filepath.Dir(p)); err != nil {
		return err
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(p, b, 0o600)
}
