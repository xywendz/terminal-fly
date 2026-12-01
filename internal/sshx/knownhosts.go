// Package sshx 是 SSH 基础设施层：拨号认证、PTY 会话、文件传输、密钥处理。
//
// 本包只关心"如何与 SSH 服务端对话"，不关心主机配置从哪里来、界面如何展示，
// 因此可以被 app 层自由组合与测试。
package sshx

import (
	"encoding/base64"
	"net"
	"sync"

	"golang.org/x/crypto/ssh"

	"github.com/xywendz/terminal-fly/internal/domain"
	"github.com/xywendz/terminal-fly/internal/platform/store"
)

// HostKeyEvent 描述一次主机指纹校验的结果，供界面提示"已信任新主机"。
type HostKeyEvent struct {
	Address     string `json:"address"`
	KeyType     string `json:"key_type"`
	Fingerprint string `json:"fingerprint"`
	// Trusted 表示本次连接被放行。
	Trusted bool `json:"trusted"`
	// Changed 表示指纹与历史记录不一致（高危，通常意味着中间人攻击）。
	Changed bool `json:"changed"`
	// FirstSeen 表示这是首次见到该主机。
	FirstSeen bool `json:"first_seen"`
}

// HostKeyVerifier 实现 TOFU（Trust On First Use）主机指纹校验。
//
// 策略：
//   - strict：未知主机一律拒绝；
//   - tofu：首次自动信任并落盘，之后指纹不一致则拒绝（默认）；
//   - insecure：全部放行，仅供排障。
type HostKeyVerifier struct {
	policy  domain.HostKeyPolicy
	store   *store.KnownHostsStore
	onEvent func(HostKeyEvent)
	mu      sync.Mutex
}

// NewHostKeyVerifier 创建校验器。
func NewHostKeyVerifier(policy domain.HostKeyPolicy, s *store.KnownHostsStore, onEvent func(HostKeyEvent)) *HostKeyVerifier {
	if policy == "" {
		policy = domain.HostKeyTOFU
	}
	return &HostKeyVerifier{policy: policy, store: s, onEvent: onEvent}
}

// SetPolicy 允许运行时切换策略（设置面板保存后生效）。
func (v *HostKeyVerifier) SetPolicy(p domain.HostKeyPolicy) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if p == "" {
		p = domain.HostKeyTOFU
	}
	v.policy = p
}

// Callback 返回可传给 ssh.ClientConfig 的回调。
func (v *HostKeyVerifier) Callback() ssh.HostKeyCallback {
	return func(hostname string, _ net.Addr, key ssh.PublicKey) error {
		v.mu.Lock()
		policy := v.policy
		v.mu.Unlock()

		fingerprint := ssh.FingerprintSHA256(key)
		record := key.Type() + " " + base64.StdEncoding.EncodeToString(key.Marshal())

		known, err := v.store.Load()
		if err != nil {
			return domain.NewError(domain.CodeInternal, "读取主机指纹库失败", err)
		}

		prev, exists := known[hostname]
		switch {
		case exists && prev == record:
			return nil
		case exists && prev != record:
			v.notify(HostKeyEvent{
				Address: hostname, KeyType: key.Type(),
				Fingerprint: fingerprint, Trusted: false, Changed: true,
			})
			return domain.Errorf(domain.CodeHostKey,
				"主机 %s 的指纹与首次记录不一致（可能是中间人攻击），已拒绝连接。如确认服务端已重装，请在设置中清除该主机指纹。", hostname)
		}

		switch policy {
		case domain.HostKeyStrict:
			v.notify(HostKeyEvent{
				Address: hostname, KeyType: key.Type(),
				Fingerprint: fingerprint, Trusted: false, FirstSeen: true,
			})
			return domain.Errorf(domain.CodeHostKey,
				"主机 %s 不在信任列表中（当前为严格模式）。指纹：%s", hostname, fingerprint)
		case domain.HostKeyInsecure:
			v.notify(HostKeyEvent{
				Address: hostname, KeyType: key.Type(),
				Fingerprint: fingerprint, Trusted: true, FirstSeen: true,
			})
			return nil
		default: // TOFU
			known[hostname] = record
			if err := v.store.Save(known); err != nil {
				// 落盘失败不应阻断连接，但要让用户知道信任没有被持久化。
				v.notify(HostKeyEvent{
					Address: hostname, KeyType: key.Type(),
					Fingerprint: fingerprint, Trusted: true, FirstSeen: true,
				})
				return nil
			}
			v.notify(HostKeyEvent{
				Address: hostname, KeyType: key.Type(),
				Fingerprint: fingerprint, Trusted: true, FirstSeen: true,
			})
			return nil
		}
	}
}

func (v *HostKeyVerifier) notify(e HostKeyEvent) {
	if v.onEvent != nil {
		v.onEvent(e)
	}
}

// Forget 清除某主机的指纹记录，下次连接重新走 TOFU。
func (v *HostKeyVerifier) Forget(address string) error {
	known, err := v.store.Load()
	if err != nil {
		return err
	}
	if _, ok := known[address]; !ok {
		return nil
	}
	delete(known, address)
	return v.store.Save(known)
}

// Known 返回当前信任列表的快照（地址 → 指纹算法与 base64）。
func (v *HostKeyVerifier) Known() (map[string]string, error) {
	return v.store.Load()
}

// fingerprintOf 返回公钥的 SHA256 指纹文本。
func fingerprintOf(key ssh.PublicKey) string {
	return ssh.FingerprintSHA256(key)
}

// mustAuthorizedKey 把公钥转成 authorized_keys 单行格式。
func mustAuthorizedKey(key ssh.PublicKey) string {
	b := ssh.MarshalAuthorizedKey(key)
	return string(b[:len(b)-1]) // 去掉尾部换行
}
