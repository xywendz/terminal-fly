package sshx

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"encoding/pem"
	"errors"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/xywendz/terminal-fly/internal/domain"
)

// ParsePrivateKey 解析私钥，passphrase 为空时按未加密处理。
func ParsePrivateKey(pemBytes []byte, passphrase string) (ssh.Signer, error) {
	if len(pemBytes) == 0 {
		return nil, domain.NewError(domain.CodeInvalid, "私钥内容为空", nil)
	}
	var (
		signer ssh.Signer
		err    error
	)
	if passphrase != "" {
		signer, err = ssh.ParsePrivateKeyWithPassphrase(pemBytes, []byte(passphrase))
	} else {
		signer, err = ssh.ParsePrivateKey(pemBytes)
	}
	if err == nil {
		return signer, nil
	}

	var missing *ssh.PassphraseMissingError
	if errors.As(err, &missing) {
		if passphrase == "" {
			return nil, domain.NewError(domain.CodeAuth, "私钥已加密，需要提供 passphrase", err)
		}
		return nil, domain.NewError(domain.CodeAuth, "私钥 passphrase 不正确", err)
	}
	if strings.Contains(err.Error(), "no key found") ||
		strings.Contains(err.Error(), "invalid private key") {
		return nil, domain.NewError(domain.CodeInvalid,
			"私钥格式无法识别，请确认是 OpenSSH 或 PEM 格式的私钥", err)
	}
	return nil, domain.NewError(domain.CodeInvalid, "解析私钥失败", err)
}

// PublicKeyOf 返回私钥对应的公钥。
func PublicKeyOf(pemBytes []byte, passphrase string) (ssh.PublicKey, error) {
	signer, err := ParsePrivateKey(pemBytes, passphrase)
	if err != nil {
		return nil, err
	}
	return signer.PublicKey(), nil
}

// IsEncrypted 判断私钥是否带 passphrase。
func IsEncrypted(pemBytes []byte) bool {
	_, err := ssh.ParsePrivateKey(pemBytes)
	var missing *ssh.PassphraseMissingError
	return errors.As(err, &missing)
}

// GenerateKeyPair 生成密钥对，返回 OpenSSH 格式私钥与公开元数据。
// passphrase 非空时私钥会被加密。
func GenerateKeyPair(kind domain.KeyType, comment, passphrase string) ([]byte, domain.KeyMeta, error) {
	var (
		priv any
		err  error
	)
	switch kind {
	case domain.KeyED25519, "":
		kind = domain.KeyED25519
		_, k, genErr := ed25519.GenerateKey(rand.Reader)
		priv, err = k, genErr
	case domain.KeyRSA2048:
		priv, err = rsa.GenerateKey(rand.Reader, 2048)
	case domain.KeyRSA4096:
		priv, err = rsa.GenerateKey(rand.Reader, 4096)
	case domain.KeyECDSA:
		priv, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	default:
		return nil, domain.KeyMeta{}, domain.Errorf(domain.CodeInvalid, "不支持的密钥类型: %s", kind)
	}
	if err != nil {
		return nil, domain.KeyMeta{}, domain.NewError(domain.CodeInternal, "生成密钥失败", err)
	}

	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		return nil, domain.KeyMeta{}, domain.NewError(domain.CodeInternal, "构造签名器失败", err)
	}

	var block *pem.Block
	if passphrase != "" {
		block, err = ssh.MarshalPrivateKeyWithPassphrase(priv, comment, []byte(passphrase))
	} else {
		block, err = ssh.MarshalPrivateKey(priv, comment)
	}
	if err != nil {
		return nil, domain.KeyMeta{}, domain.NewError(domain.CodeInternal, "序列化私钥失败", err)
	}
	pemBytes := pem.EncodeToMemory(block)

	pub := signer.PublicKey()
	meta := domain.KeyMeta{
		Name:          defaultKeyName(kind),
		Type:          kind,
		PublicKey:     mustAuthorizedKey(pub),
		Fingerprint:   fingerprintOf(pub),
		Comment:       comment,
		HasPassphrase: passphrase != "",
		Source:        "generated",
		CreatedAt:     time.Now(),
	}
	return pemBytes, meta, nil
}

func defaultKeyName(kind domain.KeyType) string {
	switch kind {
	case domain.KeyRSA2048:
		return "rsa-2048"
	case domain.KeyRSA4096:
		return "rsa-4096"
	case domain.KeyECDSA:
		return "ecdsa-p256"
	default:
		return "ed25519"
	}
}

// ImportKey 解析用户粘贴/选择的私钥，返回私钥原文与元数据。
func ImportKey(pemBytes []byte, passphrase, name string) ([]byte, domain.KeyMeta, error) {
	pub, err := PublicKeyOf(pemBytes, passphrase)
	if err != nil {
		return nil, domain.KeyMeta{}, err
	}
	kind := detectKeyType(pub.Type())
	meta := domain.KeyMeta{
		Name:          strings.TrimSpace(name),
		Type:          kind,
		PublicKey:     mustAuthorizedKey(pub),
		Fingerprint:   fingerprintOf(pub),
		Comment:       pub.Type(),
		HasPassphrase: IsEncrypted(pemBytes),
		Source:        "imported",
		CreatedAt:     time.Now(),
	}
	if meta.Name == "" {
		meta.Name = defaultKeyName(kind)
	}
	return pemBytes, meta, nil
}

func detectKeyType(sshType string) domain.KeyType {
	switch {
	case strings.Contains(sshType, "ed25519"):
		return domain.KeyED25519
	case strings.Contains(sshType, "rsa"):
		return domain.KeyRSA2048
	case strings.Contains(sshType, "ecdsa"):
		return domain.KeyECDSA
	default:
		return domain.KeyType(sshType)
	}
}

// AuthorizedKeyLine 把公钥整理成单行 authorized_keys 文本。
func AuthorizedKeyLine(pub ssh.PublicKey, comment string) string {
	line := mustAuthorizedKey(pub)
	if c := strings.TrimSpace(comment); c != "" {
		line += " " + c
	}
	return line
}
