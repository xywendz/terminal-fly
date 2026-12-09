// Package domain 中的同步载荷与合并规则。
//
// 这里只放纯函数：不依赖网络、文件系统或 Wails，方便用单元测试穷举
// 多设备并发修改（新增/删除/修改/冲突/ tombstone 过期）的组合。
package domain

import (
	"encoding/json"
	"sort"
	"time"
)

// SyncSchemaVersion 是同步载荷的版本号。结构不兼容时递增，旧版本数据会被忽略。
const SyncSchemaVersion = 1

// SyncTombstoneKind 标识删除记录对应的数据类型。
type SyncTombstoneKind string

const (
	SyncTombHost    SyncTombstoneKind = "host"
	SyncTombGroup   SyncTombstoneKind = "group"
	SyncTombFolder  SyncTombstoneKind = "folder"
	SyncTombCommand SyncTombstoneKind = "command"
	SyncTombKey     SyncTombstoneKind = "key"
)

// SyncTombstone 是一条删除标记。没有它，另一台设备无法区分
// "对端没有这条记录" 和 "对端删掉了这条记录"。
type SyncTombstone struct {
	Kind      SyncTombstoneKind `json:"kind"`
	ID        string            `json:"id"`
	DeletedAt time.Time         `json:"deleted_at"`
}

// SyncPayload 是 Gist 中保存的完整同步载荷。
//
// 元数据始终明文；只有当用户显式打开"同步密码 / 同步密钥"时，Secrets 才会带上
// 一段用同步口令加密的凭证密文（见 SyncSecrets / secretbox）。HasPassword /
// KeyHasPassphrase 仍会被脱敏清零，落地时由各设备按本机凭证库重新计算。
type SyncPayload struct {
	Schema     int             `json:"schema"`
	DeviceID   string          `json:"device_id"`
	UpdatedAt  time.Time       `json:"updated_at"`
	Hosts      []Host          `json:"hosts"`
	Groups     []string        `json:"groups"`
	Folders    []Folder        `json:"folders"`
	Commands   []Command       `json:"commands"`
	Keys       []KeyMeta       `json:"keys"`
	Tombstones []SyncTombstone `json:"tombstones"`
	// Secrets 是 secretbox.Seal 加密后的 JSON(SyncSecrets)；空串表示不同步凭证。
	Secrets string `json:"secrets,omitempty"`
}

// SyncSecretValue 是一条凭证及其最后变更时间。空 Value + 非零时间是"已清除"标记，
// 这样另一台设备才能把本机删除密码/私钥的动作同步过去。
type SyncSecretValue struct {
	Value     string    `json:"value,omitempty"`
	UpdatedAt time.Time `json:"updated_at,omitempty"`
}

// SyncSecretHost 是一台主机需要同步的凭证。
type SyncSecretHost struct {
	Password   SyncSecretValue `json:"password,omitempty"`
	Passphrase SyncSecretValue `json:"passphrase,omitempty"`
}

// SyncSecretKey 是一把密钥需要同步的凭证。
type SyncSecretKey struct {
	Private    SyncSecretValue `json:"private,omitempty"`
	Passphrase SyncSecretValue `json:"passphrase,omitempty"`
}

// SyncSecrets 是加密前的凭证明文集合，只在内存与加密后的 Gist 载荷里存在。
type SyncSecrets struct {
	Hosts map[string]SyncSecretHost `json:"hosts"`
	Keys  map[string]SyncSecretKey  `json:"keys"`
}

// EmptySyncSecrets 返回已初始化的空凭证集合。
func EmptySyncSecrets() SyncSecrets {
	return SyncSecrets{Hosts: map[string]SyncSecretHost{}, Keys: map[string]SyncSecretKey{}}
}

