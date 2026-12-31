//go:build windows

package scraper

import (
	"os/exec"
	"syscall"
)

// createNoWindow 对应 Win32 的 CREATE_NO_WINDOW。
const createNoWindow = 0x08000000

// command 创建外部命令。GUI 程序直接起控制台程序(certutil / reg)时,Windows 会为
// 每次调用弹一个黑色控制台窗口一闪而过;状态刷新一次要跑好几条命令,就会连闪几下。
// 这里统一加上 CREATE_NO_WINDOW 把它藏掉。
func command(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	return cmd
}
