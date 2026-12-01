package sshx

import (
	"io"
	"sync"
	"time"

	"github.com/trzsz/trzsz-go/trzsz"
	"golang.org/x/crypto/ssh"

	"github.com/xywendz/terminal-fly/internal/domain"
)

const (
	// outputFlushDelay 是终端输出合批的时间窗口。SSH 一次读可能只有几十字节，
	// 逐块走 IPC 会让渲染抖动，合批后既降低事件数量又保持"跟手"的延迟感。
	outputFlushDelay = 12 * time.Millisecond
	// outputMaxBatch 是单次事件的字节上限，防止 cat 大文件时一次塞爆前端。
	outputMaxBatch = 64 * 1024
)

// ShellOptions 描述打开交互式 Shell 的参数。
type ShellOptions struct {
	Term string
	Cols int
	Rows int
	// DownloadDir 是 lrzsz/trzsz 下载落盘目录；为空时弹系统对话框。
	DownloadDir string
	// UploadDir 是上传对话框的默认起始目录。
	UploadDir string
	// DisableZmodem 为 true 时不接管 rz/sz 协议。
	DisableZmodem bool

	OnData     func(data []byte)
	OnExit     func(reason string)
	OnTransfer func(transferring bool)
}

// Session 是一条交互式 Shell 会话。
//
// 数据通路：
//
//	远端 stdout ──► TrzszFilter ──► outputSink ──► 前端（base64 字节流）
//	前端输入   ──► io.Pipe    ──► TrzszFilter ──► 远端 stdin
//
// 中间插入 TrzszFilter 使 rz/sz/trz/tsz 可以直接工作：过滤器会识别协议握手、
// 接管文件内容，其余字节原样透传，终端界面无需感知。
type Session struct {
	ID     string
	client *Client

	sess   *ssh.Session
	inputW *io.PipeWriter
	filter *trzsz.TrzszFilter
	sink   *outputSink

	mu     sync.Mutex
	cols   int
	rows   int
	closed bool
}

// NewShell 在已建立的连接上打开交互式 Shell。
func (c *Client) NewShell(id string, opts ShellOptions) (*Session, error) {
	sess, err := c.ssh.NewSession()
	if err != nil {
		return nil, domain.NewError(domain.CodeNetwork, "创建 SSH 会话失败，连接可能已断开", err)
	}

	term := opts.Term
	if term == "" {
		term = "xterm-256color"
	}
	cols, rows := opts.Cols, opts.Rows
	if cols <= 0 {
		cols = 80
	}
	if rows <= 0 {
		rows = 24
	}

	modes := ssh.TerminalModes{
		ssh.ECHO:          1,
		ssh.TTY_OP_ISPEED: 14400,
		ssh.TTY_OP_OSPEED: 14400,
	}
	if err := sess.RequestPty(term, rows, cols, modes); err != nil {
		_ = sess.Close()
		return nil, domain.NewError(domain.CodeNetwork,
			"申请伪终端失败，服务端可能禁用了 PTY", err)
	}

	serverIn, err := sess.StdinPipe()
	if err != nil {
		_ = sess.Close()
		return nil, domain.NewError(domain.CodeInternal, "获取会话输入管道失败", err)
	}
	serverOut, err := sess.StdoutPipe()
	if err != nil {
		_ = sess.Close()
		return nil, domain.NewError(domain.CodeInternal, "获取会话输出管道失败", err)
	}

	clientInR, clientInW := io.Pipe()
	sink := newOutputSink(opts.OnData)

	options := trzsz.TrzszOptions{
		TerminalColumns: int32(cols),
		EnableZmodem:    !opts.DisableZmodem,
	}
	filter := trzsz.NewTrzszFilter(clientInR, sink, serverIn, serverOut, options)
	if opts.DownloadDir != "" {
		filter.SetDefaultDownloadPath(opts.DownloadDir)
	}
	if opts.UploadDir != "" {
		filter.SetDefaultUploadPath(opts.UploadDir)
	}
	if opts.OnTransfer != nil {
		filter.SetTransferStateCallback(opts.OnTransfer)
	}

	if err := sess.Shell(); err != nil {
		filter.Close()
		_ = sess.Close()
		return nil, domain.NewError(domain.CodeNetwork, "启动远程 Shell 失败", err)
	}

	s := &Session{
		ID:     id,
		client: c,
		sess:   sess,
		inputW: clientInW,
		filter: filter,
		sink:   sink,
		cols:   cols,
		rows:   rows,
	}

	go func() {
		waitErr := sess.Wait()
		reason := "远程会话已结束"
		if waitErr != nil {
			reason = waitErr.Error()
			var exitErr *ssh.ExitError
			if asExitError(waitErr, &exitErr) {
				reason = "退出码 " + itoa(exitErr.ExitStatus())
			}
		}
		sink.Close()
		filter.Close()
		_ = clientInW.Close()
		s.mu.Lock()
		s.closed = true
		s.mu.Unlock()
		if opts.OnExit != nil {
			opts.OnExit(reason)
		}
	}()

	return s, nil
}

