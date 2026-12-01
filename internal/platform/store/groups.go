package store

import (
	"sort"
	"strings"
	"sync"

	"github.com/xywendz/terminal-fly/internal/platform/jsonfile"
)

// GroupStore 持久化分组名。
//
// 主机的 group 字段只是字符串，但"新建了一个还没放主机的空分组"这件事
// 无法从 hosts.json 推导出来，所以需要单独存一份分组名清单。
type GroupStore struct {
	path string
	mu   sync.Mutex
}

// NewGroupStore 创建分组存储。
func NewGroupStore(path string) *GroupStore { return &GroupStore{path: path} }

// Load 读取分组名；文件缺失时返回空切片。
func (s *GroupStore) Load() ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	groups := []string{}
	if _, err := jsonfile.Read(s.path, &groups); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(groups))
	seen := map[string]struct{}{}
	for _, g := range groups {
		g = strings.TrimSpace(g)
		if g == "" {
			continue
		}
		if _, ok := seen[g]; ok {
			continue
		}
		seen[g] = struct{}{}
		out = append(out, g)
	}
	sort.Strings(out)
	return out, nil
}

// Save 覆盖写入分组名。
func (s *GroupStore) Save(groups []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if groups == nil {
		groups = []string{}
	}
	return jsonfile.Write(s.path, groups)
}
