//go:build windows || darwin

// terminal-fly 桌面程序入口（Wails v3 + Vue 3）。
//
// Windows 后端是纯 Go，CGO_ENABLED=0 即可构建；
// macOS 需要 CGO（WebKit），由 build/gui.sh 在 macOS runner 上构建并打 dmg。
package main

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"runtime"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"github.com/wailsapp/wails/v3/pkg/updater"

	"github.com/xywendz/terminal-fly/internal/app"
	"github.com/xywendz/terminal-fly/internal/bridge"
	"github.com/xywendz/terminal-fly/internal/platform/singleinstance"
	"github.com/xywendz/terminal-fly/internal/selfupdate"
)

const (
	appName = "terminal-fly"

	appDescription = "轻量 SSH 终端：主机/密钥管理、命令历史与收藏、SCP 与 lrzsz 传输"

	// singleInstanceID 是命名互斥体的名字。不加 Global\ 前缀即落在当前登录
	// 会话里：多用户同时登录各能开一个，同一用户重复双击则被拦住。
	singleInstanceID = "terminal-fly-single-instance"

	// openSettingsEvent 由托盘菜单发往前端，与工具栏/快捷键共用设置对话框；
	// payload 可以是目标 tab（例如 "about"），为空则打开默认页。
	openSettingsEvent = "terminal-fly:open-settings"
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
	// 自动更新会以 helper 模式把本 exe 重新拉起（用环境变量标记）来做二进制
	// 替换。这个子进程必须就地消化掉：它启动时父进程还在运行，若走到下面的
	// 单实例检查就会被判成"重复启动"而直接退出，更新随之失败。
	updater.HandleHelperMode()

	guard, err := singleinstance.Acquire(singleInstanceID)
	switch {
	case errors.Is(err, singleinstance.ErrAlreadyRunning):
		// 系统里只允许一个实例：先提示，再把已运行实例的窗口带到前台。
		// 窗口可能被收进了托盘，所以提示里点明去哪里找。
		// 提示框标题与主窗口标题刻意不同，避免 FindWindow 认错窗口。
		singleinstance.ShowAlreadyRunning(singleinstance.Prompt{
			Title:       appName + " 已在运行",
			Message:     appName + " 已经在运行，本次启动已取消。\n\n如果没有看到窗口，请检查屏幕右下角的托盘图标。",
			WindowTitle: appName,
		})
		return
	case err != nil:
		// 锁本身出错不该拦住用户：记日志后按普通方式继续启动。
		log.Printf("单实例检查失败，按多实例方式继续: %v", err)
	default:
		defer guard.Release()
	}

	core, err := app.New(app.Options{Version: bridge.Version})
	if err != nil {
		log.Fatalf("初始化业务内核失败: %v", err)
	}

	wailsApp := application.New(application.Options{
		Name:        appName,
		Description: appDescription,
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

	// GitHub 同步在独立 goroutine 中静默运行；未登录时每轮自检后立即返回。
	core.StartSync(wailsApp.Context())

	// 手动检查更新：前端（设置页 / 状态栏）与托盘菜单共用同一条路径。
	// 更新全程在后台跑，主窗口底部的进度条只负责展示——关掉设置页、
	// 把窗口收进托盘都不会中断下载，下载校验完成后自动替换并重启。
	updatesReady := false
	checkUpdates := func() {
		if !updatesReady {
			wailsApp.Dialog.Info().
				SetTitle("检查更新").
				SetMessage("当前平台暂不支持应用内自动更新，请到仓库 Release 页面下载新版。").
				Show()
			// 同时给前端一个终态，否则进度条会停在「检查中」。
			wailsApp.Event.Emit(selfupdate.FailedEvent, "当前平台暂不支持应用内自动更新，请到仓库 Release 页面下载新版")
			return
		}
		go func() {
			if err := selfupdate.Start(wailsApp.Context(), wailsApp.Updater); err != nil {
				log.Printf("更新失败: %v", err)
			}
		}()
	}

	// 前端与托盘共用同一入口。事件监听必须在所有平台注册：否则不支持
	// 更新的平台点击按钮会静默无反应，而托盘菜单还能弹提示。
	wailsApp.Event.On(selfupdate.CheckEvent, func(_ *application.CustomEvent) { checkUpdates() })

	// 关于：版本、一句话说明、仓库地址。用系统原生对话框，托盘里点开即用。
	showAbout := func() {
		wailsApp.Dialog.Info().
			SetTitle("关于 " + appName).
			SetMessage(fmt.Sprintf("%s %s\n\n%s\n\n仓库：%s",
				appName, bridge.Version, appDescription, selfupdate.Repository)).
			Show()
	}

	// GitHub Release 自动更新：Windows 发布 exe zip，macOS 发布包含 .app 的
	// zip，两者都能被 Wails 更新器原地替换。其它平台保持正常启动，点击
	// 更新时由 checkUpdates 给出明确提示。
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		// 更新器自己会往事件总线发进度/错误；这里把它接上，前端才能画进度条。
		sender := func(name string, data ...any) { wailsApp.Event.Emit(name, data...) }
		if err := selfupdate.Init(wailsApp.Updater, bridge.Version, sender); err != nil {
			log.Printf("自动更新初始化失败（不影响正常使用）: %v", err)
		} else {
			updatesReady = true
			selfupdate.StartBackgroundChecks(wailsApp.Context(), wailsApp.Updater)
		}
	}

	window := wailsApp.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:             "main",
		Title:            appName,
		Width:            1280,
		Height:           800,
		MinWidth:         960,
		MinHeight:        600,
		BackgroundColour: application.NewRGB(20, 22, 26),
	})

	// 关闭按钮隐藏到托盘，"退出"菜单才真正结束进程，避免误关断开全部会话。
	window.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		window.Hide()
		e.Cancel()
	})

	tray := wailsApp.SystemTray.New()
	tray.SetIcon(appIcon)
	// Windows 托盘图标旁没有文字，鼠标悬停时靠 tooltip 展示项目名称。
	tray.SetTooltip(appName + " · 轻量 SSH 终端")
	trayMenu := wailsApp.Menu.New()
	trayMenu.Add("显示主窗口").OnClick(func(_ *application.Context) { window.Show().Focus() })
	trayMenu.Add("隐藏窗口").OnClick(func(_ *application.Context) { window.Hide() })
	trayMenu.Add("设置").OnClick(func(_ *application.Context) {
		window.Show().Focus()
		wailsApp.Event.Emit(openSettingsEvent)
	})
	trayMenu.AddSeparator()
	trayMenu.Add("检查更新").OnClick(func(_ *application.Context) {
		// 进度只在设置页里显示，所以从托盘触发也要把窗口和关于页一起打开。
		window.Show().Focus()
		wailsApp.Event.Emit(openSettingsEvent, "about")
		checkUpdates()
	})
	trayMenu.Add("关于 " + appName).OnClick(func(_ *application.Context) { showAbout() })
	trayMenu.AddSeparator()
	trayMenu.Add("退出 " + appName).OnClick(func(_ *application.Context) { wailsApp.Quit() })
	tray.AttachWindow(window).SetMenu(trayMenu)

	wailsApp.OnShutdown(func() { core.Close() })

	if err := wailsApp.Run(); err != nil {
		log.Fatalf("应用运行失败: %v", err)
	}
}
