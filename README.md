# spiderman

一个本地抓包小工具：开一个带 MITM 的 HTTP 代理，按你配置的规则从经过的流量里抓 token，抓到后回传到你指定的 webhook（通常是签到服务为每个账户生成的「带密钥地址」）。桌面端用 [Wails v3](https://wails.io) + Vue 构建，和签到服务是两个独立项目。

典型用途：某些只有微信小程序登录、没有账号密码接口的平台（如长泰），token 只能从小程序的 HTTPS 请求里拿。装好本地 CA 后，用这个工具代理一次小程序流量，就能自动抓到 `X-App-Token` 并回传入库，省去手动找包、复制粘贴。

## 运行环境

- Go 1.26+
- Node 20+（前端构建）
- [mkcert](https://github.com/FiloSottile/mkcert)：生成并安装本地可信 CA（`brew install mkcert`）
- Wails v3 CLI：`go install github.com/wailsapp/wails/v3/cmd/wails3@latest`

## 开发 / 构建

```bash
wails3 dev      # 热重载开发
wails3 build    # 打包桌面应用
```

纯后端核心（代理 + 规则 + 抓取）可独立测试，不依赖 GUI：

```bash
go test ./internal/scraper/
```

## 使用步骤

1. 点界面上的 **准备证书**（等价于 `mkcert -install`），把本地 CA 装进系统信任库。
2. 把系统 HTTP 代理设为工具显示的地址（默认 `127.0.0.1:8888`）。
3. **启动代理**，然后打开目标小程序，触发一次会带 token 的请求。
4. 命中规则后，token 出现在「抓取记录」里；若规则配了 webhook，会自动回传。
5. 用完 **停止代理**，并关掉系统代理。

> 代理只对命中某条启用规则**域名**的连接做 MITM，其它流量直接隧道透传，不解密、不打扰。

## 规则模型

一条规则通常对应签到服务里的一个账户：

| 字段 | 说明 |
| --- | --- |
| `domain` | 必填。精确匹配 host（忽略端口、大小写） |
| `path` | 可选。精确匹配 URL path（忽略 query 与 `#` fragment）；空=只匹配域名 |
| `method` | 可选。`GET`/`POST` 等；空=任意 |
| `source` | 取值位置：`request.header` / `request.json` / `request.form` / `response.json` / `response.header` |
| `key` | 请求头/响应头名；或 JSON 路径（如 `body.data.list[0].token`，内部用 gjson，`[n]` 与开头的 `body.` 会自动归一化）；或表单字段名 |
| `webhook` | 命中后回传的地址；空=只在界面提示，不回传 |

内置一条长泰示例规则：域名 `api.crm.chamshare.cn`，从请求头 `X-App-Token` 取值。首次运行时规则存到 `<用户配置目录>/spiderman/rules.json`。

同一规则抓到相同的 token 会去重，只在值变化时回传一次。

## 结构

- `internal/scraper/`：核心。CA 加载（`ca.go`）、规则匹配（`match.go`）、取值（`extract.go`）、webhook（`webhook.go`）、规则存储（`store.go`）、代理引擎（`engine.go`）。不依赖 Wails，可独立测试。
- `scraperservice.go`：Wails 服务，把核心包装成前端可调用的方法，并在抓到 token 时发 `token:captured` 事件。
- `main.go`：Wails 应用入口。
- `frontend/`：Vue + TypeScript 界面。

## 已知限制

- 响应体若为 gzip 压缩，`response.json` 暂不自动解压（长泰用的是请求头，不受影响）。
- 安卓 7+ 的 app 默认不信任用户安装的 CA，在安卓上 MITM 小程序通常需要 root；Windows / macOS / iOS 装好 CA 即可。
- token 回传的 webhook 契约：`POST`，body `{"token","rule","source","url","capturedAt"}`。签到服务端用「带密钥的地址」本身识别账户（该端功能待接）。
