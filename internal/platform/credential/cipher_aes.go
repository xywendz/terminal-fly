package credential

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
)

// 非 Windows 平台的 AES-256-GCM 实现。
//
// 旧实现每次启动都由 TERMINAL_FLY_MASTER_KEY 或"主机名 + 用户目录 + USER"
// 现场派生密钥，且盐值文件丢失时会静默重建。macOS 系统更新改了主机名、
// 启动方式导致 USER 为空、或备份漏掉盐值，都会让私钥密文永久解不开。
// 现在把生效密钥及历史候选写进 credential.key（0600，每行一个 base64 密钥），
// 后续启动直接复用，不再依赖任何会变的机器/环境信息。保留历史候选是因为同
// 一份凭证库里可能混有新、旧两种密钥加密的条目（例如系统更新后先存了新密码）。
const (
	masterKeyEnv = "TERMINAL_FLY_MASTER_KEY"
	saltFileName = "credential.salt"
	keyFileName  = "credential.key"
	kdfRounds    = 10000
)

type aesCipher struct {
	key [32]byte
	dir string

	// pending 表示密钥环尚未落盘；candidates 是历史密钥，当前 key 解密
	// 失败时逐个尝试。它们与 key 一起持久化，避免混合密钥的库被锁死。
	pending    bool
	candidates [][32]byte
}

func (aesCipher) Name() string { return "aes-gcm" }

// newAESCipher 构造 AES 加密器。secrets[0] 是常规派生用的主密钥，其余为
// 历史候选值（按可能性排序），用于挽救密钥已经变过但盐值还在的安装。
func newAESCipher(dir string, secrets []string) (Cipher, error) {
	keyPath := filepath.Join(dir, keyFileName)
	if b, err := os.ReadFile(keyPath); err == nil {
		keys, err := decodeKeys(b)
		if err != nil {
			return nil, fmt.Errorf("凭证密钥文件 %s 损坏: %w（请从备份恢复，或删除该文件后重试）", keyPath, err)
		}
		return &aesCipher{key: keys[0], candidates: keys[1:], dir: dir}, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("读取凭证密钥文件失败: %w", err)
	}

	salt, err := loadOrCreateSalt(dir)
	if err != nil {
		return nil, err
	}
	if len(secrets) == 0 {
		return nil, errors.New("缺少凭证主密钥，无法派生加密密钥")
	}

	c := &aesCipher{dir: dir, pending: true, key: deriveKey(secrets[0], salt)}
	for _, secret := range secrets[1:] {
		k := deriveKey(secret, salt)
		if k != c.key {
			c.candidates = append(c.candidates, k)
		}
	}
	return c, nil
}

// loadOrCreateSalt 读取盐值。只有凭证库为空时才允许生成新盐：否则旧密文会
// 因为换盐而彻底无法解密，必须让用户看到明确错误而不是静默丢数据。
func loadOrCreateSalt(dir string) ([]byte, error) {
	path := filepath.Join(dir, saltFileName)
	salt, err := os.ReadFile(path)
	if err == nil {
		if len(salt) < 16 {
			return nil, fmt.Errorf("盐值文件 %s 损坏（长度 %d，至少 16 字节）", path, len(salt))
		}
		return salt, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("读取盐值文件失败: %w", err)
	}
	if hasSecrets(filepath.Join(dir, SecretsFile)) {
		return nil, fmt.Errorf("凭证库已有密文但缺少 %s，无法解密。"+
			"请恢复该文件（备份时需与 secrets.json 一起保存），或设置 %s 为原来的值", path, masterKeyEnv)
	}

	salt = make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, fmt.Errorf("生成盐值失败: %w", err)
	}
	if err := writePrivateFile(path, salt); err != nil {
		return nil, fmt.Errorf("写入盐值失败: %w", err)
	}
	return salt, nil
}

// hasSecrets 判断凭证库里是否已有条目（用于阻止换盐）。
func hasSecrets(path string) bool {
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var f struct {
		Items map[string]string `json:"items"`
	}
	if json.Unmarshal(b, &f) != nil {
		return false
	}
	return len(f.Items) > 0
}

