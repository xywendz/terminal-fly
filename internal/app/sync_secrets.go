package app

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"time"

	"github.com/xywendz/terminal-fly/internal/domain"
	"github.com/xywendz/terminal-fly/internal/platform/credential"
	"github.com/xywendz/terminal-fly/internal/platform/secretbox"
)

// buildSecrets 按本机开关读取凭证，构造待同步的凭证明文。
//
// 时间戳来自内存缓存：值与上次相同则沿用旧时间，变化或新出现才记为 now；
// 上次有、这次没有则写入空值 + now，作为"已清除"标记让其他设备同步删除。
func (m *SyncManager) buildSecrets() (domain.SyncSecrets, error) {
	m.mu.Lock()
	prev := m.secretsPlain
	syncPasswords := m.state.SyncPasswords
	syncKeys := m.state.SyncKeys
	m.mu.Unlock()

	out := domain.EmptySyncSecrets()
	if !syncPasswords && !syncKeys {
		m.mu.Lock()
		m.secretsPlain = out
		m.mu.Unlock()
		return out, nil
	}

	stamp := now()
	if syncPasswords {
		hosts, err := m.a.hosts.Load()
		if err != nil {
			return out, err
		}
		for _, h := range hosts {
			old := prev.Hosts[h.ID]
			rec := domain.SyncSecretHost{
				Password:   readSecret(credential.HostPasswordKey(h.ID), old.Password, m.a, stamp),
				Passphrase: readSecret(credential.HostPassphraseKey(h.ID), old.Passphrase, m.a, stamp),
			}
			if rec != (domain.SyncSecretHost{}) {
				out.Hosts[h.ID] = rec
			}
		}
	}
	if syncKeys {
		keys, err := m.a.keys.Load()
		if err != nil {
			return out, err
		}
		for _, k := range keys {
			old := prev.Keys[k.ID]
			rec := domain.SyncSecretKey{
				Private:    readSecret(credential.KeyPrivateKey(k.ID), old.Private, m.a, stamp),
				Passphrase: readSecret(credential.KeyPassphraseKey(k.ID), old.Passphrase, m.a, stamp),
			}
			if rec != (domain.SyncSecretKey{}) {
				out.Keys[k.ID] = rec
			}
		}
	}
	return out, nil
}

func readSecret(key string, prev domain.SyncSecretValue, a *App, stamp time.Time) domain.SyncSecretValue {
	value, err := a.cred.Get(key)
	if err != nil {
		value = ""
	}
	if value == "" {
		if prev.Value == "" {
			return prev // 保留已有的清除标记，避免每次同步都刷新时间戳
		}
		return domain.SyncSecretValue{UpdatedAt: stamp}
	}
	if prev.Value == value && !prev.UpdatedAt.IsZero() {
		return prev
	}
	return domain.SyncSecretValue{Value: value, UpdatedAt: stamp}
}

// sealedSecrets 仅在明文变化时重新加密，保证同一份明文对应稳定的密文。
func (m *SyncManager) sealedSecrets(plain domain.SyncSecrets) (string, error) {
	hash := secretsHash(plain)
	m.mu.Lock()
	if m.secretsBlob != "" && m.secretsBlobHash == hash {
		blob := m.secretsBlob
		m.mu.Unlock()
		return blob, nil
	}
	m.mu.Unlock()

	password, err := m.syncPassword()
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(plain)
	if err != nil {
		return "", err
	}
	blob, err := secretbox.Seal(password, raw)
	if err != nil {
		return "", err
	}
	m.mu.Lock()
	m.secretsBlob = blob
	m.secretsBlobHash = hash
	m.mu.Unlock()
	return blob, nil
}

func secretsHash(plain domain.SyncSecrets) string {
	b, err := json.Marshal(plain)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(b)
	return fmt.Sprintf("%x", sum)
}

func (m *SyncManager) decodeSecrets(sealed string) (domain.SyncSecrets, error) {
	out := domain.EmptySyncSecrets()
	if sealed == "" {
		return out, nil
	}
	password, err := m.syncPassword()
	if err != nil {
		return out, err
	}
	raw, err := secretbox.Open(password, sealed)
	if err != nil {
		return out, domain.NewError(domain.CodeAuth, "解密远端凭证失败，请检查同步口令", err)
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return out, fmt.Errorf("远端凭证数据格式错误: %w", err)
	}
	if out.Hosts == nil {
		out.Hosts = map[string]domain.SyncSecretHost{}
	}
	if out.Keys == nil {
		out.Keys = map[string]domain.SyncSecretKey{}
	}
	return out, nil
}