// Write 把前端输入写入远端。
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
	if _, err := s.inputW.Write(data); err != nil {
		return domain.NewError(domain.CodeNetwork, "写入远程会话失败", err)
	}
	return nil
}

// Resize 同步终端窗口尺寸到远端与本地过滤器。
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
	if err := s.sess.WindowChange(rows, cols); err != nil {
		return domain.NewError(domain.CodeNetwork, "同步终端尺寸失败", err)
	}
	s.filter.SetTerminalColumns(int32(cols))
	return nil
}

// UploadFiles 触发一次 trz/rz 上传（需远端已在等待接收）。
func (s *Session) UploadFiles(paths []string) error {
	if len(paths) == 0 {
		return domain.NewError(domain.CodeInvalid, "未选择任何文件", nil)
	}
	if err := s.filter.UploadFiles(paths); err != nil {
		return domain.NewError(domain.CodeInternal, "上传失败: "+err.Error(), err)
	}
	return nil
}

// Transferring 报告当前是否处于文件传输中。
func (s *Session) Transferring() bool {
	return s.filter.IsTransferringFiles()
}

// Size 返回当前终端尺寸。
func (s *Session) Size() (cols, rows int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cols, s.rows
}

// Close 关闭会话（不关闭底层连接）。
func (s *Session) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.mu.Unlock()

	s.sink.Close()
	s.filter.Close()
	_ = s.inputW.Close()
	_ = s.sess.Close()
	return nil
}

// outputSink 是终端输出的合批出口。
//
// 它实现 io.WriteCloser 供 TrzszFilter 使用，Close 只是停止发送，
// 不会关闭任何真实资源——过滤器的生命周期由会话自己管理。
type outputSink struct {
	mu     sync.Mutex
	buf    []byte
	timer  *time.Timer
	emit   func([]byte)
	closed bool
}

func newOutputSink(emit func([]byte)) *outputSink {
	return &outputSink{emit: emit}
}

func (s *outputSink) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return len(p), nil
	}
	s.buf = append(s.buf, p...)
	if len(s.buf) >= outputMaxBatch {
		batch := s.buf
		s.buf = nil
		s.mu.Unlock()
		s.deliver(batch)
		return len(p), nil
	}
	if s.timer == nil {
		s.timer = time.AfterFunc(outputFlushDelay, s.flush)
	}
	s.mu.Unlock()
	return len(p), nil
}

func (s *outputSink) flush() {
	s.mu.Lock()
	s.timer = nil
	if len(s.buf) == 0 || s.closed {
		s.buf = nil
		s.mu.Unlock()
		return
	}
	batch := s.buf
	s.buf = nil
	s.mu.Unlock()
	s.deliver(batch)
}

func (s *outputSink) deliver(batch []byte) {
	if s.emit == nil || len(batch) == 0 {
		return
	}
	// 复制一份，避免上层异步使用时与后续 Write 共享底层数组。
	out := make([]byte, len(batch))
	copy(out, batch)
	s.emit(out)
}

func (s *outputSink) Close() error {
	s.mu.Lock()
	s.closed = true
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
	s.buf = nil
	s.mu.Unlock()
	return nil
}

// asExitError 是 errors.As 的薄封装，避免在热路径重复写类型断言。
func asExitError(err error, target **ssh.ExitError) bool {
	e, ok := err.(*ssh.ExitError)
	if ok {
		*target = e
	}
	return ok
}

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [8]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
