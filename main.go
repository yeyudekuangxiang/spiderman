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
	// 注入 app,供 service 在抓到 token 时发事件。
	svc.SetApp(app)

	app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:  "Spiderman · Token 抓取",
		Width:  1100,
		Height: 720,
		Mac: application.MacWindow{
			InvisibleTitleBarHeight: 50,
			Backdrop:                application.MacBackdropTranslucent,
			TitleBar:                application.MacTitleBarHiddenInset,
		},
		BackgroundColour: application.NewRGB(245, 247, 250),
		URL:              "/",
	})

	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
