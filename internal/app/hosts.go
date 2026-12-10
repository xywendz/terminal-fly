package app

import (
	"errors"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/xywendz/terminal-fly/internal/domain"
	"github.com/xywendz/terminal-fly/internal/platform/credential"
	"github.com/xywendz/terminal-fly/internal/sshx"
)

// HostDraft 是前端提交的主机字段。
//
// 刻意不包含 CreatedAt / UpdatedAt / LastUsedAt / HasPassword / KeyHasPassphrase：
//   - 时间戳与凭证状态由服务端维护，客户端无权也不应该传；
//   - time.Time 字段会走 Wails 的解码器，空字符串会触发
//     "parsing time \"\" as RFC3339" 之类的解析错误（新建主机时必然发生）。
type HostDraft struct {
	ID           string            `json:"id"`
	Name         string            `json:"name"`
	Group        string            `json:"group"`
	Address      string            `json:"address"`
	Port         int               `json:"port"`
	Username     string            `json:"username"`
	AuthMethod   domain.AuthMethod `json:"auth_method"`
	KeyID        string            `json:"key_id"`
	TerminalType string            `json:"terminal_type"`
	Charset      string            `json:"charset"`
	ProxyCommand string            `json:"proxy_command"`
	Tags         []string          `json:"tags"`
	Color        string            `json:"color"`
	Notes        string            `json:"notes"`
}

// ToHost 转换成领域实体，时间戳留空由保存逻辑填充。
func (d HostDraft) ToHost() domain.Host {
	return domain.Host{
		ID:           d.ID,
		Name:         d.Name,
		Group:        d.Group,
		Address:      d.Address,
		Port:         d.Port,
		Username:     d.Username,
		AuthMethod:   d.AuthMethod,
		KeyID:        d.KeyID,
		TerminalType: d.TerminalType,
		Charset:      d.Charset,
		ProxyCommand: d.ProxyCommand,
		Tags:         d.Tags,
		Color:        d.Color,
		Notes:        d.Notes,
	}
}

// HostInput 是保存/测试主机的入参。
//
// Password / Passphrase 使用指针以区分三种语义：
//   - nil：保持不变（编辑时用户没动密码框）
//   - 指向空串：清除已保存的凭证
//   - 指向非空串：写入/覆盖凭证
type HostInput struct {
	Host       HostDraft `json:"host"`
	Password   *string   `json:"password"`
	Passphrase *string   `json:"passphrase"`
}

// ListHosts 返回全部主机（按分组、名称排序）。
func (a *App) ListHosts() ([]domain.Host, error) {
	hosts, err := a.hosts.Load()
	if err != nil {
		return nil, err
	}
	sort.SliceStable(hosts, func(i, j int) bool {
		if hosts[i].Group != hosts[j].Group {
			return hosts[i].Group < hosts[j].Group
		}
		return strings.ToLower(hosts[i].Name) < strings.ToLower(hosts[j].Name)
	})
	return hosts, nil
}

// GetHost 按 ID 读取主机。
func (a *App) GetHost(id string) (domain.Host, error) {
	hosts, err := a.hosts.Load()
	if err != nil {
		return domain.Host{}, err
	}
	for _, h := range hosts {
		if h.ID == id {
			return h, nil
		}
	}
	return domain.Host{}, domain.Errorf(domain.CodeNotFound, "主机不存在: %s", id)
}

