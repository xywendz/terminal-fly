//go:build windows

package bridge

import (
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/xywendz/terminal-fly/internal/app"
)

// NewService 把 Bridge 包装成 Wails 服务。
//
// application.NewService 的调用必须留在本包内：wails3 的绑定生成器靠它推断
// 服务类型，方法 ID 由 "包路径.结构体.方法名" 计算，与文件位置无关。
// 该文件带 windows 构建标签，非 Windows 平台编译时不会引入 wails 的 GUI 后端。
func NewService(a *app.App, version string) application.Service {
	b := New(a, version)
	return application.NewService(b)
}
