package domain

import (
	"testing"
	"time"
)

var (
	syncT0 = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	syncT1 = syncT0.Add(time.Hour)
	syncT2 = syncT0.Add(2 * time.Hour)
	syncT3 = syncT0.Add(3 * time.Hour)
)

func syncHost(id, name string, at time.Time) Host {
	return Host{ID: id, Name: name, UpdatedAt: at}
}

func syncPayload(hosts []Host, tombs ...SyncTombstone) SyncPayload {
	p := EmptySyncPayload()
	p.Hosts = hosts
	p.Tombstones = tombs
	return p
}

func syncFindHost(list []Host, id string) (Host, bool) {
	for _, h := range list {
		if h.ID == id {
			return h, true
		}
	}
	return Host{}, false
}

func TestSanitizeForSync(t *testing.T) {
	p := EmptySyncPayload()
	p.Hosts = []Host{{ID: "h1", HasPassword: true, KeyHasPassphrase: true}}
	p.Keys = []KeyMeta{{ID: "k1", HasPassphrase: true}}
	p.Tombstones = []SyncTombstone{{Kind: SyncTombHost, ID: "gone", DeletedAt: syncT1}, {Kind: SyncTombHost, ID: "bad"}}

	got := SanitizeForSync(p)
	if got.Hosts[0].HasPassword || got.Hosts[0].KeyHasPassphrase {
		t.Fatalf("主机凭证标记未脱敏: %+v", got.Hosts[0])
	}
	if !got.Keys[0].HasPassphrase {
		t.Fatal("密钥 has_passphrase 是元数据，应保留")
	}
	if len(got.Tombstones) != 1 {
		t.Fatalf("无时间 tombstone 应丢弃，得到 %d 条", len(got.Tombstones))
	}
}

func TestMergeSyncOneSideChanges(t *testing.T) {
	base := syncPayload([]Host{syncHost("h1", "old", syncT0)})
	local := syncPayload([]Host{syncHost("h1", "local", syncT1)})
	remote := syncPayload([]Host{syncHost("h1", "old", syncT0)})

	got := MergeSync(base, local, remote, syncT2)
	h, ok := syncFindHost(got.Hosts, "h1")
	if !ok || h.Name != "local" {
		t.Fatalf("应取本地修改，得到 %+v", got.Hosts)
	}

	got = MergeSync(base, remote, local, syncT2)
	h, ok = syncFindHost(got.Hosts, "h1")
	if !ok || h.Name != "local" {
		t.Fatalf("对称场景应取远端修改，得到 %+v", got.Hosts)
	}
}

func TestMergeSyncBothChangedNewerWins(t *testing.T) {
	base := syncPayload([]Host{syncHost("h1", "old", syncT0)})
	local := syncPayload([]Host{syncHost("h1", "local", syncT1)})
	remote := syncPayload([]Host{syncHost("h1", "remote", syncT2)})

	got := MergeSync(base, local, remote, syncT3)
	h, _ := syncFindHost(got.Hosts, "h1")
	if h.Name != "remote" {
		t.Fatalf("较新的远端修改应胜出，得到 %q", h.Name)
	}
}

func TestMergeSyncTieIsDeterministic(t *testing.T) {
	base := syncPayload([]Host{syncHost("h1", "old", syncT0)})
	local := syncPayload([]Host{syncHost("h1", "local", syncT1)})
	remote := syncPayload([]Host{syncHost("h1", "remote", syncT1)})

	a := MergeSync(base, local, remote, syncT2)
	b := MergeSync(base, remote, local, syncT2)
	if canonicalJSON(a) != canonicalJSON(b) {
		t.Fatalf("时间相同时两端必须收敛:\nA=%s\nB=%s", canonicalJSON(a), canonicalJSON(b))
	}
}

func TestMergeSyncDeleteVersusEdit(t *testing.T) {
	base := syncPayload([]Host{syncHost("h1", "old", syncT0)})

	// 删除时间更早：修改胜出（复活）。
	local := syncPayload(nil, SyncTombstone{Kind: SyncTombHost, ID: "h1", DeletedAt: syncT1})
	remote := syncPayload([]Host{syncHost("h1", "edited", syncT2)})
	got := MergeSync(base, local, remote, syncT3)
	if h, ok := syncFindHost(got.Hosts, "h1"); !ok || h.Name != "edited" {
		t.Fatalf("修改应优先于更早的删除，得到 %+v", got.Hosts)
	}
	if len(got.Tombstones) != 0 {
		t.Fatalf("复活后不应残留 tombstone: %+v", got.Tombstones)
	}

	// 删除时间更晚：删除胜出。
	local = syncPayload(nil, SyncTombstone{Kind: SyncTombHost, ID: "h1", DeletedAt: syncT3})
	remote = syncPayload([]Host{syncHost("h1", "edited", syncT2)})
	got = MergeSync(base, local, remote, syncT3.Add(time.Hour))
	if _, ok := syncFindHost(got.Hosts, "h1"); ok {
		t.Fatalf("较新的删除应胜出，得到 %+v", got.Hosts)
	}
	if len(got.Tombstones) != 1 {
		t.Fatalf("应保留一条 tombstone: %+v", got.Tombstones)
	}
}

