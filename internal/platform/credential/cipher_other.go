//go:build !windows

package credential

import (
	"os"
	"path/filepath"
	"strings"
)

// 非 Windows 平台使用 AES-256-GCM。主密钥优先取 TERMINAL_FLY_MASTER_KEY；
// 未设置时取"主机名 + 用户目录 + USER"，并附带常见变体作为历史候选。
// 第一次成功解密后密钥会写入 credential.key，之后不再依赖这些易变信息。

func platformCipher(dir string) (Cipher, error) {
	return newAESCipher(dir, fallbackSecrets())
}

// fallbackSecrets 按优先级返回候选主密钥。第一项用于常规派生，其余只在
// 解密失败时尝试：macOS 更新可能改变主机名（含/不含 .local），从 Finder
// 启动也可能让 USER 为空，这些情况都可能让旧派生值失配。
func fallbackSecrets() []string {
	secrets := make([]string, 0, 12)
	if v := os.Getenv(masterKeyEnv); v != "" {
		secrets = append(secrets, v)
	}
	host, home, user := fallbackParts()
	for _, h := range hostVariants(host) {
		for _, u := range userVariants(home, user) {
			secrets = append(secrets, joinFallback(h, home, u))
		}
	}
	return dedupeStrings(secrets)
}

func fallbackParts() (host, home, user string) {
	host, _ = os.Hostname()
	home, _ = os.UserHomeDir()
	// 保持与旧实现一致：USER 与 USERNAME 直接拼接，无分隔符。
	user = os.Getenv("USER") + os.Getenv("USERNAME")
	return
}

func joinFallback(host, home, user string) string {
	return "terminal-fly-local|" + host + "|" + home + "|" + user
}

func hostVariants(host string) []string {
	out := make([]string, 0, 3)
	add := func(v string) {
		if v != "" && !containsString(out, v) {
			out = append(out, v)
		}
	}
	add(host)
	add(strings.TrimSuffix(host, ".local"))
	if host != "" && !strings.HasSuffix(host, ".local") {
		add(host + ".local")
	}
	return out
}

func userVariants(home, user string) []string {
	out := make([]string, 0, 3)
	add := func(v string) {
		if v != "" && !containsString(out, v) {
			out = append(out, v)
		}
	}
	add(user)
	if home != "" && home != string(filepath.Separator) {
		add(filepath.Base(home))
	}
	// GUI 启动时 USER 可能为空，旧值也可能本来就没有用户后缀。
	add("")
	return out
}

func dedupeStrings(in []string) []string {
	out := make([]string, 0, len(in))
	for _, v := range in {
		if !containsString(out, v) {
			out = append(out, v)
		}
	}
	return out
}

func containsString(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}
