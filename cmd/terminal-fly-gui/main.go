//go:build windows || darwin

// terminal-fly 桌面程序入口（Wails v3 + Vue 3）。
//
// Windows 后端是纯 Go，CGO_ENABLED=0 即可构建；
// macOS 需要 CGO（WebKit），由 build/gui.sh 在 macOS runner 上构建并打 dmg。
package main

import (
	"embed"
	"io/fs"
	"log"
	"net/http"
	"runtime"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/xywendz/terminal-fly/internal/app"
	"github.com/xywendz/terminal-fly/internal/bridge"
	"github.com/xywendz/terminal-fly/internal/selfupdate"
)

// 前端构建产物由 build/gui.ps1 从 frontend/dist 复制到 assets/。
//
//go:embed all:assets
var assets embed.FS

//go:embed icon.png
var appIcon []byte

// assetFS 去掉嵌入目录的 assets/ 前缀，让 index.html 位于 FS 根，
// BundledAssetFileServer 才能以 "/" 直接提供单页应用。
func assetFS() fs.FS {
	sub, err := fs.Sub(assets, "assets")
	if err != nil {
		log.Fatalf("前端资源嵌入异常: %v", err)
	}
	return sub
}

// emitter 把 Wails 事件总线适配成 app.Emitter。
type emitter struct{ wailsApp *application.App }

func (e emitter) Emit(name string, data ...any) { e.wailsApp.Event.Emit(name, data...) }

// noCacheAssets 强制 WebView 不缓存内嵌资源。
//
// 前端产物虽然带内容哈希文件名，但 index.html 本身没有；一旦 WebView2
// 缓存了旧 index.html，就会引用已被新构建淘汰的旧 bundle——表现为
// "升级后界面还是老样子"。资源全部来自本地嵌入 FS，禁用缓存没有任何
// 性能代价，却能保证每次启动跑的都是本 exe 内嵌的那一版。
func noCacheAssets(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

func main() {
	core, err := app.New(app.Options{Version: bridge.Version})
	if err != nil {
		log.Fatalf("初始化业务内核失败: %v", err)
	}

	wailsApp := application.New(application.Options{
		Name:        "terminal-fly",
		Description: "轻量 SSH 终端：主机/密钥管理、命令历史与收藏、SCP 与 lrzsz 传输",
		Icon:        appIcon,
		Services: []application.Service{
			bridge.NewService(core, bridge.Version),
		},
		Assets: application.AssetOptions{
			Handler:    application.BundledAssetFileServer(assetFS()),
			Middleware: noCacheAssets,
		},
		Windows: application.WindowsOptions{},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
	})

	// 后端事件（终端数据流、传输进度）通过事件总线推给前端。
	core.SetEmitter(emitter{wailsApp: wailsApp})

	// GitHub Release 自动更新：目前更新产物只有 Windows zip，其它平台
	// 跳过初始化，应用正常启动（matchAsset 不会选中非 Windows 资产）。
	if runtime.GOOS == "windows" {
		if err := selfupdate.Init(wailsApp.Updater, bridge.Version); err != nil {
			log.Printf("自动更新初始化失败（不影响正常使用）: %v", err)
		} else {
			wailsApp.Event.On(selfupdate.CheckEvent, func(_ *application.CustomEvent) {
				go func() {
					if err := selfupdate.CheckNow(wailsApp.Context(), wailsApp.Updater); err != nil {
						log.Printf("检查更新失败: %v", err)
					}
				}()
			})
			selfupdate.StartBackgroundChecks(wailsApp.Context(), wailsApp.Updater)
		}
	}

	window := wailsApp.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:      "main",
		Title:     "terminal-fly",
		Width:     1280,
		Height:    800,
		MinWidth:  960,
		MinHeight: 600,
		BackgroundColour: application.NewRGB(20, 22, 26),
	})

	// 关闭按钮隐藏到托盘，"退出"菜单才真正结束进程，避免误关断开全部会话。
	window.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		window.Hide()
		e.Cancel()
	})

	tray := wailsApp.SystemTray.New()
	tray.SetIcon(appIcon)
	trayMenu := wailsApp.Menu.New()
	trayMenu.Add("显示主窗口").OnClick(func(_ *application.Context) { window.Show().Focus() })
	trayMenu.Add("隐藏窗口").OnClick(func(_ *application.Context) { window.Hide() })
	trayMenu.AddSeparator()
	trayMenu.Add("退出 terminal-fly").OnClick(func(_ *application.Context) { wailsApp.Quit() })
	tray.AttachWindow(window).SetMenu(trayMenu)

	wailsApp.OnShutdown(func() { core.Close() })

	if err := wailsApp.Run(); err != nil {
		log.Fatalf("应用运行失败: %v", err)
	}
}