func TestMergeSyncCommandCountersMax(t *testing.T) {
	base := EmptySyncPayload()
	base.Commands = []Command{{ID: "c1", Name: "cmd", UpdatedAt: syncT0}}
	local := EmptySyncPayload()
	local.Commands = []Command{{ID: "c1", Name: "cmd", UsageCount: 5, LastUsedAt: syncT2, UpdatedAt: syncT2}}
	remote := EmptySyncPayload()
	remote.Commands = []Command{{ID: "c1", Name: "cmd", UsageCount: 3, LastUsedAt: syncT1, UpdatedAt: syncT1}}

	got := MergeSync(base, local, remote, syncT3)
	if len(got.Commands) != 1 || got.Commands[0].UsageCount != 5 || !got.Commands[0].LastUsedAt.Equal(syncT2) {
		t.Fatalf("计数与最近使用时间应取最大值: %+v", got.Commands)
	}
}

func TestMergeSyncGroupsUnion(t *testing.T) {
	base := EmptySyncPayload()
	base.Groups = []string{"g1"}
	local := EmptySyncPayload()
	local.Groups = []string{"g1", "g2"}
	remote := EmptySyncPayload()
	remote.Groups = []string{"g1", "g3"}

	got := MergeSync(base, local, remote, syncT3)
	if len(got.Groups) != 3 {
		t.Fatalf("分组应取并集，得到 %+v", got.Groups)
	}
	for _, want := range []string{"g1", "g2", "g3"} {
		found := false
		for _, g := range got.Groups {
			if g == want {
				found = true
			}
		}
		if !found {
			t.Fatalf("缺少分组 %q: %+v", want, got.Groups)
		}
	}
}

func TestMergeSyncPrunesOldTombstones(t *testing.T) {
	base := EmptySyncPayload()
	local := EmptySyncPayload()
	remote := EmptySyncPayload()
	old := syncT0.Add(-100 * 24 * time.Hour)
	remote.Tombstones = []SyncTombstone{{Kind: SyncTombHost, ID: "old", DeletedAt: old}}

	got := MergeSync(base, local, remote, syncT0)
	if len(got.Tombstones) != 0 {
		t.Fatalf("超过 90 天的 tombstone 应清除: %+v", got.Tombstones)
	}
}

func TestMergeSecretsPrefersNewerAndKeepsDeletions(t *testing.T) {
	local := EmptySyncSecrets()
	local.Hosts["h1"] = SyncSecretHost{Password: SyncSecretValue{Value: "old", UpdatedAt: syncT1}}
	local.Hosts["h2"] = SyncSecretHost{Password: SyncSecretValue{Value: "", UpdatedAt: syncT2}}
	remote := EmptySyncSecrets()
	remote.Hosts["h1"] = SyncSecretHost{Password: SyncSecretValue{Value: "new", UpdatedAt: syncT2}}
	remote.Hosts["h2"] = SyncSecretHost{Password: SyncSecretValue{Value: "revived", UpdatedAt: syncT1}}

	got := MergeSecrets(local, remote, syncT3)
	if got.Hosts["h1"].Password.Value != "new" {
		t.Fatalf("较新的凭证应胜出: %+v", got.Hosts["h1"])
	}
	if got.Hosts["h2"].Password.Value != "" {
		t.Fatalf("较新的清除标记应胜出: %+v", got.Hosts["h2"])
	}

	// 时间相同时非空值优先，避免误删。
	local.Hosts["h3"] = SyncSecretHost{Password: SyncSecretValue{Value: "keep", UpdatedAt: syncT1}}
	remote.Hosts["h3"] = SyncSecretHost{Password: SyncSecretValue{UpdatedAt: syncT1}}
	if got = MergeSecrets(local, remote, syncT3); got.Hosts["h3"].Password.Value != "keep" {
		t.Fatalf("同时间的清除标记不应覆盖已有凭证: %+v", got.Hosts["h3"])
	}
}
