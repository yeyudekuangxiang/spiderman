//go:build !windows

package scraper

import "os/exec"

// command 创建外部命令。非 Windows 平台没有控制台窗口的问题,直接透传。
func command(name string, args ...string) *exec.Cmd {
	return exec.Command(name, args...)
}
