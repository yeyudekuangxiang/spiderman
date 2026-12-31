package main

import (
	"embed"
	"log"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/yeyudekuangxiang/spiderman/internal/scraper"
)

// Wails 用 Go 的 embed 把前端产物打进二进制。frontend/dist 下的文件会被嵌入。
//
//go:embed all:frontend/dist
var assets embed.FS

func init() {
	// 注册抓到 token 时推给前端的事件,绑定生成器会据此产出强类型的 JS/TS API。
	application.RegisterEvent[scraper.CaptureEvent]("token:captured")
}

func main() {
	svc := NewScraperService()

	app := application.New(application.Options{
		Name:        "spiderman",
		Description: "按规则抓取 token 的本地代理工具",
		Services: []application.Service{
			application.NewService(svc),
		},
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
	})
	win := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:             "main",
		Title:            "Spiderman · Token 抓取",
		Width:            1100,
		Height:           760,
		MinWidth:         900,
		MinHeight:        600,
		BackgroundColour: application.NewRGB(245, 247, 250),
		URL:              "/",
	})

	// 注入 app 与窗口;并在应用关闭时自动还原系统代理。
	svc.setUI(app, win)
	app.OnShutdown(func() { svc.onShutdown() })

	// 默认启动代理监听(仅本地监听,不需要授权)。设置系统代理仍由用户手动点按钮,
	// 避免每次启动都弹密码框。监听失败(如端口被占用)只记日志,用户可在界面重试。
	if _, err := svc.StartProxy(); err != nil {
		log.Printf("自动启动代理监听失败: %v", err)
	}

	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