// mergePayload 合并元数据与凭证，并把合并后的凭证写回本机。
// 返回的 payload.Secrets 已经是重新加密的密文，可直接上传。
func (m *SyncManager) mergePayload(base, local, remote domain.SyncPayload, localPlain domain.SyncSecrets) (domain.SyncPayload, domain.SyncSecrets, error) {
	merged := domain.MergeSync(base, local, remote, now())
	plain := localPlain

	m.mu.Lock()
	syncPasswords := m.state.SyncPasswords
	syncKeys := m.state.SyncKeys
	m.mu.Unlock()

	locked := false
	remoteUntouched := false
	if remote.Secrets != "" && (syncPasswords || syncKeys) {
		remotePlain, err := m.decodeSecrets(remote.Secrets)
		if err != nil {
			m.markSecretsLocked(err)
			locked = true
		} else {
			m.clearSecretsLock()
			plain = domain.MergeSecrets(localPlain, remotePlain, now())
			// 内容与远端完全一致时直接沿用它的密文，避免每台设备都换一次 nonce
			// 造成无意义的再次同步。
			remoteUntouched = secretsHash(plain) == secretsHash(remotePlain)
			count, err := m.applySecrets(plain, merged.Hosts, merged.Keys, syncPasswords, syncKeys)
			if err != nil {
				return merged, plain, err
			}
			if count > 0 {
				m.a.emit(EventSyncApplied, map[string]any{"secrets_applied": count})
			}
		}
	} else if remote.Secrets == "" {
		m.clearSecretsLock()
	}

	if !syncPasswords && !syncKeys {
		merged.Secrets = ""
	} else if locked {
		// 口令不对时原样保留远端密文，切勿用空串把它从 Gist 里抹掉。
		merged.Secrets = remote.Secrets
	} else if remoteUntouched {
		m.mu.Lock()
		m.secretsBlob = remote.Secrets
		m.secretsBlobHash = secretsHash(plain)
		m.mu.Unlock()
		merged.Secrets = remote.Secrets
	} else {
		blob, err := m.sealedSecrets(plain)
		if err != nil {
			m.markSecretsLocked(err)
			merged.Secrets = remote.Secrets
		} else {
			merged.Secrets = blob
		}
	}

	m.mu.Lock()
	m.secretsPlain = plain
	m.mu.Unlock()
	return merged, plain, nil
}

// applySecrets 把凭证写入本机凭证库，只处理当前确实存在的主机/密钥。
func (m *SyncManager) applySecrets(p domain.SyncSecrets, hosts []domain.Host, keys []domain.KeyMeta, syncPasswords, syncKeys bool) (int, error) {
	hostIDs := make(map[string]struct{}, len(hosts))
	for _, h := range hosts {
		hostIDs[h.ID] = struct{}{}
	}
	keyIDs := make(map[string]struct{}, len(keys))
	for _, k := range keys {
		keyIDs[k.ID] = struct{}{}
	}

	count := 0
	if syncPasswords {
		for id, rec := range p.Hosts {
			if _, ok := hostIDs[id]; !ok {
				continue
			}
			if err := m.writeSecret(credential.HostPasswordKey(id), rec.Password, &count); err != nil {
				return count, err
			}
			if err := m.writeSecret(credential.HostPassphraseKey(id), rec.Passphrase, &count); err != nil {
				return count, err
			}
		}
	}
	if syncKeys {
		for id, rec := range p.Keys {
			if _, ok := keyIDs[id]; !ok {
				continue
			}
			if err := m.writeSecret(credential.KeyPrivateKey(id), rec.Private, &count); err != nil {
				return count, err
			}
			if err := m.writeSecret(credential.KeyPassphraseKey(id), rec.Passphrase, &count); err != nil {
				return count, err
			}
		}
	}
	return count, nil
}

func (m *SyncManager) writeSecret(key string, value domain.SyncSecretValue, count *int) error {
	if value.Value == "" && value.UpdatedAt.IsZero() {
		return nil // 这一项从未同步过，不要动本机凭证
	}
	current, err := m.a.cred.Get(key)
	if err != nil {
		current = ""
	}
	if value.Value == "" {
		if current == "" {
			return nil
		}
		if err := m.a.cred.Delete(key); err != nil {
			return domain.NewError(domain.CodeInternal, "清除同步凭证失败", err)
		}
	} else {
		if current == value.Value {
			return nil
		}
		if err := m.a.cred.Put(key, value.Value); err != nil {
			return domain.NewError(domain.CodeInternal, "保存同步凭证失败", err)
		}
	}
	*count++
	return nil
}

func (m *SyncManager) markSecretsLocked(err error) {
	m.mu.Lock()
	m.state.SecretsLocked = true
	m.state.LastError = "凭证同步受阻：" + err.Error()
	m.saveStateLocked()
	m.emitLocked()
	m.mu.Unlock()
}

func (m *SyncManager) clearSecretsLock() {
	m.mu.Lock()
	changed := m.state.SecretsLocked
	m.state.SecretsLocked = false
	if changed {
		m.saveStateLocked()
		m.emitLocked()
	}
	m.mu.Unlock()
}
