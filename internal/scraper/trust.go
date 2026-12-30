package scraper

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// IsCATrusted 检测自建 CA 是否真的被当前用户信任(查信任设置,而非仅"存在")。
func IsCATrusted() (bool, error) {
	switch runtime.GOOS {
	case "darwin":
		// dump-trust-settings(不加 -d)导出用户域信任设置;列出我们的 CN 即为已信任。
		out, _ := exec.Command("security", "dump-trust-settings").CombinedOutput()
		return strings.Contains(string(out), caCommonName), nil
	case "windows":
		err := exec.Command("certutil", "-user", "-store", "Root", caCommonName).Run()
		return err == nil, nil
	default:
		return false, fmt.Errorf("暂不支持该系统的信任检测: %s", runtime.GOOS)
	}
}

// TrustCA 把 CA 装进当前用户的信任域。不需要我们提权:
//   - macOS:显式导入 login 钥匙串并设用户信任,Security 框架自行弹授权框。
//   - Windows:写入 CurrentUser\Root,系统弹一次安装确认。
//
// 用户域对以当前用户身份运行的程序(含微信)同样生效,足够本机抓包使用。
func TrustCA(certPath string) error {
	switch runtime.GOOS {
	case "darwin":
		return run(exec.Command("security", "add-trusted-cert",
			"-r", "trustRoot", "-k", loginKeychain(), certPath))
	case "windows":
		return run(exec.Command("certutil", "-user", "-addstore", "-f", "Root", certPath))
	default:
		return fmt.Errorf("暂不支持该系统: %s", runtime.GOOS)
	}
}

// UntrustCA 从当前用户的信任域移除 CA(连同用户信任设置)。
func UntrustCA() error {
	switch runtime.GOOS {
	case "darwin":
		return run(exec.Command("security", "delete-certificate",
			"-c", caCommonName, "-t", loginKeychain()))
	case "windows":
		return run(exec.Command("certutil", "-user", "-delstore", "Root", caCommonName))
	default:
		return fmt.Errorf("暂不支持该系统: %s", runtime.GOOS)
	}
}

// loginKeychain 返回当前用户 login 钥匙串的路径。
func loginKeychain() string {
	if out, err := exec.Command("security", "login-keychain").Output(); err == nil {
		if p := strings.Trim(strings.TrimSpace(string(out)), `"`); p != "" {
			return p
		}
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Library", "Keychains", "login.keychain-db")
}

func run(cmd *exec.Cmd) error {
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}
