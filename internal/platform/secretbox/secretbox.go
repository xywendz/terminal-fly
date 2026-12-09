// Package secretbox 用用户口令加密同步载荷中的敏感凭证。
//
// 与 credential 包（绑定本机 DPAPI / credential.key）不同，这里的密文要跨设备
// 传输：只有口令正确的人才能解出密码与私钥。格式：
//
//	tfv1.<base64(salt || nonce || AES-GCM 密文)>
//
// 盐与 nonce 每次加密随机生成，因此同一份明文也会得到不同的密文；上层需要
// 缓存密文，避免每次同步都重新加密导致"本地一直在变"的空转。
package secretbox

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/pbkdf2"
)

const (
	prefix     = "tfv1."
	saltSize   = 16
	nonceSize  = 12 // AES-GCM 标准 nonce 长度
	keySize    = 32
	iterations = 210000
)

// ErrBadPassword 表示口令错误或密文被篡改。
var ErrBadPassword = errors.New("同步口令错误或凭证数据已损坏")

// Seal 用口令加密明文，返回可直接写进同步载荷的字符串。
func Seal(password string, plain []byte) (string, error) {
	if password == "" {
		return "", errors.New("同步口令不能为空")
	}
	aead, salt, err := newAEAD(password)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, nonceSize)
	if _, err := rand.Read(nonce); err != nil {
		return "", fmt.Errorf("生成随机数失败: %w", err)
	}
	blob := make([]byte, 0, saltSize+nonceSize+len(plain)+16)
	blob = append(blob, salt...)
	blob = append(blob, nonce...)
	blob = aead.Seal(blob, nonce, plain, []byte(prefix))
	return prefix + base64.RawStdEncoding.EncodeToString(blob), nil
}

// Open 用口令解密 Seal 生成的字符串。
func Open(password, sealed string) ([]byte, error) {
	if !strings.HasPrefix(sealed, prefix) {
		return nil, fmt.Errorf("不支持的凭证加密格式")
	}
	raw, err := base64.RawStdEncoding.DecodeString(strings.TrimPrefix(sealed, prefix))
	if err != nil || len(raw) < saltSize+nonceSize {
		return nil, ErrBadPassword
	}
	aead, err := newAEADFromSalt(password, raw[:saltSize])
	if err != nil {
		return nil, err
	}
	plain, err := aead.Open(nil, raw[saltSize:saltSize+nonceSize], raw[saltSize+nonceSize:], []byte(prefix))
	if err != nil {
		return nil, ErrBadPassword
	}
	return plain, nil
}

func newAEAD(password string) (cipher.AEAD, []byte, error) {
	salt := make([]byte, saltSize)
	if _, err := rand.Read(salt); err != nil {
		return nil, nil, fmt.Errorf("生成随机数失败: %w", err)
	}
	aead, err := newAEADFromSalt(password, salt)
	return aead, salt, err
}

func newAEADFromSalt(password string, salt []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(pbkdf2.Key([]byte(password), salt, iterations, keySize, sha256.New))
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}
