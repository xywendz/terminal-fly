// Package selfupdate 把 Wails v3 内置更新器接到本项目的 GitHub Releases。
//
// 本包只做配置：下载、校验、替换二进制与重启都由 Wails 负责，避免自己实现
// "覆盖正在运行的可执行文件"这种平台差异极大的逻辑。
package selfupdate

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/updater"
	"github.com/wailsapp/wails/v3/pkg/updater/providers/github"
)

const (
	// CheckEvent 由前端触发，请求立即执行一次更新流程（检查 → 下载 → 替换）。
	CheckEvent = "terminal-fly:check-updates"

	// StartedEvent 表示一次用户可见的更新流程真正开始了。前端收到后才把
	// 底部进度条切到「检查中」——后台静默检查不会发这个事件，所以启动时
	// 的例行检查不会在界面上闪一下。
	StartedEvent = "terminal-fly:update-started"

	// FailedEvent 携带更新器事件没覆盖到的失败（如替换二进制失败）。
	// 检查/下载/校验阶段的错误由 wails:updater:error 负责，前端去重。
	FailedEvent = "terminal-fly:update-failed"

	// repository 必须与 git remote origin 一致。GitHub provider 把
	// /releases/latest 的 404 当成"已是最新"，写错 owner 会让更新静默失效。
	repository    = "xywendz/terminal-fly"
	checksumAsset = "checksums.txt"
	assetNameBase = "terminal-fly-gui"

	// Repository 是仓库的对外地址，供设置页"关于"展示；与更新检查共用一份配置。
	Repository = "https://github.com/" + repository

	checkInterval = 6 * time.Hour
	// A slow mirror can take longer than the old 10m/5m limits for a full
	// release archive. The outer context must outlast the HTTP client timeout
	// so the client is the one reporting a useful download error.
	checkTimeout  = 35 * time.Minute
	helperTimeout = 45 * time.Second
	initialDelay  = 10 * time.Second
	httpTimeout   = 30 * time.Minute

	// restartGrace 是「下载完成」到「进程退出、helper 换二进制」之间的停顿。
	// 留一点时间让前端把"即将自动重启"显示出来，否则窗口会在进度条还没画完
	// 时直接消失，看起来像崩溃。
	restartGrace = 3 * time.Second

	platformWindows = "windows"
	platformDarwin  = "darwin"
	archAmd64       = "amd64"
	archUniversal   = "universal"
)

// gitDescribe 匹配 `git describe --tags` 的 v1.2.3-4-gdeadbee 形式。
// SemVer 会把 "-4-gdeadbee" 当成预发布版本，导致 tag 反而"更旧"；
// 把距离移进 build metadata 后，这类构建与基础 tag 比较相等。
var gitDescribe = regexp.MustCompile(`^([vV]?\d+\.\d+\.\d+)-(\d+)-(g[0-9a-fA-F]+)$`)

var (
	checkMu sync.Mutex

	// emit 由宿主注入（Wails 事件总线）。本包用它发布 StartedEvent /
	// FailedEvent 这类更新器自己不会发的事件。
	emit = func(string, ...any) {}
)

func report(name string, data ...any) {
	if emit != nil {
		emit(name, data...)
	}
}

// Init 配置 app.Updater。返回错误表示本次运行不支持自动更新，
// 应用本身仍然正常启动。
//
// sender 是宿主的事件发送函数；进度、错误等事件由更新器直接发到这条总线，
// 前端据此在窗口底部画进度条。
func Init(u *updater.Updater, version string, sender func(name string, data ...any)) error {
	if u == nil {
		return fmt.Errorf("selfupdate: updater 未就绪")
	}
	if sender != nil {
		emit = sender
	}
	// Drop stale partial releases before anything can be downloaded. The
	// transport shares this cache so it can publish the checked asset's size
	// and digest into the cache key and metadata.
	cache := newResumeCache()
	cache.prune(resumeCacheTTL)
	transport := newGitHubAssetTransport(http.DefaultTransport, githubAPIURL, cache)
	provider, err := github.New(github.Config{
		Repository:    repository,
		ChecksumAsset: checksumAsset,
		AssetMatcher:  matchAsset,
		HTTPClient: &http.Client{
			Transport: transport,
			Timeout:   httpTimeout,
		},
	})
	if err != nil {
		return fmt.Errorf("selfupdate: 配置 GitHub provider 失败: %w", err)
	}
	return u.Init(updater.Config{
		CurrentVersion:     normalizeVersion(version),
		Providers:          []updater.Provider{newFastProvider(provider, transport)},
		HelperReadyTimeout: helperTimeout,
		// WindowNone：不再另开更新窗口。主窗口底部的进度条承担全部反馈，
		// 关掉设置页或隐藏窗口都不影响后端继续下载。
		Window: updater.WindowNone,
	})
}

// StartBackgroundChecks 启动后延迟检查一次，之后按固定间隔轮询。
// 后台检查在没有新版本时保持静默，不打扰用户。
func StartBackgroundChecks(ctx context.Context, u *updater.Updater) {
	go func() {
		timer := time.NewTimer(initialDelay)
		defer timer.Stop()
		select {
		case <-timer.C:
			if err := checkQuietly(ctx, u); err != nil {
				log.Printf("自动检查更新失败: %v", err)
			}
		case <-ctx.Done():
			return
		}

		ticker := time.NewTicker(checkInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				if err := checkQuietly(ctx, u); err != nil {
					log.Printf("自动检查更新失败: %v", err)
				}
			case <-ctx.Done():
				return
			}
		}
	}()
}