// SaveHost 新增或更新主机，并同步凭证。
func (a *App) SaveHost(in HostInput) (domain.Host, error) {
	h := in.Host.ToHost()
	h.Name = strings.TrimSpace(h.Name)
	h.Address = strings.TrimSpace(h.Address)
	h.Username = strings.TrimSpace(h.Username)
	h.Group = strings.TrimSpace(h.Group)

	if h.Name == "" {
		return domain.Host{}, domain.NewError(domain.CodeInvalid, "主机名称不能为空", nil)
	}
	if h.Address == "" {
		return domain.Host{}, domain.NewError(domain.CodeInvalid, "主机地址不能为空", nil)
	}
	if h.Username == "" {
		return domain.Host{}, domain.NewError(domain.CodeInvalid, "用户名不能为空", nil)
	}
	if h.Port <= 0 || h.Port > 65535 {
		h.Port = 22
	}
	if h.AuthMethod == "" {
		h.AuthMethod = domain.AuthPassword
	}
	switch h.AuthMethod {
	case domain.AuthPassword, domain.AuthKey, domain.AuthAgent, domain.AuthKeyboard:
	default:
		return domain.Host{}, domain.Errorf(domain.CodeInvalid, "不支持的认证方式: %s", h.AuthMethod)
	}
	if h.AuthMethod == domain.AuthKey && h.KeyID == "" {
		return domain.Host{}, domain.NewError(domain.CodeInvalid, "选择密钥认证时必须指定密钥", nil)
	}
	if h.TerminalType == "" {
		h.TerminalType = "xterm-256color"
	}

	hosts, err := a.hosts.Load()
	if err != nil {
		return domain.Host{}, err
	}
	// 名称唯一，避免"按名称连接"和 scp 命令解析出现歧义。
	for _, other := range hosts {
		if other.ID != h.ID && strings.EqualFold(other.Name, h.Name) {
			return domain.Host{}, domain.Errorf(domain.CodeConflict, "已存在同名主机: %s", h.Name)
		}
	}

	nowTime := now()
	isNew := h.ID == ""
	if isNew {
		h.ID = newID("host")
		h.CreatedAt = nowTime
	} else {
		var prev *domain.Host
		for i := range hosts {
			if hosts[i].ID == h.ID {
				prev = &hosts[i]
				break
			}
		}
		if prev == nil {
			return domain.Host{}, domain.Errorf(domain.CodeNotFound, "主机不存在: %s", h.ID)
		}
		h.CreatedAt = prev.CreatedAt
		h.LastUsedAt = prev.LastUsedAt
	}
	h.UpdatedAt = nowTime

	// 凭证处理：先写凭证再写配置，避免配置显示"已保存密码"但实际没有。
	if in.Password != nil {
		if err := a.applySecret(credential.HostPasswordKey(h.ID), *in.Password); err != nil {
			return domain.Host{}, err
		}
		h.HasPassword = *in.Password != ""
	}
	if in.Passphrase != nil {
		if err := a.applySecret(credential.HostPassphraseKey(h.ID), *in.Passphrase); err != nil {
			return domain.Host{}, err
		}
		h.KeyHasPassphrase = *in.Passphrase != ""
	}
	// 已保存的密码状态需要以凭证库为准，避免前端只传了 Host 而丢失标记。
	if in.Password == nil {
		if _, err := a.cred.Get(credential.HostPasswordKey(h.ID)); err == nil {
			h.HasPassword = true
		}
	}
	if in.Passphrase == nil {
		if _, err := a.cred.Get(credential.HostPassphraseKey(h.ID)); err == nil {
			h.KeyHasPassphrase = true
		}
	}

	replaced := false
	for i := range hosts {
		if hosts[i].ID == h.ID {
			hosts[i] = h
			replaced = true
			break
		}
	}
	if !replaced {
		hosts = append(hosts, h)
	}
	if err := a.saveHosts(hosts); err != nil {
		return domain.Host{}, err
	}
	return h, nil
}

func (a *App) applySecret(key, value string) error {
	if value == "" {
		if err := a.cred.Delete(key); err != nil {
			return domain.NewError(domain.CodeInternal, "清除凭证失败", err)
		}
		// HasPassword 等标记在同步载荷里会被脱敏，光靠数据指纹发现不了这类变更。
		a.sync.NotifyLocalChange()
		return nil
	}
	if err := a.cred.Put(key, value); err != nil {
		return domain.NewError(domain.CodeInternal, "保存凭证失败", err)
	}
	a.sync.NotifyLocalChange()
	return nil
}

