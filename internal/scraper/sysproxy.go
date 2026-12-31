package scraper

import (
	"fmt"
	"net"
	"runtime"
	"strings"
)

const winProxyKey = `HKCU\Software\Microsoft\Windows\CurrentVersion\Internet Settings`

// SetSystemProxy 把系统 HTTP/HTTPS 代理设为 hostport。
//   - macOS:改主网络服务的 web/secure 代理。管理员账户直接就能改,不需要密码。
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
		return darwinNetworksetup(
			"Spiderman 需要修改系统代理设置，请输入电脑登录密码",
			[]string{"-setwebproxy", svc, host, port},
			[]string{"-setsecurewebproxy", svc, host, port},
		)
	case "windows":
		if err := run(command("reg", "add", winProxyKey, "/v", "ProxyServer", "/t", "REG_SZ", "/d", hostport, "/f")); err != nil {
			return err
		}
		// 绕过本机地址,免得本地服务也被绕进代理(<local> 是 WinINet 的通配写法)。
		if err := run(command("reg", "add", winProxyKey, "/v", "ProxyOverride", "/t", "REG_SZ", "/d", "localhost;127.*;<local>", "/f")); err != nil {
			return err
		}
		if err := run(command("reg", "add", winProxyKey, "/v", "ProxyEnable", "/t", "REG_DWORD", "/d", "1", "/f")); err != nil {
			return err
		}
		notifyProxyChanged() // 不广播的话运行中的程序还在用旧设置
		return nil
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
		return darwinNetworksetup(
			"Spiderman 需要还原系统代理设置，请输入电脑登录密码",
			[]string{"-setwebproxystate", svc, "off"},
			[]string{"-setsecurewebproxystate", svc, "off"},
		)
	case "windows":
		if err := run(command("reg", "add", winProxyKey, "/v", "ProxyEnable", "/t", "REG_DWORD", "/d", "0", "/f")); err != nil {
			return err
		}
		notifyProxyChanged()
		return nil
	default:
		return fmt.Errorf("暂不支持该系统设置代理: %s", runtime.GOOS)
	}
}

// darwinNetworksetup 依次执行几条 networksetup 命令。
//
// 关键点:改代理**通常不需要 root**。macOS 授权库里 system.preferences.network 是
// class=user、group=admin、shared=true、timeout 约等于无限,所以管理员账户直接跑
// networksetup 就能改,全程无弹窗(Charles、Proxyman 这类工具不弹密码框就是这个原因)。
// 之前统一套一层 sudo 是多余的,才导致每次开关代理都要输密码。
//
// 只有在直接执行失败时(例如当前账户不在 admin 组、或策略更严格)才回退到提权,
// 这时才会弹我们自己的密码框。
func darwinNetworksetup(prompt string, argv ...[]string) error {
	var firstErr error
	for _, args := range argv {
		if err := run(command("networksetup", args...)); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if firstErr == nil {
		return nil
	}
	// 回退:拼成一条 shell 命令,收一次密码后以 root 执行。
	parts := make([]string, 0, len(argv))
	for _, args := range argv {
		quoted := make([]string, 0, len(args))
		for _, a := range args {
			quoted = append(quoted, shellQuote(a))
		}
		parts = append(parts, "networksetup "+strings.Join(quoted, " "))
	}
	return withAdmin(prompt, strings.Join(parts, " && "))
}

// primaryNetworkService 找出默认路由所在网卡对应的网络服务名(如 "Wi-Fi")。
func primaryNetworkService() (string, error) {
	out, _ := command("sh", "-c",
		"route -n get default 2>/dev/null | awk '/interface:/{print $2}'").Output()
	dev := strings.TrimSpace(string(out))
	if dev == "" {
		return "Wi-Fi", nil // 拿不到默认网卡时的兜底
	}
	order, err := command("networksetup", "-listnetworkserviceorder").Output()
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
		// web 和 secure 两个都要指向我们才算接管成功:
		// 我们要 MITM 的是 HTTPS,而 macOS 上 https:// 走的是 secure web proxy。
		// 只看 web 的话,secure 被别的工具占着时会错误地显示"已就绪",实际一个包也抓不到。
		web, _ := command("networksetup", "-getwebproxy", svc).Output()
		if !parseDarwinProxyOn(string(web), host, port) {
			return false
		}
		sec, _ := command("networksetup", "-getsecurewebproxy", svc).Output()
		return parseDarwinProxyOn(string(sec), host, port)
	case "windows":
		en, _ := command("reg", "query", winProxyKey, "/v", "ProxyEnable").Output()
		if !regDWORDIsOne(string(en)) {
			return false
		}
		sv, _ := command("reg", "query", winProxyKey, "/v", "ProxyServer").Output()
		return regSZValue(string(sv)) == hostport
	default:
		return false
	}
}

// reg query 的输出形如:
//
//	HKEY_CURRENT_USER\...\Internet Settings
//	    ProxyEnable    REG_DWORD    0x1
//
// 取最后一个空白分隔字段即为值。

// regDWORDIsOne 判断 REG_DWORD 的值是否恰好为 1。
// 不能用 strings.Contains(out, "0x1"):那样 0x10、0x11 之类也会被当成开启。
func regDWORDIsOne(out string) bool {
	return regLastField(out, "REG_DWORD") == "0x1"
}

// regSZValue 取出 REG_SZ 的值(如代理地址)。
func regSZValue(out string) string {
	return regLastField(out, "REG_SZ")
}

func regLastField(out, typeName string) string {
	for _, ln := range strings.Split(out, "\n") {
		if !strings.Contains(ln, typeName) {
			continue
		}
		if fs := strings.Fields(ln); len(fs) > 0 {
			return fs[len(fs)-1]
		}
	}
	return ""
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
