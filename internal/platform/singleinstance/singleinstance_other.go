//go:build !windows

package singleinstance

// 非 Windows 平台暂不启用单实例约束。
//
// 需求只覆盖 Windows 桌面版（exe 双击场景）；macOS 上 Finder 默认就倾向于
// 复用已运行的 .app，贸然在这里退出进程反而可能让"应用打不开"。真要做，
// 应该走 NSWorkspace 激活已有实例，而不是简单退出，留待后续按需实现。

// Guard 在非 Windows 平台是空壳。
type Guard struct{}

// Release 无操作。
func (g *Guard) Release() {}

// Acquire 总是成功，等同于不限制实例数量。
func Acquire(string) (*Guard, error) { return &Guard{}, nil }

// ShowAlreadyRunning 无操作。
func ShowAlreadyRunning(Prompt) {}