// DeleteHost 删除主机及其全部凭证。
func (a *App) DeleteHost(id string) error {
	hosts, err := a.hosts.Load()
	if err != nil {
		return err
	}
	idx := -1
	for i := range hosts {
		if hosts[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return domain.Errorf(domain.CodeNotFound, "主机不存在: %s", id)
	}
	// 关闭该主机上仍活动的会话。
	a.closeSessionsOfHost(id)

	hosts = append(hosts[:idx], hosts[idx+1:]...)
	a.sync.RecordDeletion(domain.SyncTombHost, id)
	if err := a.saveHosts(hosts); err != nil {
		return err
	}
	if err := a.cred.DeletePrefix(credential.HostPasswordPrefix + id + "/"); err != nil {
		return domain.NewError(domain.CodeInternal, "清理主机凭证失败", err)
	}
	return nil
}

// TestHostResult 是连接测试结果。
type TestHostResult struct {
	OK            bool   `json:"ok"`
	Message       string `json:"message"`
	ServerVersion string `json:"server_version,omitempty"`
	DurationMs    int64  `json:"duration_ms"`
}

// TestHost 尝试连接并立即断开，用于保存前验证配置。
func (a *App) TestHost(in HostInput) (TestHostResult, error) {
	start := now()
	h := in.Host.ToHost()
	if h.ID == "" {
		h.ID = "test"
	}
	// 未提供密码时回退到已保存的凭证。
	if in.Password != nil && *in.Password != "" {
		h.HasPassword = true
	}
	client, err := a.dialHostWithOverride(h, in)
	if err != nil {
		return TestHostResult{OK: false, Message: domain.MessageOf(err), DurationMs: time.Since(start).Milliseconds()}, nil
	}
	version := string(client.SSH().ServerVersion())
	_ = client.Close()
	return TestHostResult{
		OK:            true,
		Message:       "连接成功",
		ServerVersion: version,
		DurationMs:    time.Since(start).Milliseconds(),
	}, nil
}

// Groups 返回主机分组的去重列表。
// ungroupedLabel 是前端展示"未分组"用的名字；它在后端不代表真实分组，
// 主机存储里用空字符串表示。
const ungroupedLabel = "未分组"

func validateGroupName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", domain.NewError(domain.CodeInvalid, "分组名称不能为空", nil)
	}
	if utf8.RuneCountInString(name) > 32 {
		return "", domain.NewError(domain.CodeInvalid, "分组名称最多 32 个字符", nil)
	}
	if name == ungroupedLabel {
		return "", domain.NewError(domain.CodeInvalid, "「未分组」是保留名称", nil)
	}
	return name, nil
}

// allGroupNames 合并"显式注册的分组"和"主机上已经在用的分组"。
// 后者兼容老数据：历史版本没有 groups.json，分组信息只存在于 host.group。
func (a *App) allGroupNames() ([]string, error) {
	registered, err := a.groups.Load()
	if err != nil {
		return nil, err
	}
	hosts, err := a.hosts.Load()
	if err != nil {
		return nil, err
	}

	seen := map[string]struct{}{}
	out := []string{}
	add := func(g string) {
		g = strings.TrimSpace(g)
		if g == "" {
			return
		}
		if _, ok := seen[g]; ok {
			return
		}
		seen[g] = struct{}{}
		out = append(out, g)
	}
	for _, g := range registered {
		add(g)
	}
	for _, h := range hosts {
		add(h.Group)
	}
	sort.Strings(out)
	return out, nil
}

// Groups 返回全部分组名，包括还没有主机的空分组。
func (a *App) Groups() ([]string, error) {
	return a.allGroupNames()
}

// CreateGroup 新建一个分组（允许暂时没有主机）。
func (a *App) CreateGroup(name string) ([]string, error) {
	a.groupMu.Lock()
	defer a.groupMu.Unlock()

	name, err := validateGroupName(name)
	if err != nil {
		return nil, err
	}
	current, err := a.groups.Load()
	if err != nil {
		return nil, err
	}
	all, err := a.allGroupNames()
	if err != nil {
		return nil, err
	}
	for _, g := range all {
		if strings.EqualFold(g, name) {
			return nil, domain.Errorf(domain.CodeConflict, "分组「%s」已存在", name)
		}
	}
	current = append(current, name)
	sort.Strings(current)
	if err := a.saveGroups(current); err != nil {
		return nil, err
	}
	return a.allGroupNames()
}

