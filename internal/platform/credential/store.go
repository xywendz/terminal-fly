// Package credential 负责密码、私钥、passphrase 等敏感数据的加密存储。
//
// 设计要点：敏感数据与业务配置彻底分离。hosts.json / keys.json 只保存
// "是否已保存密码"这类布尔标记与凭证键名，真正的密文只存在于 secrets.json。
// Windows 用 DPAPI（绑定当前用户），其他平台用 AES-256-GCM。
package credential

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// ErrNotFound 表示指定键没有对应凭证。
var ErrNotFound = errors.New("未找到凭证")

// SecretsFile 是密文库文件名。新格式把 AES 密钥写在同目录的 credential.key，
// 盐值与密钥文件必须和它一起备份。
const SecretsFile = "secrets.json"

// Cipher 是平台相关的加解密实现端口。
type Cipher interface {
	Name() string
	Encrypt(plain []byte) ([]byte, error)
	Decrypt(data []byte) ([]byte, error)
}

// Store 是凭证存储端口。
type Store interface {
	Get(key string) (string, error)
	Put(key, value string) error
	Delete(key string) error
	DeletePrefix(prefix string) error
	Keys() ([]string, error)
	Name() string
}

// 凭证键名约定，集中在此避免各处硬编码字符串。
const (
	HostPasswordPrefix = "host/" // host/<id>/password
	HostPassphrasePart = "passphrase"
	KeyPrivatePrefix   = "key/" // key/<id>/private
	KeyPassphrasePart  = "passphrase"
)

// HostPasswordKey 返回主机密码的凭证键。
func HostPasswordKey(hostID string) string { return HostPasswordPrefix + hostID + "/password" }

// HostPassphraseKey 返回主机密钥 passphrase 的凭证键。
func HostPassphraseKey(hostID string) string {
	return HostPasswordPrefix + hostID + "/" + HostPassphrasePart
}

// KeyPrivateKey 返回私钥本体的凭证键。
func KeyPrivateKey(keyID string) string { return KeyPrivatePrefix + keyID + "/private" }

// KeyPassphraseKey 返回私钥 passphrase 的凭证键。
func KeyPassphraseKey(keyID string) string {
	return KeyPrivatePrefix + keyID + "/" + KeyPassphrasePart
}

type fileFormat struct {
	Version int               `json:"version"`
	Cipher  string            `json:"cipher"`
	Items   map[string]string `json:"items"`
}

// sameCipherName 容忍历史版本写过的 AES 别名，避免因为名字不同而拒绝解密。
func sameCipherName(saved, current string) bool {
	if strings.EqualFold(saved, current) {
		return true
	}
	return strings.EqualFold(current, "aes-gcm") &&
		(strings.EqualFold(saved, "aes-256-gcm") || strings.EqualFold(saved, "gcm"))
}

// FileStore 把加密后的凭证以 JSON 文件保存。
type FileStore struct {
	path   string
	cipher Cipher
	mu     sync.Mutex
}

// New 创建凭证存储，dir 为数据目录。
func New(dir string) (*FileStore, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("创建凭证目录失败: %w", err)
	}
	c, err := platformCipher(dir)
	if err != nil {
		return nil, err
	}
	return &FileStore{path: filepath.Join(dir, SecretsFile), cipher: c}, nil
}

func (s *FileStore) Name() string { return s.cipher.Name() }

func (s *FileStore) read() (fileFormat, error) {
	f := fileFormat{Version: 1, Cipher: s.cipher.Name(), Items: make(map[string]string)}
	b, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		return f, fmt.Errorf("读取凭证库失败: %w", err)
	}
	if err := json.Unmarshal(b, &f); err != nil {
		return f, fmt.Errorf("凭证库格式错误: %w", err)
	}
	if f.Items == nil {
		f.Items = make(map[string]string)
	}
	if f.Cipher != "" && !sameCipherName(f.Cipher, s.cipher.Name()) {
		return f, fmt.Errorf("凭证库由 %s 加密，当前实现为 %s，无法读取", f.Cipher, s.cipher.Name())
	}
	return f, nil
}

func (s *FileStore) write(f fileFormat) error {
	f.Version = 1
	f.Cipher = s.cipher.Name()
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')

	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func (s *FileStore) Get(key string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	f, err := s.read()
	if err != nil {
		return "", err
	}
	encoded, ok := f.Items[key]
	if !ok {
		return "", ErrNotFound
	}
	// 空值不经过加密（DPAPI 拒绝空输入），以空串标记。
	if encoded == "" {
		return "", nil
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", fmt.Errorf("凭证编码错误: %w", err)
	}
	plain, err := s.cipher.Decrypt(raw)
	if err != nil {
		return "", fmt.Errorf("解密凭证失败：请确认 credential.key / credential.salt 与 secrets.json 属于同一次安装，"+
			"或设置 %s 为原来的值: %w", masterKeyEnv, err)
	}
	return string(plain), nil
}

func (s *FileStore) Put(key, value string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	encoded := ""
	if value != "" {
		encrypted, err := s.cipher.Encrypt([]byte(value))
		if err != nil {
			return err
		}
		encoded = base64.StdEncoding.EncodeToString(encrypted)
	}
	f, err := s.read()
	if err != nil {
		return err
	}
	f.Items[key] = encoded
	return s.write(f)
}

func (s *FileStore) Delete(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	f, err := s.read()
	if err != nil {
		return err
	}
	if _, ok := f.Items[key]; !ok {
		return nil
	}
	delete(f.Items, key)
	return s.write(f)
}

// DeletePrefix 删除某个前缀下的全部凭证（删除主机/密钥时清理关联密文）。
func (s *FileStore) DeletePrefix(prefix string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	f, err := s.read()
	if err != nil {
		return err
	}
	changed := false
	for k := range f.Items {
		if strings.HasPrefix(k, prefix) {
			delete(f.Items, k)
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return s.write(f)
}

func (s *FileStore) Keys() ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	f, err := s.read()
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(f.Items))
	for k := range f.Items {
		out = append(out, k)
	}
	sort.Strings(out)
	return out, nil
}
