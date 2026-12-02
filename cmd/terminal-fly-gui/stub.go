//go:build !windows && !darwin

// 非 Windows/macOS 平台的占位入口。
//
// 桌面壳目前面向 Windows 与 macOS 构建。保留本文件是为了让
// `go build ./...` / `go test ./...` 在任意平台都能通过，便于在 CI 的
// Linux runner 上跑单元测试。
package main

import (
	"fmt"
	"runtime"
)

func main() {
	fmt.Printf("terminal-fly 桌面端当前提供 Windows 与 macOS 构建（当前平台：%s/%s）。\n", runtime.GOOS, runtime.GOARCH)
	fmt.Println("业务内核与 SSH 层是跨平台的，可用 `go test ./internal/...` 验证。")
}
