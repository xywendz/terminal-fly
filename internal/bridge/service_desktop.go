//go:build windows || darwin

package bridge

import (
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/xywendz/terminal-fly/internal/app"
)

// NewService 把 Bridge 包装成 Wails 服务。
//
// application.NewService 的调用必须留在本包内：wails3 的绑定生成器靠它推断
// 服务类型，方法 ID 由 "包路径.结构体.方法名" 计算，与文件位置无关。
// 该文件在 Windows/macOS 构建时引入；其它平台（如 CI 的 Linux runner）不编译，
// 避免 `go test ./internal/...` 依赖 WebKit/GTK 等 GUI 系统库。
func NewService(a *app.App, version string) application.Service {
	b := New(a, version)
	return application.NewService(b)
}