// RenameGroup 重命名分组，并把该分组下所有主机的归属一起改掉。
func (a *App) RenameGroup(oldName, nextName string) ([]string, error) {
	a.groupMu.Lock()
	defer a.groupMu.Unlock()

	oldName = strings.TrimSpace(oldName)
	nextName, err := validateGroupName(nextName)
	if err != nil {
		return nil, err
	}
	if oldName == "" {
		return nil, domain.NewError(domain.CodeInvalid, "原分组名不能为空", nil)
	}
	if strings.EqualFold(oldName, nextName) {
		return a.allGroupNames()
	}

	all, err := a.allGroupNames()
	if err != nil {
		return nil, err
	}
	exists := false
	for _, g := range all {
		if strings.EqualFold(g, oldName) {
			exists = true
		} else if strings.EqualFold(g, nextName) {
			return nil, domain.Errorf(domain.CodeConflict, "分组「%s」已存在", nextName)
		}
	}
	if !exists {
		return nil, domain.Errorf(domain.CodeNotFound, "分组不存在: %s", oldName)
	}

	// 先改主机，再改分组清单。任一步失败都只是多留一个空分组，不会丢数据。
	hosts, err := a.hosts.Load()
	if err != nil {
		return nil, err
	}
	changed := false
	for i := range hosts {
		if strings.EqualFold(strings.TrimSpace(hosts[i].Group), oldName) {
			hosts[i].Group = nextName
			hosts[i].UpdatedAt = now()
			changed = true
		}
	}
	if changed {
		if err := a.saveHosts(hosts); err != nil {
			return nil, err
		}
	}

	registered, err := a.groups.Load()
	if err != nil {
		return nil, err
	}
	renamed := false
	for i := range registered {
		if strings.EqualFold(registered[i], oldName) {
			registered[i] = nextName
			renamed = true
		}
	}
	if !renamed {
		registered = append(registered, nextName)
	}
	sort.Strings(registered)
	if err := a.saveGroups(registered); err != nil {
		return nil, err
	}
	return a.allGroupNames()
}

// DeleteGroup 删除分组，组内主机移动到 moveTo（空串或"未分组"表示取消分组）。
func (a *App) DeleteGroup(name, moveTo string) ([]string, error) {
	a.groupMu.Lock()
	defer a.groupMu.Unlock()

	name = strings.TrimSpace(name)
	if name == "" {
		return nil, domain.NewError(domain.CodeInvalid, "分组名不能为空", nil)
	}
	moveTo = strings.TrimSpace(moveTo)
	if strings.EqualFold(name, moveTo) {
		return nil, domain.NewError(domain.CodeInvalid, "目标分组不能与被删除的分组相同", nil)
	}

	all, err := a.allGroupNames()
	if err != nil {
		return nil, err
	}
	exists := false
	targetExists := false
	for _, g := range all {
		if strings.EqualFold(g, name) {
			exists = true
			continue
		}
		if moveTo != "" && !strings.EqualFold(moveTo, ungroupedLabel) && strings.EqualFold(g, moveTo) {
			targetExists = true
		}
	}
	if !exists {
		return nil, domain.Errorf(domain.CodeNotFound, "分组不存在: %s", name)
	}
	if moveTo != "" && !strings.EqualFold(moveTo, ungroupedLabel) && !targetExists {
		return nil, domain.Errorf(domain.CodeNotFound, "目标分组不存在: %s", moveTo)
	}

	hosts, err := a.hosts.Load()
	if err != nil {
		return nil, err
	}
	changed := false
	for i := range hosts {
		if !strings.EqualFold(strings.TrimSpace(hosts[i].Group), name) {
			continue
		}
		if moveTo == "" || strings.EqualFold(moveTo, ungroupedLabel) {
			hosts[i].Group = ""
		} else {
			hosts[i].Group = moveTo
		}
		hosts[i].UpdatedAt = now()
		changed = true
	}
	if changed {
		if err := a.saveHosts(hosts); err != nil {
			return nil, err
		}
	}

	registered, err := a.groups.Load()
	if err != nil {
		return nil, err
	}
	kept := make([]string, 0, len(registered))
	for _, g := range registered {
		if !strings.EqualFold(g, name) {
			kept = append(kept, g)
		}
	}
	a.sync.RecordDeletion(domain.SyncTombGroup, name)
	if err := a.saveGroups(kept); err != nil {
		return nil, err
	}
	return a.allGroupNames()
}

