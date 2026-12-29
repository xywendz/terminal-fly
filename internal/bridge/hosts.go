package bridge

import (
	"github.com/xywendz/terminal-fly/internal/app"
	"github.com/xywendz/terminal-fly/internal/domain"
	"github.com/xywendz/terminal-fly/internal/wslx"
)

// ListHosts 返回全部主机配置。
func (b *Bridge) ListHosts() ([]domain.Host, error) {
	hosts, err := b.app.ListHosts()
	if err != nil {
		return nil, fail(err)
	}
	return hosts, nil
}

// GetHost 按 ID 返回单台主机。
func (b *Bridge) GetHost(id string) (domain.Host, error) {
	h, err := b.app.GetHost(id)
	if err != nil {
		return domain.Host{}, fail(err)
	}
	return h, nil
}

// SaveHost 新增或更新主机。
func (b *Bridge) SaveHost(in app.HostInput) (domain.Host, error) {
	h, err := b.app.SaveHost(in)
	if err != nil {
		return domain.Host{}, fail(err)
	}
	return h, nil
}

// DeleteHost 删除主机及其凭证。
func (b *Bridge) DeleteHost(id string) error {
	return fail(b.app.DeleteHost(id))
}

// TestHost 测试连接（保存前验证）。
func (b *Bridge) TestHost(in app.HostInput) (app.TestHostResult, error) {
	res, err := b.app.TestHost(in)
	if err != nil {
		return res, fail(err)
	}
	return res, nil
}

// WSLStatus 返回本机 WSL 可用性与发行版列表。
func (b *Bridge) WSLStatus() wslx.Status {
	return b.app.WSLStatus()
}

// Groups 返回主机分组列表。
func (b *Bridge) Groups() ([]string, error) {
	groups, err := b.app.Groups()
	if err != nil {
		return nil, fail(err)
	}
	return groups, nil
}

// CreateGroup 新建分组（允许为空）。
func (b *Bridge) CreateGroup(name string) ([]string, error) {
	groups, err := b.app.CreateGroup(name)
	if err != nil {
		return nil, fail(err)
	}
	return groups, nil
}

// RenameGroup 重命名分组并迁移组内主机。
func (b *Bridge) RenameGroup(oldName, nextName string) ([]string, error) {
	groups, err := b.app.RenameGroup(oldName, nextName)
	if err != nil {
		return nil, fail(err)
	}
	return groups, nil
}

// DeleteGroup 删除分组，组内主机移动到 moveTo（空串表示取消分组）。
func (b *Bridge) DeleteGroup(name, moveTo string) ([]string, error) {
	groups, err := b.app.DeleteGroup(name, moveTo)
	if err != nil {
		return nil, fail(err)
	}
	return groups, nil
}

// ListKeys 返回全部密钥元数据。
func (b *Bridge) ListKeys() ([]domain.KeyMeta, error) {
	keys, err := b.app.ListKeys()
	if err != nil {
		return nil, fail(err)
	}
	return keys, nil
}

// GenerateKey 生成密钥对。
func (b *Bridge) GenerateKey(in app.KeyInput) (domain.KeyMeta, error) {
	k, err := b.app.GenerateKey(in)
	if err != nil {
		return domain.KeyMeta{}, fail(err)
	}
	return k, nil
}

// ImportKey 导入已有私钥。
func (b *Bridge) ImportKey(in app.KeyInput) (domain.KeyMeta, error) {
	k, err := b.app.ImportKey(in)
	if err != nil {
		return domain.KeyMeta{}, fail(err)
	}
	return k, nil
}

// RenameKey 重命名密钥。
func (b *Bridge) RenameKey(id, name string) (domain.KeyMeta, error) {
	k, err := b.app.RenameKey(id, name)
	if err != nil {
		return domain.KeyMeta{}, fail(err)
	}
	return k, nil
}

// KeyHosts 返回引用密钥的主机名称。
func (b *Bridge) KeyHosts(id string) ([]string, error) {
	names, err := b.app.KeyHosts(id)
	if err != nil {
		return nil, fail(err)
	}
	return names, nil
}

// DeleteKey 删除密钥；force 为 true 时同时清除主机上的引用。
func (b *Bridge) DeleteKey(id string, force bool) error {
	return fail(b.app.DeleteKey(id, force))
}

// ExportKey 导出公钥（withPrivate 为 true 时含私钥）。
func (b *Bridge) ExportKey(id string, withPrivate bool) (app.KeyMaterial, error) {
	m, err := b.app.ExportKey(id, withPrivate)
	if err != nil {
		return app.KeyMaterial{}, fail(err)
	}
	return m, nil
}

// CopyPublicKeyToHost 把公钥追加到远端 authorized_keys。
func (b *Bridge) CopyPublicKeyToHost(hostID, keyID string) error {
	return fail(b.app.CopyPublicKeyToHost(hostID, keyID))
}
