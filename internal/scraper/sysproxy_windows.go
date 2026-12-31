//go:build windows

package scraper

import "syscall"

// Windows 的代理设置存在注册表里,但 WinINet 会把它缓存起来:只改注册表的话,
// 已经在运行的程序(浏览器、微信等)还会继续用旧设置,看起来就像"设置了没用",
// 要等程序重启才生效。改完必须通知一次。
//
//	INTERNET_OPTION_SETTINGS_CHANGED = 39  通知设置已变更
//	INTERNET_OPTION_REFRESH          = 37  让其重新读取
const (
	internetOptionSettingsChanged = 39
	internetOptionRefresh         = 37
)

var (
	wininet               = syscall.NewLazyDLL("wininet.dll")
	procInternetSetOption = wininet.NewProc("InternetSetOptionW")
)

// notifyProxyChanged 广播代理设置变更。尽力而为:失败不影响注册表里已写好的值。
func notifyProxyChanged() {
	if err := procInternetSetOption.Find(); err != nil {
		return
	}
	_, _, _ = procInternetSetOption.Call(0, internetOptionSettingsChanged, 0, 0)
	_, _, _ = procInternetSetOption.Call(0, internetOptionRefresh, 0, 0)
}
