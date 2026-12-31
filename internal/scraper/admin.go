package scraper

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// ErrAuthCancelled 用户在密码框点了取消。
var ErrAuthCancelled = errors.New("已取消授权")

// 为什么不用 `osascript -e 'do shell script ... with administrator privileges'`:
// 那条路虽然能拿到 root,但命令跑在一个没有 GUI 会话的上下文里。改系统代理
// (networksetup)不受影响,可一旦涉及 Security 框架授权(写证书信任设置),
// 就会直接失败:SecTrustSettingsSetTrustSettings: The authorization was denied
// since no user interaction was possible。
//
// 所以统一改成:用我们自己的对话框收一次密码(标题可定制),再由本进程直接
// `sudo -S` 执行。子进程是本应用的直接子进程,继承同一个 GUI/审计会话,
// 以 root 身份写管理员域信任设置时不会再弹系统授权框。

// askAdminPassword 弹出带自定义标题的密码框,返回用户输入的密码。
// 用户取消时返回 ErrAuthCancelled。
func askAdminPassword(prompt string) (string, error) {
	esc := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace
	script := `text returned of (display dialog "` + esc(prompt) +
		`" with title "Spiderman" with icon note default answer "" with hidden answer ` +
		`buttons {"取消", "确定"} default button "确定")`
	out, err := exec.Command("osascript", "-e", script).Output()
	if err != nil {
		return "", ErrAuthCancelled // 点取消时 osascript 以非 0 退出
	}
	return strings.TrimRight(string(out), "\r\n"), nil
}

// sudoRun 以 root 执行一段 shell 命令。密码经标准输入喂给 sudo,
// 不进命令行参数(否则会出现在进程列表里)、不落盘、不打日志。
func sudoRun(password, shellCmd string) error {
	cmd := exec.Command("sudo", "-S", "-p", "", "/bin/sh", "-c", shellCmd)
	cmd.Stdin = strings.NewReader(password + "\n")
	out, err := cmd.CombinedOutput()
	if err == nil {
		return nil
	}
	msg := strings.TrimSpace(string(out))
	if strings.Contains(msg, "Sorry, try again") || strings.Contains(msg, "incorrect password") {
		return fmt.Errorf("密码不正确")
	}
	if strings.Contains(msg, "not in the sudoers") {
		return fmt.Errorf("当前账户不是管理员,无法修改系统设置")
	}
	if msg == "" {
		return err
	}
	return fmt.Errorf("%v: %s", err, msg)
}

// withAdmin 收一次密码并以 root 执行命令。
func withAdmin(prompt, shellCmd string) error {
	pw, err := askAdminPassword(prompt)
	if err != nil {
		return err
	}
	return sudoRun(pw, shellCmd)
}
