package store

import (
	"path/filepath"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/xywendz/terminal-fly/internal/domain"
	"github.com/xywendz/terminal-fly/internal/platform/jsonfile"
)

// 同步状态文件名。与业务数据分离，避免同步过程反复重写 hosts/favorites。
const (
	FileSyncState = "sync_state.json"
	FileSyncBase  = "sync_base.json"
)

// SyncState 是本机的同步元数据。token 本身不在这里，而在加密凭证库。
type SyncState struct {
	DeviceID      string    `json:"device_id"`
	GistID        string    `json:"gist_id,omitempty"`
	Login         string    `json:"login,omitempty"`
	LastSuccessAt time.Time `json:"last_success_at,omitzero"`
	LastETag      string    `json:"last_etag,omitempty"`
	// BaseHash 是上次成功同步时本地数据的哈希，用来判断"本地是否变了"。
	BaseHash    string `json:"base_hash,omitempty"`
	FailedCount int    `json:"failed_count,omitempty"`
	LastError   string `json:"last_error,omitempty"`
	// RateLimitedUntil 是 GitHub API 限流的恢复时间；在此之前不再发起任何同步请求。
	RateLimitedUntil time.Time `json:"rate_limited_until,omitzero"`
	// Tombstones 记录本机已知的删除，保证删除动作能传播到其他设备。
	Tombstones []domain.SyncTombstone `json:"tombstones,omitempty"`

	// SyncPasswords / SyncKeys 是本设备是否把密码、私钥纳入同步的开关。
	SyncPasswords bool `json:"sync_passwords,omitempty"`
	SyncKeys      bool `json:"sync_keys,omitempty"`
	// SecretsLocked 表示远端载荷含加密凭证但本机口令缺失或不正确。
	SecretsLocked bool `json:"secrets_locked,omitempty"`
}

// Paths 中追加同步状态路径。
func (p Paths) SyncStatePath() string { return filepath.Join(p.Dir, FileSyncState) }
func (p Paths) SyncBasePath() string  { return filepath.Join(p.Dir, FileSyncBase) }

// SyncStateStore 持久化同步状态与三方合并的基准快照。
type SyncStateStore struct {
	statePath string
	basePath  string
	mu        sync.Mutex
}

func NewSyncStateStore(statePath, basePath string) *SyncStateStore {
	return &SyncStateStore{statePath: statePath, basePath: basePath}
}

// Load 读取状态；文件不存在时分配一个新的 device ID 并返回零值状态。
func (s *SyncStateStore) Load() (SyncState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	state := SyncState{}
	found, err := jsonfile.Read(s.statePath, &state)
	if err != nil {
		return state, err
	}
	if !found || state.DeviceID == "" {
		state.DeviceID = "dev_" + uuid.NewString()[:12]
	}
	return state, nil
}

// Save 原子写入状态。
func (s *SyncStateStore) Save(state SyncState) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if state.DeviceID == "" {
		state.DeviceID = "dev_" + uuid.NewString()[:12]
	}
	return jsonfile.Write(s.statePath, state)
}

// LoadBase 读取上次成功同步的基准快照。
func (s *SyncStateStore) LoadBase() (domain.SyncPayload, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	base := domain.EmptySyncPayload()
	if _, err := jsonfile.Read(s.basePath, &base); err != nil {
		return base, err
	}
	return base, nil
}

// SaveBase 原子写入基准快照。
func (s *SyncStateStore) SaveBase(payload domain.SyncPayload) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return jsonfile.Write(s.basePath, payload)
}
