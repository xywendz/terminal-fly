package app

import (
	"fmt"
	"strings"

	"github.com/xywendz/terminal-fly/internal/domain"
	"github.com/xywendz/terminal-fly/internal/platform/credential"
	"github.com/xywendz/terminal-fly/internal/sshx"
)

// KeyInput 是生成或导入密钥的入参。
type KeyInput struct {
	Name       string         `json:"name"`
	Type       domain.KeyType `json:"type"`
	Comment    string         `json:"comment"`
	Passphrase string         `json:"passphrase"`
	// PrivateKey 仅在导入时使用（PEM/OpenSSH 文本）。
	PrivateKey string `json:"private_key"`
}

// ListKeys 返回全部密钥元数据。
func (a *App) ListKeys() ([]domain.KeyMeta, error) {
	return a.keys.Load()
}

// GenerateKey 生成新密钥对并保存（私钥进凭证库）。
func (a *App) GenerateKey(in KeyInput) (domain.KeyMeta, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return domain.KeyMeta{}, domain.NewError(domain.CodeInvalid, "密钥名称不能为空", nil)
	}
	if err := a.ensureKeyNameFree(name, ""); err != nil {
		return domain.KeyMeta{}, err
	}

	pemBytes, meta, err := sshx.GenerateKeyPair(in.Type, in.Comment, in.Passphrase)
	if err != nil {
		return domain.KeyMeta{}, err
	}
	meta.ID = newID("key")
	meta.Name = name
	return a.persistKey(meta, pemBytes, in.Passphrase)
}

// ImportKey 导入已有私钥。
func (a *App) ImportKey(in KeyInput) (domain.KeyMeta, error) {
	raw := strings.TrimSpace(in.PrivateKey)
	if raw == "" {
		return domain.KeyMeta{}, domain.NewError(domain.CodeInvalid, "请粘贴私钥内容或选择私钥文件", nil)
	}
	pemBytes := []byte(raw)
	if !strings.HasSuffix(raw, "\n") {
		pemBytes = append(pemBytes, '\n')
	}
	_, meta, err := sshx.ImportKey(pemBytes, in.Passphrase, in.Name)
	if err != nil {
		return domain.KeyMeta{}, err
	}
	if err := a.ensureKeyNameFree(meta.Name, ""); err != nil {
		return domain.KeyMeta{}, err
	}
	meta.ID = newID("key")
	return a.persistKey(meta, pemBytes, in.Passphrase)
}

func (a *App) persistKey(meta domain.KeyMeta, pemBytes []byte, passphrase string) (domain.KeyMeta, error) {
	if err := a.cred.Put(credential.KeyPrivateKey(meta.ID), string(pemBytes)); err != nil {
		return domain.KeyMeta{}, domain.NewError(domain.CodeInternal, "保存私钥失败", err)
	}
	if passphrase != "" {
		if err := a.cred.Put(credential.KeyPassphraseKey(meta.ID), passphrase); err != nil {
			return domain.KeyMeta{}, domain.NewError(domain.CodeInternal, "保存 passphrase 失败", err)
		}
	}
	keys, err := a.keys.Load()
	if err != nil {
		return domain.KeyMeta{}, err
	}
	keys = append(keys, meta)
	if err := a.saveKeys(keys); err != nil {
		return domain.KeyMeta{}, err
	}
	return meta, nil
}

func (a *App) ensureKeyNameFree(name, exceptID string) error {
	keys, err := a.keys.Load()
	if err != nil {
		return err
	}
	for _, k := range keys {
		if k.ID != exceptID && strings.EqualFold(k.Name, name) {
			return domain.Errorf(domain.CodeConflict, "已存在同名密钥: %s", name)
		}
	}
	return nil
}

// RenameKey 修改密钥名称。
func (a *App) RenameKey(id, name string) (domain.KeyMeta, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return domain.KeyMeta{}, domain.NewError(domain.CodeInvalid, "密钥名称不能为空", nil)
	}
	if err := a.ensureKeyNameFree(name, id); err != nil {
		return domain.KeyMeta{}, err
	}
	keys, err := a.keys.Load()
	if err != nil {
		return domain.KeyMeta{}, err
	}
	for i := range keys {
		if keys[i].ID == id {
			keys[i].Name = name
			if err := a.saveKeys(keys); err != nil {
				return domain.KeyMeta{}, err
			}
			return keys[i], nil
		}
	}
	return domain.KeyMeta{}, domain.Errorf(domain.CodeNotFound, "密钥不存在: %s", id)
}

