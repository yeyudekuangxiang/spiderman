package scraper

import (
	"fmt"
	"net"
	"os/exec"
	"runtime"
	"strings"
)

const winProxyKey = `HKCU\Software\Microsoft\Windows\CurrentVersion\Internet Settings`

// SetSystemProxy 把系统 HTTP/HTTPS 代理设为 hostport。
//   - macOS:改主网络服务的 web/secure 代理,通过 osascript 走一次管理员授权。
//   - Windows:写 HKCU 注册表(当前用户,无需管理员)。
func SetSystemProxy(hostport string) error {
	host, port, err := net.SplitHostPort(hostport)
	if err != nil {
		return fmt.Errorf("代理地址格式应为 host:port: %w", err)
	}
	switch runtime.GOOS {
	case "darwin":
		svc, err := primaryNetworkService()
		if err != nil {
			return err
		}
		qs := shellQuote(svc)
		cmd := fmt.Sprintf(
			"networksetup -setwebproxy %s %s %s && networksetup -setsecurewebproxy %s %s %s",
			qs, host, port, qs, host, port)
		return osascriptAdmin(cmd, "Spiderman 需要修改系统代理设置，请输入电脑登录密码")
	case "windows":
		if err := run(exec.Command("reg", "add", winProxyKey, "/v", "ProxyServer", "/t", "REG_SZ", "/d", hostport, "/f")); err != nil {
			return err
		}
		return run(exec.Command("reg", "add", winProxyKey, "/v", "ProxyEnable", "/t", "REG_DWORD", "/d", "1", "/f"))
	default:
		return fmt.Errorf("暂不支持该系统设置代理: %s", runtime.GOOS)
	}
}

// RestoreSystemProxy 关闭系统代理(不尝试恢复到之前的自定义代理,仅置为关闭)。
func RestoreSystemProxy() error {
	switch runtime.GOOS {
	case "darwin":
		svc, err := primaryNetworkService()
		if err != nil {
			return err
		}
		qs := shellQuote(svc)
		cmd := fmt.Sprintf(
			"networksetup -setwebproxystate %s off && networksetup -setsecurewebproxystate %s off",
			qs, qs)
		return osascriptAdmin(cmd, "Spiderman 需要还原系统代理设置，请输入电脑登录密码")
	case "windows":
		return run(exec.Command("reg", "add", winProxyKey, "/v", "ProxyEnable", "/t", "REG_DWORD", "/d", "0", "/f"))
	default:
		return fmt.Errorf("暂不支持该系统设置代理: %s", runtime.GOOS)
	}
}

// primaryNetworkService 找出默认路由所在网卡对应的网络服务名(如 "Wi-Fi")。
func primaryNetworkService() (string, error) {
	out, _ := exec.Command("sh", "-c",
		"route -n get default 2>/dev/null | awk '/interface:/{print $2}'").Output()
	dev := strings.TrimSpace(string(out))
	if dev == "" {
		return "Wi-Fi", nil // 拿不到默认网卡时的兜底
	}
	order, err := exec.Command("networksetup", "-listnetworkserviceorder").Output()
	if err != nil {
		return "Wi-Fi", nil
	}
	name := ""
	for _, ln := range strings.Split(string(order), "\n") {
		s := strings.TrimSpace(ln)
		if strings.HasPrefix(s, "(") && strings.Contains(s, ") ") && !strings.Contains(s, "Hardware Port") {
			if i := strings.Index(s, ") "); i >= 0 {
				name = strings.TrimSpace(s[i+2:])
			}
		} else if strings.Contains(s, "Device: "+dev+")") && name != "" {
			return name, nil
		}
	}
	return "Wi-Fi", nil
}

// osascriptAdmin 以管理员身份跑一段 shell 命令。为了让授权弹窗显示我们自己的标题与
// 说明(而不是默认的 "osascript"),先用带自定义标题的对话框收集密码,再把密码传给
// `do shell script … password … with administrator privileges`——密码正确时系统不会再
// 弹那个 "osascript 想要进行更改" 的框。用户点取消则 osascript 报错,run 返回错误。
func osascriptAdmin(shellCmd, prompt string) error {
	esc := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace
	ask := `set thePW to text returned of (display dialog "` + esc(prompt) +
		`" with title "Spiderman" with icon note default answer "" with hidden answer buttons {"取消", "确定"} default button "确定")`
	do := `do shell script "` + esc(shellCmd) + `" password thePW with administrator privileges`
	return run(exec.Command("osascript", "-e", ask, "-e", do))
}

// shellQuote 用单引号包住字符串,供 POSIX shell 使用。
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// IsSystemProxyOn 检测系统代理当前是否已指向 hostport(只读,不需要提权)。
func IsSystemProxyOn(hostport string) bool {
	host, port, err := net.SplitHostPort(hostport)
	if err != nil {
		return false
	}
	switch runtime.GOOS {
	case "darwin":
		svc, err := primaryNetworkService()
		if err != nil {
			return false
		}
		out, _ := exec.Command("networksetup", "-getwebproxy", svc).Output()
		return parseDarwinProxyOn(string(out), host, port)
	case "windows":
		en, _ := exec.Command("reg", "query", winProxyKey, "/v", "ProxyEnable").Output()
		if !strings.Contains(string(en), "0x1") {
			return false
		}
		sv, _ := exec.Command("reg", "query", winProxyKey, "/v", "ProxyServer").Output()
		return strings.Contains(string(sv), hostport)
	default:
		return false
	}
}

func parseDarwinProxyOn(out, host, port string) bool {
	enabled, server, p := false, "", ""
	for _, ln := range strings.Split(out, "\n") {
		ln = strings.TrimSpace(ln)
		switch {
		case strings.HasPrefix(ln, "Enabled:"):
			enabled = strings.Contains(ln, "Yes")
		case strings.HasPrefix(ln, "Server:"):
			server = strings.TrimSpace(strings.TrimPrefix(ln, "Server:"))
		case strings.HasPrefix(ln, "Port:"):
			p = strings.TrimSpace(strings.TrimPrefix(ln, "Port:"))
		}
	}
	return enabled && server == host && p == port
}
