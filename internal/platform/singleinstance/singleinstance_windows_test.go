//go:build windows

package singleinstance

import (
	"errors"
	"testing"
)

// 同一个进程里两次 Acquire 同名互斥体，第二次必须报 ErrAlreadyRunning。
//
// 这条用例同时守住一个坑：x/sys 的 windows.CreateMutex 在"互斥体已存在"时
// 返回的是有效句柄 + nil error，只有自己取 GetLastError 才能区分，
// 换成那套 API 会让单实例检查静默失效。
func TestAcquireRejectsSecondHolder(t *testing.T) {
	name := "terminal-fly-singleinstance-test"

	first, err := Acquire(name)
	if err != nil {
		t.Fatalf("首次获取失败: %v", err)
	}

	second, err := Acquire(name)
	if !errors.Is(err, ErrAlreadyRunning) {
		t.Fatalf("第二次获取应返回 ErrAlreadyRunning，实际 err=%v guard=%v", err, second)
	}

	// 释放后应能重新获取：这是"退出应用后还能再次启动"的保证。
	first.Release()
	third, err := Acquire(name)
	if err != nil {
		t.Fatalf("释放后重新获取失败: %v", err)
	}
	third.Release()
}

func TestAcquireRejectsEmptyName(t *testing.T) {
	if _, err := Acquire(""); err == nil {
		t.Fatal("空互斥体名应当报错")
	}
}
