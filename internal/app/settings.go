package app

import (
	"github.com/xywendz/terminal-fly/internal/domain"
)

// GetSettings 返回设置面板所需的聚合信息。
func (a *App) GetSettings() (domain.Settings, error) {
	prefs, err := a.prefs.Load()
	if err != nil {
		return domain.Settings{}, err
	}
	return domain.Settings{
		Preferences: prefs,
		DataDir:     a.paths.Dir,
		Version:     a.version,
		CipherName:  a.cred.Name(),
		Platform:    platform(),
	}, nil
}

// SavePreferences 保存偏好并立即生效（主机指纹策略会同步到校验器）。
func (a *App) SavePreferences(prefs domain.Preferences) (domain.Preferences, error) {
	if err := a.prefs.Save(prefs); err != nil {
		return domain.Preferences{}, domain.NewError(domain.CodeInternal, "保存设置失败", err)
	}
	saved, err := a.prefs.Load()
	if err != nil {
		return domain.Preferences{}, err
	}
	a.verifier.SetPolicy(saved.HostKeyPolicy)
	return saved, nil
}

// KnownHosts 返回已信任的主机指纹列表。
func (a *App) KnownHosts() (map[string]string, error) {
	return a.verifier.Known()
}

// ForgetHostKey 清除某主机的指纹，下次连接重新走首次信任流程。
func (a *App) ForgetHostKey(address string) error {
	if err := a.verifier.Forget(address); err != nil {
		return domain.NewError(domain.CodeInternal, "清除主机指纹失败", err)
	}
	return nil
}