// MergeSecrets 合并两端凭证明文：每条凭证按 UpdatedAt 取新；时间相同时非空值
// 优先（避免误删）。过期的清除标记会被丢弃，避免载荷无限增长。
func MergeSecrets(local, remote SyncSecrets, now time.Time) SyncSecrets {
	out := EmptySyncSecrets()
	for id, h := range local.Hosts {
		out.Hosts[id] = validHostSecrets(h, now)
	}
	for id, h := range remote.Hosts {
		merged := out.Hosts[id]
		merged.Password = pickSecretValue(merged.Password, validSecret(h.Password, now))
		merged.Passphrase = pickSecretValue(merged.Passphrase, validSecret(h.Passphrase, now))
		if merged == (SyncSecretHost{}) {
			delete(out.Hosts, id)
		} else {
			out.Hosts[id] = merged
		}
	}
	for id, k := range local.Keys {
		out.Keys[id] = validKeySecrets(k, now)
	}
	for id, k := range remote.Keys {
		merged := out.Keys[id]
		merged.Private = pickSecretValue(merged.Private, validSecret(k.Private, now))
		merged.Passphrase = pickSecretValue(merged.Passphrase, validSecret(k.Passphrase, now))
		if merged == (SyncSecretKey{}) {
			delete(out.Keys, id)
		} else {
			out.Keys[id] = merged
		}
	}
	return out
}

func validHostSecrets(h SyncSecretHost, now time.Time) SyncSecretHost {
	h.Password = validSecret(h.Password, now)
	h.Passphrase = validSecret(h.Passphrase, now)
	return h
}

func validKeySecrets(k SyncSecretKey, now time.Time) SyncSecretKey {
	k.Private = validSecret(k.Private, now)
	k.Passphrase = validSecret(k.Passphrase, now)
	return k
}

func validSecret(v SyncSecretValue, now time.Time) SyncSecretValue {
	if v.Value == "" && !v.UpdatedAt.IsZero() && now.Sub(v.UpdatedAt) > tombstoneTTL {
		return SyncSecretValue{}
	}
	return v
}

func pickSecretValue(a, b SyncSecretValue) SyncSecretValue {
	if a.Value == "" && a.UpdatedAt.IsZero() {
		return b
	}
	if b.Value == "" && b.UpdatedAt.IsZero() {
		return a
	}
	if a.UpdatedAt.After(b.UpdatedAt) {
		return a
	}
	if b.UpdatedAt.After(a.UpdatedAt) {
		return b
	}
	if a.Value != "" && b.Value == "" {
		return a
	}
	if b.Value != "" && a.Value == "" {
		return b
	}
	return a
}

// EmptySyncPayload 返回切片均已初始化的空载荷，便于 JSON 直接遍历。
func EmptySyncPayload() SyncPayload {
	return SyncPayload{
		Schema:     SyncSchemaVersion,
		Hosts:      []Host{},
		Groups:     []string{},
		Folders:    []Folder{},
		Commands:   []Command{},
		Keys:       []KeyMeta{},
		Tombstones: []SyncTombstone{},
	}
}

// SanitizeForSync 去掉所有不应离开本机的字段，并归一化空切片。
func SanitizeForSync(p SyncPayload) SyncPayload {
	out := EmptySyncPayload()
	out.DeviceID = p.DeviceID
	out.UpdatedAt = p.UpdatedAt
	out.Hosts = make([]Host, 0, len(p.Hosts))
	for _, h := range p.Hosts {
		h.HasPassword = false
		h.KeyHasPassphrase = false
		out.Hosts = append(out.Hosts, h)
	}
	out.Groups = append([]string{}, p.Groups...)
	out.Folders = append([]Folder{}, p.Folders...)
	out.Commands = append([]Command{}, p.Commands...)
	out.Keys = append([]KeyMeta{}, p.Keys...)
	out.Secrets = p.Secrets
	for _, t := range p.Tombstones {
		if t.ID == "" || t.DeletedAt.IsZero() {
			continue
		}
		out.Tombstones = append(out.Tombstones, t)
	}
	return out
}

// tombstoneTTL 是删除标记的保留时长：超过后删除被视为永久生效。
const tombstoneTTL = 90 * 24 * time.Hour

