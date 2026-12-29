// Package termio 提供终端会话共用的输出合批能力。
//
// SSH 会话与本地 WSL 会话都把底层读到的原始字节流写进 Sink，由它按时间窗口
// 或字节上限合并后再交给上层：逐块走 IPC 会让渲染抖动，合批后既降低事件数量
// 又保持「跟手」的延迟感。
package termio

import (
	"sync"
	"time"
)

const (
	// FlushDelay 是终端输出合批的时间窗口。底层一次读可能只有几十字节。
	FlushDelay = 12 * time.Millisecond
	// MaxBatch 是单次投递的字节上限，防止 cat 大文件时一次塞爆前端。
	MaxBatch = 64 * 1024
)

// Sink 是终端输出的合批出口。
//
// 它实现 io.WriteCloser 供会话层使用；Close 只是停止发送，不会关闭任何真实资源——
// 底层管道/进程的生命周期由会话自己管理。
type Sink struct {
	mu     sync.Mutex
	buf    []byte
	timer  *time.Timer
	emit   func([]byte)
	closed bool
}

// NewSink 创建合批出口；emit 为 nil 时静默丢弃。
func NewSink(emit func([]byte)) *Sink {
	return &Sink{emit: emit}
}

// Write 把字节追加到缓冲区：达到上限立即投递，否则等待时间窗口到期。
func (s *Sink) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return len(p), nil
	}
	s.buf = append(s.buf, p...)
	if len(s.buf) >= MaxBatch {
		batch := s.buf
		s.buf = nil
		s.mu.Unlock()
		s.deliver(batch)
		return len(p), nil
	}
	if s.timer == nil {
		s.timer = time.AfterFunc(FlushDelay, s.flush)
	}
	s.mu.Unlock()
	return len(p), nil
}

func (s *Sink) flush() {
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

func (s *Sink) deliver(batch []byte) {
	if s.emit == nil || len(batch) == 0 {
		return
	}
	// 复制一份，避免上层异步使用时与后续 Write 共享底层数组。
	out := make([]byte, len(batch))
	copy(out, batch)
	s.emit(out)
}

// Close 停止投递并释放缓冲；可重复调用。
func (s *Sink) Close() error {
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
