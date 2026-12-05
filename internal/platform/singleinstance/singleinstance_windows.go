//go:build windows

package singleinstance

import (
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Win32 入口。用 LazySystemDLL 而不是 NewLazyDLL：后者按 DLL 搜索顺序加载，
// 当前目录里有同名 DLL 时会被劫持。
var (
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")
	user32   = windows.NewLazySystemDLL("user32.dll")

	procCreateMutexW        = kernel32.NewProc("CreateMutexW")
	procMessageBoxW         = user32.NewProc("MessageBoxW")
	procFindWindowW         = user32.NewProc("FindWindowW")
	procShowWindow          = user32.NewProc("ShowWindow")
	procSetForegroundWindow = user32.NewProc("SetForegroundWindow")
)

// MessageBox 样式位与 ShowWindow 命令，见 winuser.h。
const (
	mbOK            = 0x00000000
	mbIconInfo      = 0x00000040
	mbSetForeground = 0x00010000
	mbTopmost       = 0x00040000
	swRestore       = 9
)

// Guard 持有命名互斥体。Release 只是提前释放，进程退出时内核也会回收。
type Guard struct{ handle windows.Handle }

// Release 释放互斥体，之后其它进程可以重新获取。
func (g *Guard) Release() {
	if g == nil || g.handle == 0 {
		return
	}
	_ = windows.CloseHandle(g.handle)
	g.handle = 0
}

// Acquire 尝试创建名为 name 的命名互斥体。
//
// 名字不带 Global\ 前缀时落在当前登录会话的命名空间里：多用户同时登录
// 各能开一个实例，同一用户重复双击则被拦住。
func Acquire(name string) (*Guard, error) {
	if name == "" {
		return nil, errors.New("singleinstance: 互斥体名不能为空")
	}
	ptr, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}

	// 这里必须自己拿 GetLastError：x/sys 的 windows.CreateMutex 只在句柄为 0
	// 时返回 error，而"互斥体已存在"是一次成功调用（返回有效句柄 +
	// ERROR_ALREADY_EXISTS），用它判断永远判不出来。
	h, _, lastErr := procCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(ptr)))
	if h == 0 {
		return nil, fmt.Errorf("singleinstance: 创建互斥体失败: %w", lastErr)
	}
	if errors.Is(lastErr, windows.ERROR_ALREADY_EXISTS) {
		_ = windows.CloseHandle(windows.Handle(h))
		return nil, ErrAlreadyRunning
	}
	return &Guard{handle: windows.Handle(h)}, nil
}

// ShowAlreadyRunning 弹出系统提示，并尽量把已运行实例的窗口带到前台。
//
// 返回后调用方应立即退出，否则系统里会出现第二个进程。
func ShowAlreadyRunning(p Prompt) {
	if p.WindowTitle != "" {
		activateWindow(p.WindowTitle)
	}

	title := p.Title
	if title == "" {
		title = "terminal-fly"
	}
	text := p.Message
	if text == "" {
		text = "terminal-fly 已经在运行。"
	}
	titlePtr, err := windows.UTF16PtrFromString(title)
	if err != nil {
		return
	}
	textPtr, err := windows.UTF16PtrFromString(text)
	if err != nil {
		return
	}
	// MB_SETFOREGROUND / MB_TOPMOST：即使主窗口刚被置前，提示框也要在最上层，
	// 否则用户可能只看到窗口弹出来却不知道发生了什么。
	_, _, _ = procMessageBoxW.Call(0,
		uintptr(unsafe.Pointer(textPtr)),
		uintptr(unsafe.Pointer(titlePtr)),
		mbOK|mbIconInfo|mbSetForeground|mbTopmost)
}

// activateWindow 按标题查找窗口（隐藏的窗口同样能找到），恢复并置前。
func activateWindow(title string) {
	ptr, err := windows.UTF16PtrFromString(title)
	if err != nil {
		return
	}
	hwnd, _, _ := procFindWindowW.Call(0, uintptr(unsafe.Pointer(ptr)))
	if hwnd == 0 {
		return
	}
	_, _, _ = procShowWindow.Call(hwnd, swRestore)
	_, _, _ = procSetForegroundWindow.Call(hwnd)
}
