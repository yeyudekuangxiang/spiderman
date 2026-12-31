package main

import (
	"embed"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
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

	// 抓取结果提示窗:macOS 的非激活浮动面板——显示在所有应用之上(包括微信全屏时),
	// 且不会把焦点抢走,用户可以一边在微信里操作一边看到"已推送成功/失败"。
	// 默认隐藏,由 ScraperService 在抓到值时显示、数秒后自动隐藏。
	toastOpts := application.WebviewWindowOptions{
		Name:              "toast",
		Width:             toastWidth,
		Height:            toastHeight,
		Hidden:            true,
		Frameless:         true,
		AlwaysOnTop:       true,
		DisableResize:     true,
		IgnoreMouseEvents: true, // 纯提示,不截获点击,避免挡住下面应用的操作
		BackgroundColour:  application.NewRGB(31, 41, 55),
		URL:               "/#toast",
		Mac: application.MacWindow{
			WindowClass: application.MacWindowClassPanel,
			PanelPreferences: application.MacPanelPreferences{
				FloatingPanel: true,
				NonActivating: true,
				UtilityWindow: true,
			},
			WindowLevel: application.MacWindowLevelStatus,
			CollectionBehavior: application.MacWindowCollectionBehaviorCanJoinAllSpaces |
				application.MacWindowCollectionBehaviorFullScreenAuxiliary,
		},
		Windows: application.WindowsWindow{
			HiddenOnTaskbar: true, // 提示窗不该在任务栏占一个按钮
		},
	}
	if toastUsesParking {
		// Windows:常驻可见,靠挪进/挪出屏幕代替显示/隐藏(原因见 toastUsesParking)。
		// 初始就放在屏幕外,避免启动时在屏幕上闪一下。
		toastOpts.Hidden = false
		toastOpts.InitialPosition = application.WindowXY
		toastOpts.X, toastOpts.Y = 0, toastParkY
	}
	toast := app.Window.NewWithOptions(toastOpts)

	// 注入 app 与窗口;并在应用关闭时自动还原系统代理。
	svc.setUI(app, win)
	svc.setToast(toast)
	app.OnShutdown(func() { svc.onShutdown() })

	// 关掉主窗口即退出应用。常驻的隐藏提示窗会让"最后一个窗口关闭即退出"失效,
	// 所以这里显式退出,避免关窗后进程还在后台跑。
	win.OnWindowEvent(events.Common.WindowClosing, func(*application.WindowEvent) {
		app.Quit()
	})

	// 启动即开始监听,并按偏好自动接管系统代理(退出时还原成接管前的设置)。
	svc.autoStart()

	// Wails 的 OnShutdown 只覆盖正常退出(关窗口 / Cmd+Q)。系统关机、活动监视器里的
	// "退出"、pkill 等发的是 SIGTERM,不处理的话系统代理会一直指着我们已经不在的端口。
	// SIGKILL 拦不住,那种情况由落盘的接管记录在下次启动时兜底。
	go func() {
		sig := make(chan os.Signal, 1)
		signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
		<-sig
		svc.onShutdown()
		os.Exit(0)
	}()

	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
