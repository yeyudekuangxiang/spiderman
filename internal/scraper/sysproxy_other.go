//go:build !windows

package scraper

// notifyProxyChanged 只有 Windows 需要(那边的代理设置被 WinINet 缓存,改完要广播一次)。
// 其它平台 networksetup 改完即时生效,这里是空实现。
func notifyProxyChanged() {}