// MergeSync 以 base 为共同祖先，把 local 与 remote 合并成新载荷。
//
// 规则：
//   - 双方一致 → 直接取；
//   - 只有一方相对 base 变化 → 取变化方；
//   - 双方都改 → 时间戳新者胜；时间相同用规范化 JSON 字典序裁决，保证收敛；
//   - 删除 vs 修改 → 修改优先（避免误删数据），修改时间早于删除时间除外；
//   - UsageCount / LastUsedAt 这类累加字段取两边最大值。
func MergeSync(base, local, remote SyncPayload, now time.Time) SyncPayload {
	out := EmptySyncPayload()
	out.DeviceID = local.DeviceID
	out.UpdatedAt = now
	// 凭证密文由 app 层在元数据合并后单独处理，这里先保留本机的版本。
	out.Secrets = local.Secrets

	bt := tombstonesByKind(base.Tombstones)
	lt := tombstonesByKind(local.Tombstones)
	rt := tombstonesByKind(remote.Tombstones)

	var tombs map[string]time.Time

	out.Hosts, tombs = mergeRecords(base.Hosts, local.Hosts, remote.Hosts,
		bt[SyncTombHost], lt[SyncTombHost], rt[SyncTombHost],
		func(h Host) string { return h.ID },
		func(h Host) time.Time { return h.UpdatedAt },
		func(a, b Host) bool { return canonicalJSON(a) == canonicalJSON(b) },
		func(a, b Host) Host {
			if b.LastUsedAt.After(a.LastUsedAt) {
				a.LastUsedAt = b.LastUsedAt
			}
			return a
		}, now)
	collectTombstones(&out, SyncTombHost, tombs)

	out.Groups, tombs = mergeRecords(base.Groups, local.Groups, remote.Groups,
		bt[SyncTombGroup], lt[SyncTombGroup], rt[SyncTombGroup],
		func(g string) string { return g },
		func(string) time.Time { return time.Time{} },
		func(a, b string) bool { return a == b },
		func(a, _ string) string { return a }, now)
	collectTombstones(&out, SyncTombGroup, tombs)

	out.Folders, tombs = mergeRecords(base.Folders, local.Folders, remote.Folders,
		bt[SyncTombFolder], lt[SyncTombFolder], rt[SyncTombFolder],
		func(f Folder) string { return f.ID },
		func(f Folder) time.Time { return f.CreatedAt },
		func(a, b Folder) bool { return canonicalJSON(a) == canonicalJSON(b) },
		func(a, _ Folder) Folder { return a }, now)
	collectTombstones(&out, SyncTombFolder, tombs)

	out.Commands, tombs = mergeRecords(base.Commands, local.Commands, remote.Commands,
		bt[SyncTombCommand], lt[SyncTombCommand], rt[SyncTombCommand],
		func(c Command) string { return c.ID },
		func(c Command) time.Time { return c.UpdatedAt },
		func(a, b Command) bool { return canonicalJSON(a) == canonicalJSON(b) },
		func(a, b Command) Command {
			if b.UsageCount > a.UsageCount {
				a.UsageCount = b.UsageCount
			}
			if b.LastUsedAt.After(a.LastUsedAt) {
				a.LastUsedAt = b.LastUsedAt
			}
			return a
		}, now)
	collectTombstones(&out, SyncTombCommand, tombs)

	out.Keys, tombs = mergeRecords(base.Keys, local.Keys, remote.Keys,
		bt[SyncTombKey], lt[SyncTombKey], rt[SyncTombKey],
		func(k KeyMeta) string { return k.ID },
		func(k KeyMeta) time.Time { return k.CreatedAt },
		func(a, b KeyMeta) bool { return canonicalJSON(a) == canonicalJSON(b) },
		func(a, _ KeyMeta) KeyMeta { return a }, now)
	collectTombstones(&out, SyncTombKey, tombs)

	sort.Slice(out.Tombstones, func(i, j int) bool {
		if out.Tombstones[i].Kind != out.Tombstones[j].Kind {
			return out.Tombstones[i].Kind < out.Tombstones[j].Kind
		}
		return out.Tombstones[i].ID < out.Tombstones[j].ID
	})
	return out
}

func collectTombstones(out *SyncPayload, kind SyncTombstoneKind, tombs map[string]time.Time) {
	for id, at := range tombs {
		out.Tombstones = append(out.Tombstones, SyncTombstone{Kind: kind, ID: id, DeletedAt: at})
	}
}

func canonicalJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(b)
}

func tombstonesByKind(list []SyncTombstone) map[SyncTombstoneKind]map[string]time.Time {
	out := map[SyncTombstoneKind]map[string]time.Time{}
	for _, t := range list {
		m := out[t.Kind]
		if m == nil {
			m = map[string]time.Time{}
			out[t.Kind] = m
		}
		if cur, ok := m[t.ID]; !ok || t.DeletedAt.After(cur) {
			m[t.ID] = t.DeletedAt
		}
	}
	return out
}

// syncState 描述某条记录在一台设备上的状态：存在、已删除、从未出现。
type syncState[T any] struct {
	present bool
	record  T
	at      time.Time
	deleted bool
}

func stateOf[T any](records []T, tombs map[string]time.Time, idOf func(T) string, timeOf func(T) time.Time) map[string]syncState[T] {
	out := map[string]syncState[T]{}
	for _, r := range records {
		id := idOf(r)
		out[id] = syncState[T]{present: true, record: r, at: timeOf(r)}
	}
	for id, at := range tombs {
		if _, ok := out[id]; ok {
			continue
		}
		out[id] = syncState[T]{deleted: true, at: at}
	}
	return out
}

func sameState[T any](a, b syncState[T], equal func(T, T) bool) bool {
	if a.present != b.present || a.deleted != b.deleted {
		return false
	}
	if a.present {
		return equal(a.record, b.record)
	}
	return true
}

// mergeRecords 是各类型集合共用的三方合并实现。
func mergeRecords[T any](
	base, local, remote []T,
	baseT, localT, remoteT map[string]time.Time,
	idOf func(T) string,
	timeOf func(T) time.Time,
	equal func(T, T) bool,
	mergeFields func(T, T) T,
	now time.Time,
) ([]T, map[string]time.Time) {
	bs := stateOf(base, baseT, idOf, timeOf)
	ls := stateOf(local, localT, idOf, timeOf)
	rs := stateOf(remote, remoteT, idOf, timeOf)

	ids := map[string]struct{}{}
	for id := range bs {
		ids[id] = struct{}{}
	}
	for id := range ls {
		ids[id] = struct{}{}
	}
	for id := range rs {
		ids[id] = struct{}{}
	}

	merged := make([]T, 0, len(ids))
	tombs := map[string]time.Time{}
	for id := range ids {
		b := bs[id]
		l := ls[id]
		r := rs[id]
		winner := resolveState(b, l, r, equal, mergeFields)
		switch {
		case winner.present:
			merged = append(merged, winner.record)
		case winner.deleted && !winner.at.IsZero() && now.Sub(winner.at) <= tombstoneTTL:
			tombs[id] = winner.at
		}
	}
	sort.Slice(merged, func(i, j int) bool { return idOf(merged[i]) < idOf(merged[j]) })
	return merged, tombs
}

func resolveState[T any](base, local, remote syncState[T], equal func(T, T) bool, mergeFields func(T, T) T) syncState[T] {
	if sameState(local, remote, equal) {
		return local
	}
	if sameState(base, local, equal) {
		return remote
	}
	if sameState(base, remote, equal) {
		return local
	}

	// 双方都变了。修改优先于删除；同为删除取较新的时间。
	if local.deleted && remote.present {
		if remote.at.Equal(local.at) || remote.at.After(local.at) {
			return remote
		}
		return local
	}
	if remote.deleted && local.present {
		if local.at.Equal(remote.at) || local.at.After(remote.at) {
			return local
		}
		return remote
	}
	if local.deleted && remote.deleted {
		if local.at.After(remote.at) {
			return local
		}
		return remote
	}

	if local.at.After(remote.at) {
		return local
	}
	if remote.at.After(local.at) {
		return remote
	}
	// 时间完全相同：用规范化 JSON 字典序做对称裁决，两端都会得到同一结果。
	if canonicalJSON(local.record) >= canonicalJSON(remote.record) {
		return syncState[T]{present: true, record: mergeFields(local.record, remote.record), at: local.at}
	}
	return syncState[T]{present: true, record: mergeFields(remote.record, local.record), at: remote.at}
}
