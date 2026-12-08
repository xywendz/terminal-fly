package credential

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAESCipherKeySurvivesSecretChange(t *testing.T) {
	dir := t.TempDir()
	c, err := newAESCipher(dir, []string{"first-secret"})
	if err != nil {
		t.Fatal(err)
	}
	ct, err := c.Encrypt([]byte("private-key"))
	if err != nil {
		t.Fatal(err)
	}
	plain, err := c.Decrypt(ct)
	if err != nil {
		t.Fatal(err)
	}
	if string(plain) != "private-key" {
		t.Fatalf("解密结果不正确: %q", plain)
	}
	if _, err := os.Stat(filepath.Join(dir, keyFileName)); err != nil {
		t.Fatalf("首次成功解密后应持久化密钥: %v", err)
	}

	// 模拟 macOS 更新后主机名/USER 变化：常规派生值完全不同，
	// 但已落盘的密钥必须继续可用。
	next, err := newAESCipher(dir, []string{"changed-secret"})
	if err != nil {
		t.Fatal(err)
	}
	plain, err = next.Decrypt(ct)
	if err != nil {
		t.Fatalf("密钥变化后仍能解密: %v", err)
	}
	if string(plain) != "private-key" {
		t.Fatalf("解密结果不正确: %q", plain)
	}
}

func TestAESCipherRecoversWithHistoricalSecret(t *testing.T) {
	dir := t.TempDir()
	old, err := newAESCipher(dir, []string{"old-secret"})
	if err != nil {
		t.Fatal(err)
	}
	ct, err := old.Encrypt([]byte("pk"))
	if err != nil {
		t.Fatal(err)
	}
	// 模拟旧版本：删掉新版首次写入时自动生成的密钥环文件。
	if err := os.Remove(filepath.Join(dir, keyFileName)); err != nil {
		t.Fatal(err)
	}

	// 旧版本凭证库：有密文、有盐值、没有 credential.key。
	// cipher 字段用历史别名，验证兼容读取。
	f := fileFormat{
		Version: 1,
		Cipher:  "aes-256-gcm",
		Items:   map[string]string{KeyPrivateKey("key_1"): base64.StdEncoding.EncodeToString(ct)},
	}
	b, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, SecretsFile)
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}

	current, err := newAESCipher(dir, []string{"new-secret", "old-secret"})
	if err != nil {
		t.Fatal(err)
	}
	store := &FileStore{path: path, cipher: current}
	got, err := store.Get(KeyPrivateKey("key_1"))
	if err != nil {
		t.Fatalf("历史密钥候选应能解出旧密文: %v", err)
	}
	if got != "pk" {
		t.Fatalf("解密结果不正确: %q", got)
	}
	if _, err := os.Stat(filepath.Join(dir, keyFileName)); err != nil {
		t.Fatalf("恢复后应持久化生效密钥: %v", err)
	}

	// 提升后的密钥写入新条目，重启后只读 credential.key 也能解出。
	if err := store.Put("key/key_2/private", "pk2"); err != nil {
		t.Fatal(err)
	}
	reopened, err := newAESCipher(dir, []string{"new-secret"})
	if err != nil {
		t.Fatal(err)
	}
	store2 := &FileStore{path: path, cipher: reopened}
	got, err = store2.Get("key/key_2/private")
	if err != nil || got != "pk2" {
		t.Fatalf("迁移后新条目应可读: got=%q err=%v", got, err)
	}
}

func TestAESCipherRefusesToRegenerateSaltWithSecrets(t *testing.T) {
	dir := t.TempDir()
	c, err := newAESCipher(dir, []string{"secret"})
	if err != nil {
		t.Fatal(err)
	}
	ct, err := c.Encrypt([]byte("pk"))
	if err != nil {
		t.Fatal(err)
	}
	// 模拟旧版本：只有盐值，没有密钥环。
	if err := os.Remove(filepath.Join(dir, keyFileName)); err != nil {
		t.Fatal(err)
	}
	f := fileFormat{
		Version: 1,
		Cipher:  "aes-gcm",
		Items:   map[string]string{KeyPrivateKey("key_1"): base64.StdEncoding.EncodeToString(ct)},
	}
	b, _ := json.Marshal(f)
	if err := os.WriteFile(filepath.Join(dir, SecretsFile), b, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, saltFileName)); err != nil {
		t.Fatal(err)
	}

	_, err = newAESCipher(dir, []string{"secret"})
	if err == nil || !strings.Contains(err.Error(), "credential.salt") {
		t.Fatalf("缺少盐值时应明确报错，而不是静默换盐: %v", err)
	}
}

