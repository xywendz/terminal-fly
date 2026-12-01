package store

import (
	"sync"

	"github.com/xywendz/terminal-fly/internal/domain"
	"github.com/xywendz/terminal-fly/internal/platform/jsonfile"
)

// HistoryStore 持久化命令历史。
//
// 历史是最高频的写入源，因此单独成文件：任何一次命令执行都不会重写
// 主机、密钥、收藏所在的其它文件。
type HistoryStore struct {
	path string
	mu   sync.Mutex
}

// NewHistoryStore 创建历史存储。
func NewHistoryStore(path string) *HistoryStore {
	return &HistoryStore{path: path}
}

// Load 读取历史（最新在前）。
func (s *HistoryStore) Load() ([]domain.HistoryEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	items := []domain.HistoryEntry{}
	if _, err := jsonfile.Read(s.path, &items); err != nil {
		return nil, err
	}
	if items == nil {
		items = []domain.HistoryEntry{}
	}
	return items, nil
}

// Save 写入历史。
func (s *HistoryStore) Save(items []domain.HistoryEntry) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if items == nil {
		items = []domain.HistoryEntry{}
	}
	return jsonfile.Write(s.path, items)
}

// KnownHostsStore 持久化服务端主机指纹（TOFU 信任库）。
type KnownHostsStore struct {
	path string
	mu   sync.Mutex
}

// NewKnownHostsStore 创建指纹存储。
func NewKnownHostsStore(path string) *KnownHostsStore {
	return &KnownHostsStore{path: path}
}

// Load 读取指纹表：key 为 "host:port"，value 为 "算法 base64"。
func (s *KnownHostsStore) Load() (map[string]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	m := map[string]string{}
	if _, err := jsonfile.Read(s.path, &m); err != nil {
		return nil, err
	}
	if m == nil {
		m = map[string]string{}
	}
	return m, nil
}

// Save 写入指纹表。
func (s *KnownHostsStore) Save(m map[string]string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if m == nil {
		m = map[string]string{}
	}
	return jsonfile.Write(s.path, m)
}
