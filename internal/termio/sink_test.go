package termio

import (
	"bytes"
	"sync"
	"testing"
	"time"
)

func TestSinkBatchesWithinWindow(t *testing.T) {
	var mu sync.Mutex
	var got [][]byte
	s := NewSink(func(b []byte) {
		mu.Lock()
		got = append(got, b)
		mu.Unlock()
	})
	defer func() { _ = s.Close() }()

	_, _ = s.Write([]byte("hel"))
	_, _ = s.Write([]byte("lo"))

	mu.Lock()
	n := len(got)
	mu.Unlock()
	if n != 0 {
		t.Fatalf("未到窗口就投递了: %d", n)
	}

	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		mu.Lock()
		n = len(got)
		mu.Unlock()
		if n == 1 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 1 || !bytes.Equal(got[0], []byte("hello")) {
		t.Fatalf("合批结果不对: %q", got)
	}
}

func TestSinkFlushesAtMaxBatch(t *testing.T) {
	var got []byte
	s := NewSink(func(b []byte) { got = append(got, b...) })
	defer func() { _ = s.Close() }()

	payload := bytes.Repeat([]byte("x"), MaxBatch)
	if _, err := s.Write(payload); err != nil {
		t.Fatalf("write: %v", err)
	}
	if len(got) != MaxBatch {
		t.Fatalf("达到上限应立即投递，实际 %d 字节", len(got))
	}
}

func TestSinkCloseStopsDelivery(t *testing.T) {
	delivered := 0
	s := NewSink(func(b []byte) { delivered++ })
	_, _ = s.Write([]byte("abc"))
	_ = s.Close()
	// Close 之后的写入不报错也不投递。
	if n, err := s.Write([]byte("def")); err != nil || n != 3 {
		t.Fatalf("close 后写入应静默丢弃: n=%d err=%v", n, err)
	}
	time.Sleep(40 * time.Millisecond)
	if delivered != 0 {
		t.Fatalf("Close 后不应再投递，实际 %d 次", delivered)
	}
}