// Start 执行一次用户可见的更新：检查 → 下载 → 校验 → 自动替换并重启。
//
// 整条流程都在后端 goroutine 里跑，进度经更新器事件推给前端；因此关掉设置
// 页、把窗口收进托盘都不会中断下载。重复点击直接忽略（返回 nil）。
func Start(ctx context.Context, u *updater.Updater) error {
	if u == nil {
		return fmt.Errorf("selfupdate: updater 未就绪")
	}
	// 用户明确要求更新：如果只是后台例行检查占着锁，等它结束再继续；
	// 如果正在下载/校验，重复点击直接忽略（界面那边也在忙）。
	if !checkMu.TryLock() {
		if u.State() != updater.StateChecking {
			return nil
		}
		checkMu.Lock()
	}
	defer checkMu.Unlock()
	if ctx == nil {
		ctx = context.Background()
	}
	flowCtx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()

	// 只有真正拿到执行权才宣告开始，否则前端会被重复点击切回"检查中"。
	report(StartedEvent)
	if err := install(flowCtx, u); err != nil {
		report(FailedEvent, err.Error())
		return err
	}
	return nil
}

// install 推进到"可执行文件已被替换"为止：必要时先检查，再下载校验，
// 最后交给 helper 在进程退出后换二进制。
func install(ctx context.Context, u *updater.Updater) error {
	switch u.State() {
	case updater.StateDownloading, updater.StateVerifying, updater.StateInstalling:
		return nil
	case updater.StateReady:
		// 上次已经下载校验完，只是还没替换：直接重启。
		return u.Restart(ctx)
	case updater.StateAvailable:
		// 后台检查已经拿到新版本，省掉一次网络往返。
	default:
		release, err := u.Check(ctx)
		if err != nil {
			return fmt.Errorf("selfupdate: 检查更新失败: %w", err)
		}
		if release == nil {
			return nil
		}
	}

	if err := u.DownloadAndInstall(ctx); err != nil {
		return fmt.Errorf("selfupdate: 下载更新失败: %w", err)
	}
	// 给前端留出显示"已就绪，即将重启"的时间，再让进程退出交给 helper 替换。
	select {
	case <-time.After(restartGrace):
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := u.Restart(ctx); err != nil {
		return fmt.Errorf("selfupdate: 替换可执行文件失败: %w", err)
	}
	return nil
}

// checkQuietly 只检查不安装：发现新版本时更新器会发 update-available 事件，
// 前端据此提示，但不会自动下载——工作到一半被强制重启比晚几天升级更糟。
func checkQuietly(ctx context.Context, u *updater.Updater) error {
	if u == nil {
		return fmt.Errorf("selfupdate: updater 未就绪")
	}
	if !checkMu.TryLock() {
		return nil // 已有检查或下载在进行
	}
	defer checkMu.Unlock()
	switch u.State() {
	case updater.StateAvailable, updater.StateDownloading, updater.StateVerifying,
		updater.StateInstalling, updater.StateReady:
		return nil // 已有待安装版本，不必重复检查覆盖它
	}
	if ctx == nil {
		ctx = context.Background()
	}
	checkCtx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	if _, err := u.Check(checkCtx); err != nil {
		return fmt.Errorf("selfupdate: 检查更新失败: %w", err)
	}
	return nil
}

// normalizeVersion 把 git describe 输出整理成 SemVer 可比较的形式。
func normalizeVersion(version string) string {
	v := strings.TrimSpace(version)
	if v == "" {
		return "dev"
	}
	if m := gitDescribe.FindStringSubmatch(v); m != nil {
		return m[1] + "+" + m[2] + "." + m[3]
	}
	return v
}

// matchAsset 选择发布工作流产出的可原地替换归档。
//
// Windows 只认 amd64 exe zip；macOS 优先同架构 zip，其次 universal zip。
// dmg / exe 安装包是首次安装用的，不能被更新器当成替换载荷。
func matchAsset(req updater.CheckRequest, assets []github.ReleaseAsset) int {
	platform := strings.ToLower(req.Platform)
	arch := strings.ToLower(req.Arch)
	var candidates []string

	switch platform {
	case platformWindows:
		if arch == "" {
			arch = archAmd64
		}
		if arch != archAmd64 {
			return -1
		}
		candidates = []string{
			fmt.Sprintf("%s-%s-%s.zip", assetNameBase, platform, arch),
			fmt.Sprintf("%s-%s.zip", assetNameBase, platform),
			assetNameBase + ".zip",
		}
	case platformDarwin:
		if arch == "" {
			arch = runtime.GOARCH
		}
		candidates = []string{
			fmt.Sprintf("%s-%s-%s.zip", assetNameBase, platform, arch),
			fmt.Sprintf("%s-%s-%s.zip", assetNameBase, platform, archUniversal),
			fmt.Sprintf("%s-%s.zip", assetNameBase, platform),
		}
	default:
		return -1
	}

	for _, name := range candidates {
		for i, asset := range assets {
			if strings.EqualFold(asset.Name, name) {
				return i
			}
		}
	}
	return -1
}
