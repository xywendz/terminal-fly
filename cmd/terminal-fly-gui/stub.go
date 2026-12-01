//go:build !windows

// 非 Windows 平台的占位入口。
//
// terminal-fly 的桌面壳目前只针对 Windows 构建（GitHub 自动更新产物也只有
// Windows）。保留本文件是为了让 `go build ./...` / `go test ./...` 在任意平台
// 都能通过，便于在 CI 的 Linux runner 上跑单元测试。
package main

import (
	"fmt"
	"runtime"
)

func main() {
	fmt.Printf("terminal-fly 桌面端当前仅提供 Windows 构建（当前平台：%s/%s）。\n", runtime.GOOS, runtime.GOARCH)
	fmt.Println("业务内核与 SSH 层是跨平台的，可用 `go test ./internal/...` 验证。")
}
