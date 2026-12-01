package bridge

import "github.com/xywendz/terminal-fly/internal/domain"

// GetSettings 返回设置聚合信息。
func (b *Bridge) GetSettings() (domain.Settings, error) {
	s, err := b.app.GetSettings()
	if err != nil {
		return domain.Settings{}, fail(err)
	}
	return s, nil
}

// SavePreferences 保存偏好。
func (b *Bridge) SavePreferences(prefs domain.Preferences) (domain.Preferences, error) {
	saved, err := b.app.SavePreferences(prefs)
	if err != nil {
		return domain.Preferences{}, fail(err)
	}
	return saved, nil
}

// KnownHosts 返回已信任的主机指纹。
func (b *Bridge) KnownHosts() (map[string]string, error) {
	m, err := b.app.KnownHosts()
	if err != nil {
		return nil, fail(err)
	}
	return m, nil
}

// ForgetHostKey 清除指定主机的指纹。
func (b *Bridge) ForgetHostKey(address string) error {
	return fail(b.app.ForgetHostKey(address))
}