// dialHost 使用已保存的凭证建立连接。
func (a *App) dialHost(h domain.Host) (*sshx.Client, error) {
	// 空 HostInput 表示"不使用任何临时覆盖"，密码/口令全部从凭证库读取。
	return a.dialHostWithOverride(h, HostInput{})
}

// dialHostWithOverride 允许用入参中的临时密码/密钥覆盖已保存凭证（保存前测试用）。
func (a *App) dialHostWithOverride(h domain.Host, in HostInput) (*sshx.Client, error) {
	prefs, err := a.prefs.Load()
	if err == nil {
		a.verifier.SetPolicy(prefs.HostKeyPolicy)
	}

	auth, err := a.authMaterials(h, in)
	if err != nil {
		return nil, err
	}
	client, err := sshx.Dial(sshx.DialOptions{
		Address:           h.AddressString(),
		User:              h.Username,
		Auth:              auth,
		Timeout:           20 * time.Second,
		HostKeyCallback:   a.verifier.Callback(),
		ProxyCommand:      h.ProxyCommand,
		KeepAliveInterval: 30 * time.Second,
	})
	if err != nil {
		return nil, err
	}
	return client, nil
}

// authMaterials 按主机配置组装认证材料。
func (a *App) authMaterials(h domain.Host, in HostInput) ([]sshx.AuthMaterial, error) {
	switch h.AuthMethod {
	case domain.AuthKey:
		priv, err := a.cred.Get(credential.KeyPrivateKey(h.KeyID))
		if err != nil {
			if errors.Is(err, credential.ErrNotFound) {
				return nil, domain.NewError(domain.CodeNotFound, "未找到该主机关联的私钥", err)
			}
			return nil, domain.NewError(domain.CodeInternal, errReadPrivateKey, err)
		}
		passphrase := ""
		if in.Passphrase != nil {
			passphrase = *in.Passphrase
		} else {
			passphrase = a.lookupPassphrase(h)
		}
		return []sshx.AuthMaterial{{PrivateKey: []byte(priv), Passphrase: passphrase}}, nil

	case domain.AuthAgent:
		return []sshx.AuthMaterial{{UseAgent: true}}, nil

	case domain.AuthKeyboard:
		pw := a.lookupPassword(h, in)
		if pw == "" {
			return nil, domain.NewError(domain.CodeAuth, "该主机未保存密码，请先在主机设置中填写", nil)
		}
		return []sshx.AuthMaterial{{Password: pw}}, nil

	default: // password
		pw := a.lookupPassword(h, in)
		if pw == "" {
			return nil, domain.NewError(domain.CodeAuth, "该主机未保存密码，请先在主机设置中填写", nil)
		}
		return []sshx.AuthMaterial{{Password: pw}}, nil
	}
}

func (a *App) lookupPassword(h domain.Host, in HostInput) string {
	if in.Password != nil && *in.Password != "" {
		return *in.Password
	}
	if h.ID == "" {
		return ""
	}
	pw, err := a.cred.Get(credential.HostPasswordKey(h.ID))
	if err != nil {
		return ""
	}
	return pw
}

func (a *App) lookupPassphrase(h domain.Host) string {
	if h.ID != "" {
		if p, err := a.cred.Get(credential.HostPassphraseKey(h.ID)); err == nil && p != "" {
			return p
		}
	}
	if h.KeyID != "" {
		if p, err := a.cred.Get(credential.KeyPassphraseKey(h.KeyID)); err == nil {
			return p
		}
	}
	return ""
}

// touchHost 更新最近使用时间。
func (a *App) touchHost(id string) {
	hosts, err := a.hosts.Load()
	if err != nil {
		return
	}
	for i := range hosts {
		if hosts[i].ID == id {
			hosts[i].LastUsedAt = now()
			_ = a.saveHosts(hosts)
			return
		}
	}
}
