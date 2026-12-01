package store

import (
	"sync"

	"github.com/xywendz/terminal-fly/internal/domain"
	"github.com/xywendz/terminal-fly/internal/platform/jsonfile"
)

// HostStore 持久化主机配置。
type HostStore struct {
	path string
	mu   sync.Mutex
}

// NewHostStore 创建主机存储。
func NewHostStore(path string) *HostStore { return &HostStore{path: path} }

// Load 读取全部主机；文件缺失时返回空切片（而非 nil），便于前端直接遍历。
func (s *HostStore) Load() ([]domain.Host, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	hosts := []domain.Host{}
	if _, err := jsonfile.Read(s.path, &hosts); err != nil {
		return nil, err
	}
	if hosts == nil {
		hosts = []domain.Host{}
	}
	return hosts, nil
}

// Save 覆盖写入全部主机。
func (s *HostStore) Save(hosts []domain.Host) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if hosts == nil {
		hosts = []domain.Host{}
	}
	return jsonfile.Write(s.path, hosts)
}

// KeyStore 持久化密钥元数据（私钥本体在凭证库）。
type KeyStore struct {
	path string
	mu   sync.Mutex
}

// NewKeyStore 创建密钥存储。
func NewKeyStore(path string) *KeyStore { return &KeyStore{path: path} }

// Load 读取全部密钥元数据。
func (s *KeyStore) Load() ([]domain.KeyMeta, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	keys := []domain.KeyMeta{}
	if _, err := jsonfile.Read(s.path, &keys); err != nil {
		return nil, err
	}
	if keys == nil {
		keys = []domain.KeyMeta{}
	}
	return keys, nil
}

// Save 覆盖写入全部密钥元数据。
func (s *KeyStore) Save(keys []domain.KeyMeta) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if keys == nil {
		keys = []domain.KeyMeta{}
	}
	return jsonfile.Write(s.path, keys)
}
