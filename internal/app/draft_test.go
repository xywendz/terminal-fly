package app

import (
	"reflect"
	"testing"
	"time"
)

// 前端提交的结构体由 Wails 的 JSON 解码器构造，time.Time 字段遇到空字符串会直接
// 报 `parsing time "" as "2006-01-02T15:04:05Z07:00"`（新建记录时必然发生）。
// 时间戳只允许存在于服务端维护的 domain 实体里，Draft/Input 一律不带时间字段。
func TestInputsCarryNoTimestamps(t *testing.T) {
	timeType := reflect.TypeOf(time.Time{})
	inputs := []reflect.Type{
		reflect.TypeOf(HostDraft{}),
		reflect.TypeOf(CommandInput{}),
		reflect.TypeOf(KeyInput{}),
	}

	for _, typ := range inputs {
		for i := 0; i < typ.NumField(); i++ {
			field := typ.Field(i)
			if field.Type == timeType || field.Type == reflect.PointerTo(timeType) {
				t.Errorf("%s.%s 是 time.Time：前端提交空字符串会导致解码失败", typ.Name(), field.Name)
			}
		}
	}
}

// HostDraft.ToHost 需要把每个可编辑字段搬到实体上，漏字段会让编辑静默丢数据。
func TestHostDraftToHostCopiesEditableFields(t *testing.T) {
	draft := HostDraft{
		ID:           "h1",
		Name:         "prod",
		Group:        "线上",
		Address:      "10.0.0.1",
		Port:         2222,
		Username:     "root",
		AuthMethod:   "key",
		KeyID:        "k1",
		TerminalType: "xterm-256color",
		Charset:      "UTF-8",
		ProxyCommand: "nc %h %p",
		JumpHostID:   "h0",
		Tags:         []string{"db"},
		Color:        "#22d3ee",
		Notes:        "只读",
	}

	host := draft.ToHost()
	if host.ID != draft.ID || host.Name != draft.Name || host.Group != draft.Group {
		t.Fatalf("基础字段未搬运: %+v", host)
	}
	if host.Address != draft.Address || host.Port != draft.Port || host.Username != draft.Username {
		t.Fatalf("连接字段未搬运: %+v", host)
	}
	if host.AuthMethod != draft.AuthMethod || host.KeyID != draft.KeyID {
		t.Fatalf("认证字段未搬运: %+v", host)
	}
	if host.TerminalType != draft.TerminalType || host.Charset != draft.Charset {
		t.Fatalf("终端字段未搬运: %+v", host)
	}
	if host.ProxyCommand != draft.ProxyCommand || host.Notes != draft.Notes || host.Color != draft.Color {
		t.Fatalf("附加字段未搬运: %+v", host)
	}
	if host.JumpHostID != draft.JumpHostID {
		t.Fatalf("跳板机字段未搬运: %+v", host)
	}
	if len(host.Tags) != 1 || host.Tags[0] != "db" {
		t.Fatalf("标签未搬运: %+v", host.Tags)
	}
}
