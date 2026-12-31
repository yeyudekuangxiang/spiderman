package scraper

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// 关于 macOS 上那个改不掉的授权弹窗:
//
// 修改证书信任设置受 Authorization Services 管控,查授权库可知:
//
//	com.apple.trust-settings.user  → entitled-session-owner 或 authenticate-session-owner
//	com.apple.trust-settings.admin → entitled 或 authenticate-admin
//
// 其中 authenticate-session-owner / authenticate-admin 两条规则都是 allow-root=false,
// 即便以 root 运行也必须真的弹框认证一次;entitled 那条要的是 Apple 私有 entitlement,
// 第三方应用拿不到。所以第三方程序装信任证书时,系统自带的那一个授权框无法消除,
// 它的标题和文案也由系统控制、改不了。
//
// 结论:这里直接调用 security(用户域),全程只弹系统那一个框。
// 不要再套一层我们自己的密码框 + sudo——既多弹一次,又会在没有 GUI 会话时直接失败
// (SecTrustSettingsSetTrustSettings: authorization was denied since no user
// interaction was possible)。系统代理那边不走授权服务,仍用我们自己的密码框。

// IsCATrusted 检测自建 CA 是否已被信任(用户域为主,顺带认管理员域里手工装的)。
func IsCATrusted() (bool, error) {
	switch runtime.GOOS {
	case "darwin":
		return domainTrusted(false) || domainTrusted(true), nil
	case "windows":
		err := command("certutil", "-user", "-store", "Root", caCommonName).Run()
		return err == nil, nil
	default:
		return false, fmt.Errorf("暂不支持该系统的信任检测: %s", runtime.GOOS)
	}
}

// TrustCA 把 CA 装进当前用户的信任域。
//   - macOS:系统弹一次授权框(标题由系统控制),输入电脑登录密码即可。
//   - Windows:写入 CurrentUser\Root,系统弹一次安装确认。
//
// 用户域对以当前用户身份运行的程序(含微信)同样生效,足够本机抓包使用。
func TrustCA(certPath string) error {
	switch runtime.GOOS {
	case "darwin":
		return run(command("security", "add-trusted-cert",
			"-r", "trustRoot", "-k", loginKeychain(), certPath))
	case "windows":
		// certutil 的文档用法是「选项在动词之前」:certutil [-f] [-user] -addstore 存储名 文件。
		// 把 -f 写在 -addstore 后面有被当成存储名的风险,这里按文档顺序给。
		return run(command("certutil", "-f", "-user", "-addstore", "Root", certPath))
	default:
		return fmt.Errorf("暂不支持该系统: %s", runtime.GOOS)
	}
}

// UntrustCA 从当前用户的信任域移除 CA。
//   - macOS:系统弹一次授权框。
//   - Windows:按 CN 从 CurrentUser\Root 删除,certPath 用不到。
func UntrustCA(certPath string) error {
	switch runtime.GOOS {
	case "darwin":
		return run(command("security", "delete-certificate",
			"-c", caCommonName, "-t", loginKeychain()))
	case "windows":
		return run(command("certutil", "-user", "-delstore", "Root", caCommonName))
	default:
		return fmt.Errorf("暂不支持该系统: %s", runtime.GOOS)
	}
}

// domainTrusted 查某个信任域里有没有我们的 CA。admin=true 查管理员域,否则查用户域。
// dump-trust-settings 在该域没有任何设置时以非 0 退出,所以只看输出内容。
func domainTrusted(admin bool) bool {
	args := []string{"dump-trust-settings"}
	if admin {
		args = append(args, "-d")
	}
	out, _ := command("security", args...).CombinedOutput()
	return strings.Contains(string(out), caCommonName)
}

// loginKeychain 返回当前用户 login 钥匙串的路径。
func loginKeychain() string {
	if out, err := command("security", "login-keychain").Output(); err == nil {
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