func writePrivateFile(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// decodeKeys 读取密钥环。旧版本只写了一行，新版本每行一个密钥，两者兼容。
func decodeKeys(data []byte) ([][32]byte, error) {
	lines := strings.Fields(string(data))
	if len(lines) == 0 {
		return nil, errors.New("密钥文件为空")
	}
	keys := make([][32]byte, 0, len(lines))
	for i, line := range lines {
		raw, err := base64.StdEncoding.DecodeString(line)
		if err != nil {
			return nil, fmt.Errorf("第 %d 个密钥编码错误: %w", i+1, err)
		}
		if len(raw) != 32 {
			return nil, fmt.Errorf("第 %d 个密钥长度应为 32 字节，实际 %d 字节", i+1, len(raw))
		}
		var key [32]byte
		copy(key[:], raw)
		keys = append(keys, key)
	}
	return keys, nil
}

func encodeKeys(keys [][32]byte) []byte {
	lines := make([]string, 0, len(keys))
	for _, key := range keys {
		lines = append(lines, base64.StdEncoding.EncodeToString(key[:]))
	}
	return []byte(strings.Join(lines, "\n") + "\n")
}

func deriveKey(secret string, salt []byte) [32]byte {
	seed := make([]byte, 0, len(secret)+len(salt))
	seed = append(seed, secret...)
	seed = append(seed, salt...)
	key := sha256.Sum256(seed)
	for i := 0; i < kdfRounds; i++ {
		key = sha256.Sum256(key[:])
	}
	return key
}

// keyRing 返回当前密钥 + 全部历史密钥，当前密钥排在最前。
func (c *aesCipher) keyRing() [][32]byte {
	keys := make([][32]byte, 0, len(c.candidates)+1)
	keys = append(keys, c.key)
	for _, k := range c.candidates {
		if k != c.key {
			keys = append(keys, k)
		}
	}
	return keys
}

// commit 把整个密钥环落盘。写失败不阻断读取/写入：下次操作还会再试。
func (c *aesCipher) commit() {
	if !c.pending || c.dir == "" {
		return
	}
	if err := writePrivateFile(filepath.Join(c.dir, keyFileName), encodeKeys(c.keyRing())); err != nil {
		log.Printf("credential: 持久化凭证密钥失败: %v", err)
		return
	}
	c.pending = false
}

func (c *aesCipher) Encrypt(plain []byte) ([]byte, error) {
	block, err := aes.NewCipher(c.key[:])
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	sealed := gcm.Seal(nonce, nonce, plain, nil)
	// 新安装的第一次写入就把密钥环落盘，避免之后系统升级改了主机名
	// 而这些密文变成"无主"数据。
	c.commit()
	return sealed, nil
}

func (c *aesCipher) Decrypt(data []byte) ([]byte, error) {
	plain, err := decryptWith(c.key, data)
	if err == nil {
		c.commit()
		return plain, nil
	}
	primaryErr := err
	for _, k := range c.candidates {
		plain, err := decryptWith(k, data)
		if err != nil {
			continue
		}
		// 找到旧密钥：提升为当前密钥，但保留之前的密钥作为候选，
		// 因为同一份库里可能还有用它加密的条目。
		previous := c.key
		c.key = k
		rest := make([][32]byte, 0, len(c.candidates)+1)
		rest = append(rest, previous)
		for _, item := range c.candidates {
			if item != k && item != previous {
				rest = append(rest, item)
			}
		}
		c.candidates = rest
		c.pending = true
		c.commit()
		return plain, nil
	}
	return nil, primaryErr
}

func decryptWith(key [32]byte, data []byte) ([]byte, error) {
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(data) < gcm.NonceSize() {
		return nil, errors.New("密文过短")
	}
	nonce, body := data[:gcm.NonceSize()], data[gcm.NonceSize():]
	return gcm.Open(nil, nonce, body, nil)
}
