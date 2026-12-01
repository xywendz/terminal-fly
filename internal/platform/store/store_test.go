package store

import (
	"path/filepath"
	"testing"

	"github.com/xywendz/terminal-fly/internal/domain"
)

func TestPreferencesNormalize(t *testing.T) {
	p := domain.Preferences{
		Theme:          "",
		FontSize:       200,
		LineHeight:     0,
		Scrollback:     10,
		HistoryLimit:   1,
		ClickBehavior:  "bogus",
		HostKeyPolicy:  "",
		Language:       "",
		FontFamily:     "",
		CursorStyle:    "",
	}
	normalizePreferences(&p)
	def := domain.DefaultPreferences()

	if p.FontSize != def.FontSize {
		t.Fatalf("越界字号应回落到默认值, got %d", p.FontSize)
	}
	if p.Scrollback != def.Scrollback {
		t.Fatalf("越界回滚行数应回落, got %d", p.Scrollback)
	}
	if p.HistoryLimit != def.HistoryLimit {
		t.Fatalf("越界历史上限应回落, got %d", p.HistoryLimit)
	}
	if p.ClickBehavior != def.ClickBehavior {
		t.Fatalf("非法点击行为应回落, got %q", p.ClickBehavior)
	}
	if p.HostKeyPolicy != def.HostKeyPolicy {
		t.Fatalf("空指纹策略应回落为 TOFU, got %q", p.HostKeyPolicy)
	}
	if p.Theme != def.Theme || p.CursorStyle != def.CursorStyle {
		t.Fatal("空主题/光标样式应回落")
	}
}

func TestPreferencesRoundTrip(t *testing.T) {
	dir := t.TempDir()
	s := NewPreferencesStore(filepath.Join(dir, "config.json"))

	want := domain.DefaultPreferences()
	want.FontSize = 16
	want.Theme = "dark"
	if err := s.Save(want); err != nil {
		t.Fatalf("保存失败: %v", err)
	}

	got, err := s.Load()
	if err != nil {
		t.Fatalf("读取失败: %v", err)
	}
	if got.FontSize != 16 || got.Theme != "dark" {
		t.Fatalf("读写不一致: %+v", got)
	}
}

func TestHostStoreEmptyFile(t *testing.T) {
	dir := t.TempDir()
	s := NewHostStore(filepath.Join(dir, "hosts.json"))

	hosts, err := s.Load()
	if err != nil {
		t.Fatalf("读取空文件失败: %v", err)
	}
	if hosts == nil {
		t.Fatal("应返回空切片而不是 nil，避免前端遍历时报错")
	}
	if len(hosts) != 0 {
		t.Fatalf("应为空, got %d", len(hosts))
	}
}
