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
		Title:     "Spiderman · Token 抓取",
		Width:     1100,
		Height:    720,
		MinWidth:  820,
		MinHeight: 520,
		// 实色不透明背景 + 标准标题栏:整条标题栏都能拖动,窗口四周也不再透出桌面。
		BackgroundType:   application.BackgroundTypeSolid,
		BackgroundColour: application.NewRGB(245, 247, 250),
		// 禁用绿色按钮与全屏:不再双击进全屏/最大化。
		FullscreenButtonState: application.ButtonDisabled,
		MaximiseButtonState:   application.ButtonDisabled,
		Mac: application.MacWindow{
			Backdrop:           application.MacBackdropNormal,
			TitleBar:           application.MacTitleBarDefault,
			CollectionBehavior: application.MacWindowCollectionBehaviorFullScreenNone,
		},
		URL: "/",
	})

	// 注入 app 与窗口;并在应用关闭时自动还原系统代理。
	svc.setUI(app, win)
	app.OnShutdown(func() { svc.onShutdown() })

	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
