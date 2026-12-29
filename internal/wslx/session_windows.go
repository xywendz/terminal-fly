//go:build windows

package wslx

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/UserExistsError/conpty"

	"github.com/xywendz/terminal-fly/internal/domain"
	"github.com/xywendz/terminal-fly/internal/termio"
)

// Session 是一条交互式 WSL 终端会话：ConPTY 托管 wsl.exe，Linux 侧得到真 PTY。
//
// 数据通路：
//
//	ConPTY 输出 ──► termio.Sink ──► 前端（base64 字节流）
//	前端输入    ──► Write ──► ConPTY 输入管道 ──► Linux pty
//	窗口尺寸    ──► Resize ──► ResizePseudoConsole ──► SIGWINCH
type Session struct {
	ID     string
	cpty   *conpty.ConPty
	sink   *termio.Sink
	onExit func(string)

	// waitCtx 让 Close 能打断 readLoop 里阻塞的 Wait，避免 Close 卡到进程自然退出。
	waitCtx    context.Context
	cancelWait context.CancelFunc
	// waitMu 串行化 Wait 与 Close：conpty.Close 会关闭 Wait 正在使用的进程句柄。
	waitMu sync.Mutex

	mu     sync.Mutex
	cols   int
	rows   int
	closed bool

	exitOnce sync.Once
}

// NewSession 启动 wsl.exe 并接入伪终端。
func NewSession(id string, opts SessionOptions) (*Session, error) {
	exe, err := wslExe()
	if err != nil {
		return nil, err
	}
	args, err := buildLaunchArgs(opts.Distro, opts.User, opts.Dir)
	if err != nil {
		return nil, err
	}
	cmdline := buildCommandLine(exe, args)

	cols, rows := opts.Cols, opts.Rows
	if cols <= 0 {
		cols = 80
	}
	if rows <= 0 {
		rows = 24
	}

	cpty, err := conpty.Start(cmdline, conpty.ConPtyDimensions(cols, rows))
	if err != nil {
		if errors.Is(err, conpty.ErrConPtyUnsupported) {
			return nil, domain.NewError(domain.CodeInternal,
				"当前 Windows 版本不支持伪终端（需 Windows 10 1809 及以上）", err)
		}
		return nil, domain.NewError(domain.CodeInternal, "启动 WSL 失败: "+err.Error(), err)
	}

	waitCtx, cancelWait := context.WithCancel(context.Background())
	s := &Session{
		ID:         id,
		cpty:       cpty,
		sink:       termio.NewSink(opts.OnData),
		onExit:     opts.OnExit,
		waitCtx:    waitCtx,
		cancelWait: cancelWait,
		cols:       cols,
		rows:       rows,
	}
	go s.readLoop()
	return s, nil
}

// readLoop 持续读取 ConPTY 输出；读到 EOF/错误后等待进程退出并回调 OnExit。
func (s *Session) readLoop() {
	buf := make([]byte, 32*1024)
	for {
		n, err := s.cpty.Read(buf)
		if n > 0 {
			chunk := make([]byte, n)
			copy(chunk, buf[:n])
			_, _ = s.sink.Write(chunk)
		}
		if err != nil {
			break
		}
	}
	s.sink.Close()

	s.waitMu.Lock()
	code, _ := s.cpty.Wait(s.waitCtx)
	s.waitMu.Unlock()

	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		// 主动关闭由 app 层发状态，这里不再重复回调。
		return
	}
	s.exitOnce.Do(func() {
		if s.onExit != nil {
			s.onExit(exitReason(code))
		}
	})
}

func exitReason(code uint32) string {
	if code == 0 {
		return "WSL 会话已结束"
	}
	return fmt.Sprintf("退出码 %d", code)
}

// Write 把前端输入写入伪终端。
func (s *Session) Write(data []byte) error {
	if len(data) == 0 {
		return nil
	}
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return domain.NewError(domain.CodeInvalid, "会话已关闭", nil)
	}
	if _, err := s.cpty.Write(data); err != nil {
		return domain.NewError(domain.CodeNetwork, "写入 WSL 会话失败", err)
	}
	return nil
}

// Resize 同步终端尺寸（触发 Linux 侧 SIGWINCH）。
func (s *Session) Resize(cols, rows int) error {
	if cols <= 0 || rows <= 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.cols, s.rows = cols, rows
	if err := s.cpty.Resize(cols, rows); err != nil {
		return domain.NewError(domain.CodeInternal, "同步终端尺寸失败", err)
	}
	return nil
}

// Size 返回当前终端尺寸。
func (s *Session) Size() (cols, rows int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cols, s.rows
}

// Close 关闭会话并终止 wsl.exe；可重复调用。
func (s *Session) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.mu.Unlock()

	s.sink.Close()
	// 先打断可能正在进行的 Wait，再关闭 conpty 句柄并终止进程。
	s.cancelWait()
	s.waitMu.Lock()
	_ = s.cpty.Close()
	s.waitMu.Unlock()
	return nil
}
