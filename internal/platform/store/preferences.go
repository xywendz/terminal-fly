package store

import (
	"sync"

	"github.com/xywendz/terminal-fly/internal/domain"
	"github.com/xywendz/terminal-fly/internal/platform/jsonfile"
)

// PreferencesStore 持久化用户偏好。
type PreferencesStore struct {
	path string
	mu   sync.Mutex
}

// NewPreferencesStore 创建偏好存储。
func NewPreferencesStore(path string) *PreferencesStore {
	return &PreferencesStore{path: path}
}

// Load 读取偏好；文件缺失时返回默认值。
func (s *PreferencesStore) Load() (domain.Preferences, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	prefs := domain.DefaultPreferences()
	if _, err := jsonfile.Read(s.path, &prefs); err != nil {
		return prefs, err
	}
	normalizePreferences(&prefs)
	return prefs, nil
}

// Save 写入偏好。
func (s *PreferencesStore) Save(prefs domain.Preferences) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	normalizePreferences(&prefs)
	return jsonfile.Write(s.path, prefs)
}

// normalizePreferences 修正越界或空值，保证界面拿到的配置一定可用。
func normalizePreferences(p *domain.Preferences) {
	def := domain.DefaultPreferences()
	if p.Theme == "" {
		p.Theme = def.Theme
	}
	if p.FontFamily == "" {
		p.FontFamily = def.FontFamily
	}
	if p.FontSize < 8 || p.FontSize > 40 {
		p.FontSize = def.FontSize
	}
	if p.LineHeight < 1 || p.LineHeight > 3 {
		p.LineHeight = def.LineHeight
	}
	if p.CursorStyle == "" {
		p.CursorStyle = def.CursorStyle
	}
	if p.Scrollback < 200 || p.Scrollback > 200000 {
		p.Scrollback = def.Scrollback
	}
	if p.HistoryLimit < 100 || p.HistoryLimit > 100000 {
		p.HistoryLimit = def.HistoryLimit
	}
	if p.HostKeyPolicy == "" {
		p.HostKeyPolicy = def.HostKeyPolicy
	}
	if p.ClickBehavior != "insert" && p.ClickBehavior != "execute" {
		p.ClickBehavior = def.ClickBehavior
	}
	if p.Language == "" {
		p.Language = def.Language
	}
}