func TestAESCipherFreshInstallCreatesSalt(t *testing.T) {
	dir := t.TempDir()
	c, err := newAESCipher(dir, []string{"secret"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, saltFileName)); err != nil {
		t.Fatalf("空凭证库应生成盐值: %v", err)
	}
	store := &FileStore{path: filepath.Join(dir, SecretsFile), cipher: c}
	if err := store.Put("host/h_1/password", "p@ss"); err != nil {
		t.Fatal(err)
	}
	got, err := store.Get("host/h_1/password")
	if err != nil || got != "p@ss" {
		t.Fatalf("写入后立即读取失败: got=%q err=%v", got, err)
	}
}

func TestSameCipherName(t *testing.T) {
	for _, name := range []string{"aes-gcm", "AES-GCM", "aes-256-gcm", "gcm"} {
		if !sameCipherName(name, "aes-gcm") {
			t.Errorf("%s 应视为 AES-GCM 别名", name)
		}
	}
	if sameCipherName("dpapi", "aes-gcm") {
		t.Error("dpapi 不能被当作 AES-GCM")
	}
}

func TestKeyRingKeepsMixedEntriesReadable(t *testing.T) {
	dir := t.TempDir()
	if _, err := newAESCipher(dir, []string{"ignored"}); err != nil {
		t.Fatal(err) // 生成盐值
	}
	salt, err := os.ReadFile(filepath.Join(dir, saltFileName))
	if err != nil {
		t.Fatal(err)
	}
	// 同一份凭证库里混有两种密钥加密的条目：系统更新后先存了新密码，
	// 老私钥仍是旧密钥加密的。
	oldCipher := &aesCipher{key: deriveKey("old", salt)}
	newCipher := &aesCipher{key: deriveKey("new", salt)}
	oldCT, err := oldCipher.Encrypt([]byte("old-private-key"))
	if err != nil {
		t.Fatal(err)
	}
	newCT, err := newCipher.Encrypt([]byte("new-password"))
	if err != nil {
		t.Fatal(err)
	}
	f := fileFormat{
		Version: 1,
		Cipher:  "aes-gcm",
		Items: map[string]string{
			KeyPrivateKey("key_1"):    base64.StdEncoding.EncodeToString(oldCT),
			HostPasswordKey("host_1"): base64.StdEncoding.EncodeToString(newCT),
		},
	}
	b, _ := json.Marshal(f)
	path := filepath.Join(dir, SecretsFile)
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}

	open, err := newAESCipher(dir, []string{"new", "old"})
	if err != nil {
		t.Fatal(err)
	}
	store := &FileStore{path: path, cipher: open}
	for key, want := range map[string]string{
		KeyPrivateKey("key_1"):    "old-private-key",
		HostPasswordKey("host_1"): "new-password",
	} {
		got, err := store.Get(key)
		if err != nil || got != want {
			t.Fatalf("读取 %s 失败: got=%q err=%v", key, got, err)
		}
	}

	// 重启后不能再依赖派生顺序：持久化的密钥环必须同时保留两个密钥。
	reopened, err := newAESCipher(dir, []string{"new"})
	if err != nil {
		t.Fatal(err)
	}
	store2 := &FileStore{path: path, cipher: reopened}
	for key, want := range map[string]string{
		KeyPrivateKey("key_1"):    "old-private-key",
		HostPasswordKey("host_1"): "new-password",
	} {
		got, err := store2.Get(key)
		if err != nil || got != want {
			t.Fatalf("重启后读取 %s 失败: got=%q err=%v", key, got, err)
		}
	}
}
