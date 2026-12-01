package app

import (
	"strings"
	"time"

	"github.com/xywendz/terminal-fly/internal/domain"
)

// RecordInput 是记录一条命令历史的入参。
type RecordInput struct {
	SessionID string `json:"session_id"`
	Command   string `json:"command"`
	Source    string `json:"source"`
}

// ListHistory 返回命令历史（最新在前），keyword 为空时不过滤。
func (a *App) ListHistory(keyword string, limit int) ([]domain.HistoryEntry, error) {
	items, err := a.hist.Load()
	if err != nil {
		return nil, err
	}
	kw := strings.ToLower(strings.TrimSpace(keyword))
	out := make([]domain.HistoryEntry, 0, len(items))
	for _, e := range items {
		if kw != "" {
			if !strings.Contains(strings.ToLower(e.Command), kw) &&
				!strings.Contains(strings.ToLower(e.HostName), kw) {
				continue
			}
		}
		out = append(out, e)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out, nil
}

// RecordCommand 追加一条命令历史。
//
// 去重策略：同一次回车可能因为终端的 CR/LF 被上报两次，因此对"同一会话、
// 同一命令、1.5 秒内"的重复上报直接丢弃；用户真正连续执行两次同样的命令
// 通常间隔更久，不会被误合并。
func (a *App) RecordCommand(in RecordInput) (domain.HistoryEntry, error) {
	cmd := strings.TrimSpace(in.Command)
	if cmd == "" {
		return domain.HistoryEntry{}, nil
	}
	// 纯控制字符（例如只按了 Ctrl+C）不记录。
	if isControlOnly(cmd) {
		return domain.HistoryEntry{}, nil
	}

	prefs, _ := a.prefs.Load()
	items, err := a.hist.Load()
	if err != nil {
		return domain.HistoryEntry{}, err
	}

	var hostID, hostName string
	if in.SessionID != "" {
		a.mu.Lock()
		if s, ok := a.sessions[in.SessionID]; ok {
			hostID, hostName = s.info.HostID, s.info.HostName
		}
		a.mu.Unlock()
	}

	if len(items) > 0 {
		last := items[0]
		if last.Command == cmd && last.SessionID == in.SessionID &&
			now().Sub(last.At) < 1500*time.Millisecond {
			return last, nil
		}
	}

	source := in.Source
	if source == "" {
		source = "terminal"
	}
	entry := domain.HistoryEntry{
		ID:        newID("hist"),
		At:        now(),
		HostID:    hostID,
		HostName:  hostName,
		SessionID: in.SessionID,
		Command:   cmd,
		Source:    source,
	}

	items = append([]domain.HistoryEntry{entry}, items...)
	limit := prefs.HistoryLimit
	if limit <= 0 {
		limit = 5000
	}
	if len(items) > limit {
		items = items[:limit]
	}
	if err := a.hist.Save(items); err != nil {
		return domain.HistoryEntry{}, err
	}
	return entry, nil
}

// isControlOnly 判断字符串是否只由控制字符组成。
func isControlOnly(s string) bool {
	for _, r := range s {
		if r >= 0x20 && r != 0x7f {
			return false
		}
	}
	return true
}

// DeleteHistory 删除单条历史。
func (a *App) DeleteHistory(id string) error {
	items, err := a.hist.Load()
	if err != nil {
		return err
	}
	for i := range items {
		if items[i].ID == id {
			items = append(items[:i], items[i+1:]...)
			return a.hist.Save(items)
		}
	}
	return domain.Errorf(domain.CodeNotFound, "历史记录不存在: %s", id)
}

// ClearHistory 清空全部历史。
func (a *App) ClearHistory() error {
	return a.hist.Save([]domain.HistoryEntry{})
}

// HistoryStats 是历史统计，用于侧边栏展示。
type HistoryStats struct {
	Total   int `json:"total"`
	Today   int `json:"today"`
	Hosts   int `json:"hosts"`
}

// GetHistoryStats 统计历史总量、今日数量与涉及主机数。
func (a *App) GetHistoryStats() (HistoryStats, error) {
	items, err := a.hist.Load()
	if err != nil {
		return HistoryStats{}, err
	}
	stats := HistoryStats{Total: len(items)}
	startOfDay := time.Now().Truncate(24 * time.Hour)
	hosts := map[string]struct{}{}
	for _, e := range items {
		if e.At.After(startOfDay) {
			stats.Today++
		}
		if e.HostID != "" {
			hosts[e.HostID] = struct{}{}
		}
	}
	stats.Hosts = len(hosts)
	return stats, nil
}
