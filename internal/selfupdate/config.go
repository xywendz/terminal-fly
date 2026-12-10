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
	// CheckEvent 由前端触发，请求立即检查一次更新。
	CheckEvent = "terminal-fly:check-updates"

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
)

// Init 配置 app.Updater。返回错误表示本次运行不支持自动更新，
// 应用本身仍然正常启动。
func Init(u *updater.Updater, version string) error {
	if u == nil {
		return fmt.Errorf("selfupdate: updater 未就绪")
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
		Window:             builtinWindow(),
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
			if err := check(ctx, u, false); err != nil {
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
				if err := check(ctx, u, false); err != nil {
					log.Printf("自动检查更新失败: %v", err)
				}
			case <-ctx.Done():
				return
			}
		}
	}()
}

// CheckNow 执行一次用户可见的检查：即使已是最新也会打开更新窗口。
func CheckNow(ctx context.Context, u *updater.Updater) error {
	return check(ctx, u, true)
}

func check(ctx context.Context, u *updater.Updater, alwaysShow bool) error {
	if u == nil {
		return fmt.Errorf("selfupdate: updater 未就绪")
	}
	if !checkMu.TryLock() {
		return nil // 已有检查在进行，忽略重复请求
	}
	defer checkMu.Unlock()
	if ctx == nil {
		ctx = context.Background()
	}
	checkCtx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()

	if !alwaysShow {
		release, err := u.Check(checkCtx)
		if err != nil {
			return fmt.Errorf("selfupdate: 检查更新失败: %w", err)
		}
		if release == nil {
			return nil
		}
	}
	if err := u.CheckAndInstall(checkCtx); err != nil {
		return fmt.Errorf("selfupdate: 打开更新窗口失败: %w", err)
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
