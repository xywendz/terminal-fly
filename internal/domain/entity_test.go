package domain

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// time.Time 是结构体，omitempty 对零值无效；必须用 omitzero，
// 否则前端会收到 "0001-01-01T00:00:00Z" 并把它当成真实时间显示。
func TestZeroLastUsedAtIsOmitted(t *testing.T) {
	for name, value := range map[string]any{
		"host":    Host{},
		"command": Command{},
	} {
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if strings.Contains(string(data), "last_used_at") {
			t.Fatalf("%s 的零值 LastUsedAt 被序列化了: %s", name, data)
		}
	}
}

func TestNonZeroLastUsedAtIsKept(t *testing.T) {
	value := Command{LastUsedAt: time.Date(2026, 12, 1, 20, 5, 57, 0, time.UTC)}
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"last_used_at":"2026-12-01T20:05:57Z"`) {
		t.Fatalf("非零时间被丢掉: %s", data)
	}
}
