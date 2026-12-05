// Package singleinstance 保证同一用户会话内只有一个 terminal-fly 进程在运行。
//
// 为什么不用锁文件：进程被任务管理器结束、蓝屏、断电都会留下"僵尸锁"，
// 下次启动就得靠 pid 存活探测甚至人工删文件来兜底。Windows 的命名互斥体
// 由内核持有，进程一退出（无论怎么退出）立刻释放，没有残留问题。
//
// 重复启动时的处理分两步：先弹系统提示（新进程里弹，用户一定能看到），
// 再尽量把已运行实例的主窗口带到前台（它可能被收进了托盘）。
package singleinstance

import "errors"

// ErrAlreadyRunning 表示同名的唯一实例锁已被别的进程持有。
var ErrAlreadyRunning = errors.New("singleinstance: 已有实例在运行")

// Prompt 描述重复启动时展示给用户的内容。
type Prompt struct {
	// Title 提示框标题，为空时用 "terminal-fly"。
	Title string
	// Message 提示正文，为空时用默认文案。
	Message string
	// WindowTitle 已运行实例的主窗口标题。非空时会尝试把它带到前台；
	// 窗口隐藏到托盘时同样能按标题找到。
	WindowTitle string
}
