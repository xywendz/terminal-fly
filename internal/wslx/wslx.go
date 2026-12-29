// Package wslx 封装 Windows 上访问本地 WSL 发行版的能力：
// 发行版探测、基于 ConPTY 的交互式会话，以及经 wsl.exe 走 tar 管道的文件操作。
//
// 设计约束：
//   - 用户可控字段（发行版/用户/目录/路径）只作为独立 argv 传给 wsl.exe 的具体
//     可执行文件，不拼 shell 命令，避免注入与多层引号转义；
//   - 真正的系统调用全部在 *_windows.go 中，纯逻辑（参数拼装、输出解码、解析、
//     tar 打包/解包、校验）放在跨平台文件里，便于在任意平台跑单元测试；
//   - 非 Windows 平台由 wslx_other.go 提供同签名桩实现，返回 ErrUnsupported。
package wslx

import (
	"time"

	"github.com/xywendz/terminal-fly/internal/domain"
)

// ErrUnsupported 表示当前平台不支持 WSL。
var ErrUnsupported error = domain.NewError(domain.CodeInvalid, "当前平台不支持 WSL", nil)

// ErrCanceled 表示传输被用户取消。
var ErrCanceled error = domain.NewError(domain.CodeCanceled, "传输已取消", nil)

// Distro 是一个已注册的 WSL 发行版。
type Distro struct {
	Name      string `json:"name"`
	Version   int    `json:"version"`
	IsDefault bool   `json:"is_default"`
}

// Status 是一次探测的结果。
type Status struct {
	Available bool     `json:"available"`
	Reason    string   `json:"reason,omitempty"`
	Distros   []Distro `json:"distros"`
}

// SessionOptions 描述打开一个 WSL 交互式终端所需的参数。
type SessionOptions struct {
	Distro string
	User   string
	Dir    string
	Term   string
	Cols   int
	Rows   int

	OnData func(data []byte)
	OnExit func(reason string)
}

// ProgressFunc 汇报传输进度；transferred 与 total 均为字节。
type ProgressFunc func(transferred, total int64)

// TransferOptions 描述一次 WSL 文件传输。
type TransferOptions struct {
	Recursive bool
	Progress  ProgressFunc
	// Cancel 关闭时尽快中止传输（已传输的部分保留）。
	Cancel <-chan struct{}
}

const (
	// probeTimeout 是枚举发行版等管理命令的超时。
	probeTimeout = 3 * time.Second
	// opTimeout 是普通文件操作的单次超时（WSL2 冷启动可能 5–15s）。
	opTimeout = 30 * time.Second
	// testTimeout 是「测试连接」的超时。
	testTimeout = 30 * time.Second
	// progressInterval 是进度回调的最小间隔。
	progressInterval = 120 * time.Millisecond
)
