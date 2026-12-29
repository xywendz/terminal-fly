package wslx

import (
	"io"
	"time"
)

// progressReporter 节流进度回调，并把已传输字节数换算成 0..total 之间的值。
type progressReporter struct {
	report ProgressFunc
	total  int64
	done   int64
	last   time.Time
}

func newProgressReporter(report ProgressFunc, total int64) *progressReporter {
	return &progressReporter{report: report, total: total}
}

func (p *progressReporter) add(n int64) {
	if n <= 0 {
		return
	}
	p.done += n
	p.emit(false)
}

func (p *progressReporter) emit(force bool) {
	if p.report == nil {
		return
	}
	now := time.Now()
	if !force && now.Sub(p.last) < progressInterval {
		return
	}
	p.last = now
	done := p.done
	if p.total > 0 && done > p.total {
		done = p.total
	}
	p.report(done, p.total)
}

func (p *progressReporter) finish() {
	if p.report == nil {
		return
	}
	if p.total > 0 {
		p.report(p.total, p.total)
		return
	}
	p.report(p.done, 0)
}

// countingWriter 把写入量计入进度。
type countingWriter struct {
	w   io.Writer
	rep *progressReporter
}

func (c *countingWriter) Write(b []byte) (int, error) {
	n, err := c.w.Write(b)
	c.rep.add(int64(n))
	return n, err
}

// countingReader 把读取量计入进度。
type countingReader struct {
	r   io.Reader
	rep *progressReporter
}

func (c *countingReader) Read(b []byte) (int, error) {
	n, err := c.r.Read(b)
	c.rep.add(int64(n))
	return n, err
}
