package scraper

import (
	"os/exec"
	"runtime"
	"strings"
)

// Notify 弹一条系统通知(显示在所有应用之上),用于抓到 token、回传成功/失败的提示。
// 异步、失败忽略(通知权限未开或平台不支持时静默)。
//   - macOS:osascript 的 display notification,横幅出现在右上角,盖在其它应用之上。
//   - 其它平台:暂为空实现。
func Notify(title, message string) {
	switch runtime.GOOS {
	case "darwin":
		esc := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace
		script := `display notification "` + esc(message) + `" with title "` + esc(title) + `"`
		go func() { _ = exec.Command("osascript", "-e", script).Run() }()
	}
}
