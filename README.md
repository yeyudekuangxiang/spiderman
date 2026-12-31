# spiderman

一个本地抓包小工具：在本机开一个带 MITM 的 HTTP 代理，按你配置的规则从经过的流量里取值（通常是 token、用户 ID 之类），抓到后 POST 到你指定的 webhook。桌面端用 [Wails v3](https://wails.io) + Vue 构建。

典型用途：某些客户端（例如只能用微信小程序登录的服务）没有公开的账号密码接口，凭据只存在于它自己发出的 HTTPS 请求里。装好本地 CA 后，用这个工具代理一次流量，就能自动把需要的值抓出来并回传到自己的服务，省去手动找包、复制粘贴。

> ⚠️ 这是一个中间人工具，只用来抓**你自己账号**的流量。装 CA 等于让本机信任一个由你自己保管的证书签发机构，请读下面的「安全须知」。

## 运行环境

- Go 1.26+
- Node 20+（前端构建）
- Wails v3 CLI：`go install github.com/wailsapp/wails/v3/cmd/wails3@latest`


## 开发 / 构建

```bash
wails3 dev        # 热重载开发
wails3 package    # 打包桌面应用（产物在 bin/）
```

核心包（代理 + 规则 + 取值）不依赖 GUI，可单独测试：

```bash
go test ./internal/scraper/
```

## 使用步骤

启动应用后，代理会**自动开始监听**（默认 `127.0.0.1:18789`）并**自动接管系统代理**，退出时把系统代理**还原成接管前的设置**。所以正常情况下只有第一步需要你操作：

1. 点 **信任证书**，把本机 CA 装进当前用户的信任库。
   这一步会弹 **macOS 自带**的授权框，输入电脑登录密码即可。该弹窗的标题与文案由系统控制，第三方程序无法定制，也无法跳过（原因见下）。
2. 打开目标客户端，触发一次会带所需值的请求。
3. 命中规则后，值出现在「抓取记录」里；配了 webhook 就会自动回传。屏幕右上角会浮出提示（显示在所有应用之上，不抢焦点）。

界面顶部一行就是总状态（证书 / 代理 / 监听），哪一步没就绪才会出现提醒条；证书、代理、自动接管开关都在 ⚙ **设置**里。「暂停抓取」只停止取值，代理照常转发，网络不受影响。

不确定提示能不能正常浮出时，可以先点「测试提示」验证一下，不必等真实抓取。

> 同一时刻只能有一个工具占用系统代理。如果你也在用 Charles 等抓包工具，请先退出它；
> 界面会直接告诉你系统代理当前指向谁。不想被自动接管的话，到设置里关掉「启动时自动接管系统代理」。

### 异常退出怎么办

接管期间会把「接管前的原始设置」落盘。正常退出、`Cmd+Q`、系统关机（SIGTERM）都会还原；
只有 `kill -9` 这种强杀拦不住，那时系统代理会留在本工具的端口上（表现为上不了网）——
**重新打开本应用即可恢复**（它会接着监听，并在下次正常退出时还原）。设置里也随时可以手动「还原」。

> 代理只对命中某条启用规则**域名**的连接做 MITM，其余流量直接隧道透传，不解密、不留存。

## 规则模型

一条规则 = 匹配哪些请求 + 从中取哪些值 + 抓到后发到哪里。

| 字段 | 说明 |
| --- | --- |
| `domain` | 必填。精确匹配 host（忽略端口、大小写） |
| `path` | 可选。精确匹配 URL path（忽略 query 与 `#` fragment）；空=只匹配域名 |
| `method` | 可选。`GET`/`POST` 等；空=任意 |
| `conditions` | 可选。命中判断：每条在 `source`/`key` 处取值并要求等于 `equals`，**全部满足**才算命中。用于区分同一套后端下不同来源的流量。填了 `name` 的条件值也会一起回传 |
| `fields` | 至少一条。要抓取并回传的值，`name` 即回传时的键名；名为 `token` 的作为界面展示的主值 |
| `webhook` | 命中后回传的地址；空=只在界面提示，不回传 |
| `enabled` | 是否启用 |

`conditions[].source` 与 `fields[].source` 可选：

| 取值来源 | `key` 填什么 |
| --- | --- |
| `request.header` / `response.header` | 请求头 / 响应头名，如 `X-App-Token` |
| `request.json` / `response.json` | JSON 路径，如 `body.data.list[0].token`（内部用 gjson，开头的 `body.` 与 `[n]` 下标会自动归一化） |
| `request.form` | 表单字段名 |
| `const` | 仅 `fields` 可用。不查流量，`key` 里填的内容原样作为值回传（用于给接收端带上固定标记） |

`fields[].allowEmpty`：默认为 `false`，即任一字段取不到或为空时整条规则不算命中；勾上后该字段取不到也以空串回传，不影响其它字段。

`fields[].primary`：把某个字段设为「主值」，用它的值做去重——主值不变就不重复回传，变了才再发。一条规则最多一个主值；**不设主值则每次命中都回传**（不去重）。

规则存放在 `<用户配置目录>/spiderman/rules.json`（权限 `0600`）。首次运行不预置任何规则——规则里的域名和 webhook 与具体场景强相关，预置示例容易误导。界面支持规则的新增 / 复制 / 导入 / 导出。

去重由「主值」控制：给某个字段勾上「主值」后，该值不变就不重复回传；不设主值则每次命中都回传。

## webhook 契约

命中后向 `webhook` 发 `POST`，`Content-Type: application/json`：

```json
{
  "rule": "规则名",
  "url": "被抓请求的完整 URL",
  "capturedAt": "2026-01-01T12:00:00+08:00",
  "values": { "token": "...", "cardNo": "...", "其它字段名": "..." }
}
```

- 抓到的值**全部**在 `values` 里，键名就是规则里给每个字段配置的 `name`；填了 `name` 的条件值也一并带上。
- 顶层没有单独的 `token` 字段——接收端统一从 `values` 里按自己需要的键名取即可。
- 响应返回 2xx 视为成功，其它状态码或超时（10s）视为失败，界面与浮出提示里会显示失败原因。

## 结构

- `internal/scraper/`：核心，不依赖 Wails。
  - `engine.go` 代理引擎与命中后的处理；`match.go` 请求匹配；`extract.go` 取值；`body.go` 请求/响应体的限额读取与解压；`dump.go` 请求全文整理
  - `ca.go` 本机 CA 的生成与加载；`trust.go` 信任库读写；`sysproxy.go` 系统代理开关；`admin.go` 自定义密码框 + 提权执行
  - `store.go` 规则存取；`webhook.go` 回传；`types.go` 规则与事件的数据结构
- `scraperservice.go`：Wails 服务层，把核心包装成前端可调用的方法，并在抓到值时发 `token:captured` 事件、弹出浮动提示。
- `main.go`：应用入口。创建主窗口与置顶提示窗，启动时自动开启代理监听。
- `frontend/`：Vue + TypeScript 界面（`App.vue` 主界面，`ToastView.vue` 浮动提示）。

## 安全须知

- **CA 私钥只在本机生成、从不外传**，存放于 `<用户配置目录>/spiderman/`，目录 `0700`、私钥文件 `0600`。每台设备各自生成，互不相同。
  （Windows 上 Go 的权限位不映射成 ACL，同机其他用户仍可能读到该目录；介意的话请用 NTFS 权限或 BitLocker 自行限制。）
- 本机信任该 CA 之后，持有这个私钥的人就能对本机伪造任意站点的 HTTPS 证书。**不用的时候点「移除信任」**，尤其是公用电脑。
- 代理**只监听 `127.0.0.1`**，不接受局域网连接，也没有对外开放的管理接口。
- 只对命中规则域名的连接做 MITM，其它流量不解密。
- 连接上游时**开启完整的 TLS 证书校验**（最低 TLS 1.2），不会因为自己是中间人就放行无效的服务端证书。
- 规则文件与导出的规则文件都是 `0600`：webhook 地址里的密钥等同凭据。
- 抓到的值只存在于内存与界面列表（最多 50 条，重启即清空），不写日志；日志里只记录规则名与字段个数。
- 提权相关：修改系统代理在 macOS 管理员账户下**不需要提权**（授权库里 `system.preferences.network` 是 `group=admin`、`shared=true`、`timeout` 接近无限），Windows 写的是 `HKCU` 也不需要。只有直接执行失败时才会回退到提权，那时才弹密码框；密码经标准输入传给 `sudo`，不写进命令行、不落盘、不打日志。

## 已知限制

- **证书信任那一步的系统弹窗无法定制或跳过。** macOS 的授权库里，`com.apple.trust-settings.user` 与 `com.apple.trust-settings.admin` 分别要求 `authenticate-session-owner` / `authenticate-admin`，这两条规则都是 `allow-root=false`——即便以 root 运行也必须真的弹框认证一次；另一条 `entitled` 要的是 Apple 私有 entitlement，第三方应用拿不到。
- 响应体若用 brotli（`Content-Encoding: br`）压缩，取值时不解压（gzip / deflate 支持；且代理默认会让上游返回明文，实际很少遇到）。
- 单个请求或响应体超过 8 MiB 时只转发、不取值，避免把大文件读进内存。
- Android 7+ 的 app 默认不信任用户安装的 CA，在 Android 上通常需要 root；Windows / macOS / iOS 装好 CA 即可。
- 系统代理的开关目前只实现了 macOS（`networksetup`）与 Windows（注册表 + `InternetSetOption` 广播）。Linux 未实现。

## 平台差异

| | macOS | Windows |
| --- | --- | --- |
| 信任证书 | `security add-trusted-cert` 写入登录钥匙串，弹系统授权框 | `certutil -f -user -addstore Root`，写入 `CurrentUser\Root`，弹系统安装确认 |
| 系统代理 | `networksetup`，管理员账户**不需要密码**（见下）；失败才回退到提权 | 写 `HKCU` 注册表，**不需要管理员**，改完广播 `INTERNET_OPTION_SETTINGS_CHANGED`/`REFRESH` 让运行中的程序立即生效 |
| 抓取提示 | 非激活浮动面板（`NSPanel`），置顶且不抢焦点 | 置顶 + 不占任务栏；因 `Show()` 会激活窗口抢焦点，改为常驻窗口靠移进/移出屏幕来显示收起（`SetWindowPos` 带 `SWP_NOACTIVATE`） |
| 外部命令 | 直接执行 | 统一加 `CREATE_NO_WINDOW`，否则每条 `certutil`/`reg` 都会闪一个黑色控制台窗口 |

> Windows 端的代码已按上述平台特性实现并可交叉编译，但**尚未在真机上验证过**。若遇到问题，优先看「信任证书」「开启系统代理」两步是否真的生效（可在 `Internet 选项 → 连接 → 局域网设置` 里核对代理地址）。
