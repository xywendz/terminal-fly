//go:build windows

package wslx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/sys/windows"

	"github.com/xywendz/terminal-fly/internal/domain"
)

// wslExe 定位 wsl.exe：优先 System32 下的系统版本，找不到再退回 PATH。
func wslExe() (string, error) {
	if root := os.Getenv("SystemRoot"); root != "" {
		p := filepath.Join(root, "System32", "wsl.exe")
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, nil
		}
	}
	if p, err := exec.LookPath("wsl.exe"); err == nil {
		return p, nil
	}
	return "", domain.NewError(domain.CodeNotFound, "未检测到 wsl.exe，请先在 Windows 中安装并启用 WSL", nil)
}

// hideWindow 让子进程不创建控制台窗口：GUI 进程直接拉起控制台程序会闪黑框。
func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: windows.CREATE_NO_WINDOW,
	}
}

// runResult 是一次 wsl.exe 命令的执行结果。
type runResult struct {
	stdout []byte
	stderr []byte
	code   int
}

// runWSL 执行一条 wsl.exe 命令（不经过默认 shell），带超时。
//
// 进程启动失败（找不到 wsl.exe 等）返回 error；进程以非 0 退出码结束不算 error，
// 由调用方根据 code/stderr 判断。
func runWSL(ctx context.Context, timeout time.Duration, distro, user, dir string, command ...string) (runResult, error) {
	exe, err := wslExe()
	if err != nil {
		return runResult{}, err
	}
	args, err := buildExecArgs(distro, user, dir, command...)
	if err != nil {
		return runResult{}, err
	}
	return runExe(ctx, timeout, exe, args...)
}

// runExe 执行外部命令并收集 stdout/stderr。
func runExe(ctx context.Context, timeout time.Duration, exe string, args ...string) (runResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, exe, args...)
	hideWindow(cmd)
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	err := cmd.Run()
	res := runResult{stdout: out.Bytes(), stderr: errBuf.Bytes()}
	if ctx.Err() == context.DeadlineExceeded {
		return res, domain.NewError(domain.CodeNetwork, "WSL 操作超时", ctx.Err())
	}
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			res.code = ee.ExitCode()
			return res, nil
		}
		return res, domain.NewError(domain.CodeInternal, "启动 wsl.exe 失败: "+err.Error(), err)
	}
	return res, nil
}

// failureMessage 从 stderr 提取首行可读错误，没有时退回 stdout 或退出码描述。
func failureMessage(res runResult) string {
	if line := firstLine(decodeWSLText(res.stderr)); line != "" {
		return line
	}
	if line := firstLine(decodeWSLText(res.stdout)); line != "" {
		return line
	}
	return fmt.Sprintf("退出码 %d", res.code)
}