// KeyHosts 返回引用指定密钥的主机名称，用于删除前提示影响范围。
func (a *App) KeyHosts(id string) ([]string, error) {
	hosts, err := a.hosts.Load()
	if err != nil {
		return nil, err
	}
	names := make([]string, 0)
	for _, h := range hosts {
		if h.KeyID == id {
			names = append(names, h.Name)
		}
	}
	return names, nil
}

// DeleteKey 删除密钥。force 为 true 时允许强制删除：会同时清除主机上的密钥引用，
// 避免留下指向不存在密钥的"坏配置"；主机认证方式保持不变，用户需重新选择密钥。
func (a *App) DeleteKey(id string, force bool) error {
	hosts, err := a.hosts.Load()
	if err != nil {
		return err
	}
	used := make([]string, 0)
	for _, h := range hosts {
		if h.KeyID == id {
			used = append(used, h.Name)
		}
	}
	if len(used) > 0 && !force {
		return domain.Errorf(domain.CodeConflict,
			"该密钥仍被以下主机使用，请先修改主机认证方式：%s", strings.Join(used, "、"))
	}
	keys, err := a.keys.Load()
	if err != nil {
		return err
	}
	idx := -1
	for i := range keys {
		if keys[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return domain.Errorf(domain.CodeNotFound, "密钥不存在: %s", id)
	}
	keys = append(keys[:idx], keys[idx+1:]...)
	a.sync.RecordDeletion(domain.SyncTombKey, id)
	if err := a.saveKeys(keys); err != nil {
		return err
	}
	if err := a.cred.DeletePrefix(credential.KeyPrivatePrefix + id + "/"); err != nil {
		return domain.NewError(domain.CodeInternal, "清理密钥凭证失败", err)
	}
	if force && len(used) > 0 {
		for i := range hosts {
			if hosts[i].KeyID == id {
				hosts[i].KeyID = ""
				// 更新时间戳，保证这次解绑能通过同步传播到其他设备。
				hosts[i].UpdatedAt = now()
			}
		}
		if err := a.hosts.Save(hosts); err != nil {
			return domain.NewError(domain.CodeInternal, "清除主机密钥引用失败", err)
		}
		a.notify("warning", fmt.Sprintf("密钥已删除，%d 台主机的密钥引用已清除，请重新配置认证", len(used)))
	}
	return nil
}

// KeyMaterial 是导出结果。
type KeyMaterial struct {
	PublicKey   string `json:"public_key"`
	PrivateKey  string `json:"private_key,omitempty"`
	Fingerprint string `json:"fingerprint"`
}

// ExportKey 导出公钥；withPrivate 为 true 时同时返回私钥原文（界面需二次确认）。
func (a *App) ExportKey(id string, withPrivate bool) (KeyMaterial, error) {
	keys, err := a.keys.Load()
	if err != nil {
		return KeyMaterial{}, err
	}
	for _, k := range keys {
		if k.ID != id {
			continue
		}
		out := KeyMaterial{PublicKey: k.PublicKey, Fingerprint: k.Fingerprint}
		if withPrivate {
			priv, err := a.cred.Get(credential.KeyPrivateKey(id))
			if err != nil {
				return KeyMaterial{}, domain.NewError(domain.CodeInternal, errReadPrivateKey, err)
			}
			out.PrivateKey = priv
		}
		return out, nil
	}
	return KeyMaterial{}, domain.Errorf(domain.CodeNotFound, "密钥不存在: %s", id)
}

// CopyPublicKeyToHost 把公钥追加到远端 ~/.ssh/authorized_keys（需要已有可用认证）。
func (a *App) CopyPublicKeyToHost(hostID, keyID string) error {
	key, err := a.ExportKey(keyID, false)
	if err != nil {
		return err
	}
	h, err := a.GetHost(hostID)
	if err != nil {
		return err
	}
	if err := requireSSH(h, "WSL 主机不需要下发公钥"); err != nil {
		return err
	}
	client, release, err := a.acquireClient(h)
	if err != nil {
		return err
	}
	defer release()

	sess, err := client.SSH().NewSession()
	if err != nil {
		return domain.NewError(domain.CodeNetwork, "创建会话失败", err)
	}
	defer func() { _ = sess.Close() }()

	cmd := `mkdir -p ~/.ssh && chmod 700 ~/.ssh && ` +
		`grep -qxF '` + key.PublicKey + `' ~/.ssh/authorized_keys 2>/dev/null || ` +
		`echo '` + key.PublicKey + `' >> ~/.ssh/authorized_keys; ` +
		`chmod 600 ~/.ssh/authorized_keys`
	if out, err := sess.CombinedOutput(cmd); err != nil {
		return domain.NewError(domain.CodeNetwork, "写入 authorized_keys 失败: "+string(out), err)
	}
	a.notify("success", "公钥已追加到 "+h.Name+" 的 authorized_keys")
	return nil
}
