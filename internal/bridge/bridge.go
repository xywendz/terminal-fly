// Package bridge 把业务内核（internal/app）以 JSON 门面方法的形式暴露给前端。
//
// 约定：
//   - 所有方法只使用可 JSON 序列化的参数与返回值，不暴露 context.Context；
//   - 方法按业务模块分文件：主机 / 密钥 / 收藏 / 历史 / 会话 / 传输 / 设置；
//   - 错误统一经 fail() 包装成 "[code] message" 文本，前端据错误码分支处理，
//     这样无需在 Wails 的 Promise reject 通道里塞结构化对象。
package bridge

import (
	"fmt"
	"strings"

	"github.com/xywendz/terminal-fly/internal/app"
	"github.com/xywendz/terminal-fly/internal/domain"
	"github.com/xywendz/terminal-fly/internal/selfupdate"
)

// Version 由构建脚本经 -ldflags "-X .../internal/bridge.Version=..." 注入。
var Version = "dev"

// Bridge 是暴露给前端唯一的服务实例。
type Bridge struct {
	app     *app.App
	version string
}

// New 构造 Bridge。
func New(a *app.App, version string) *Bridge {
	v := strings.TrimSpace(version)
	if v == "" {
		v = Version
	}
	return &Bridge{app: a, version: v}
}

// fail 把业务错误转换成带错误码前缀的文本错误。
//
// 前端解析约定：[code] message。例如 "[auth_failed] 认证失败…"。
func fail(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("[%s] %s", domain.CodeOf(err), domain.MessageOf(err))
}

// AppInfo 是应用元信息。
type AppInfo struct {
	Version    string `json:"version"`
	DataDir    string `json:"data_dir"`
	CipherName string `json:"cipher_name"`
	Repository string `json:"repository"`
}

// Info 返回应用版本与数据目录。
func (b *Bridge) Info() AppInfo {
	return AppInfo{
		Version:    b.version,
		DataDir:    b.app.DataDir(),
		CipherName: b.app.CipherName(),
		Repository: selfupdate.Repository,
	}
}

// Ping 用于前端探测后端是否就绪。
func (b *Bridge) Ping() string { return "pong" }
