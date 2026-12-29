package app

import (
	"context"
	"errors"
	"net"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/xywendz/terminal-fly/internal/domain"
	"github.com/xywendz/terminal-fly/internal/platform/credential"
	"github.com/xywendz/terminal-fly/internal/sshx"
	"github.com/xywendz/terminal-fly/internal/wslx"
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
	Kind         domain.HostKind   `json:"kind"`
	Address      string            `json:"address"`
	Port         int               `json:"port"`
	Username     string            `json:"username"`
	AuthMethod   domain.AuthMethod `json:"auth_method"`
	KeyID        string            `json:"key_id"`
	TerminalType string            `json:"terminal_type"`
	Charset      string            `json:"charset"`
	ProxyCommand string            `json:"proxy_command"`
	// JumpHostID 指向前置跳板机；与 ProxyCommand 互斥。
	JumpHostID string `json:"jump_host_id"`
	// 以下三个字段仅 Kind == wsl 时有效。
	WSLDistro string   `json:"wsl_distro"`
	WSLUser   string   `json:"wsl_user"`
	WSLDir    string   `json:"wsl_dir"`
	Tags      []string `json:"tags"`
	Color     string   `json:"color"`
	Notes     string   `json:"notes"`
}

// ToHost 转换成领域实体，时间戳留空由保存逻辑填充。
func (d HostDraft) ToHost() domain.Host {
	return domain.Host{
		ID:           d.ID,
		Name:         d.Name,
		Group:        d.Group,
		Kind:         d.Kind,
		Address:      d.Address,
		Port:         d.Port,
		Username:     d.Username,
		AuthMethod:   d.AuthMethod,
		KeyID:        d.KeyID,
		TerminalType: d.TerminalType,
		Charset:      d.Charset,
		ProxyCommand: d.ProxyCommand,
		JumpHostID:   d.JumpHostID,
		WSLDistro:    d.WSLDistro,
		WSLUser:      d.WSLUser,
		WSLDir:       d.WSLDir,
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
//
// 按 Kind 分流校验：SSH 主机保持原有规则；WSL 主机只校验发行版/用户/起始目录，
// 并清空 SSH 专属字段（地址、端口、用户名、认证、密钥、跳板、ProxyCommand）。
func (a *App) SaveHost(in HostInput) (domain.Host, error) {
	h := in.Host.ToHost()
	h.Name = strings.TrimSpace(h.Name)
	h.Group = strings.TrimSpace(h.Group)
	h.Address = strings.TrimSpace(h.Address)
	h.Username = strings.TrimSpace(h.Username)
	h.JumpHostID = strings.TrimSpace(h.JumpHostID)
	h.WSLDistro = strings.TrimSpace(h.WSLDistro)
	h.WSLUser = strings.TrimSpace(h.WSLUser)
	h.WSLDir = strings.TrimSpace(h.WSLDir)
	h.Kind = h.EffectiveKind()

	if h.Kind != domain.HostKindSSH && h.Kind != domain.HostKindWSL {
		return domain.Host{}, domain.Errorf(domain.CodeInvalid, "不支持的连接类型: %s", h.Kind)
	}
	if h.Name == "" {
		return domain.Host{}, domain.NewError(domain.CodeInvalid, "主机名称不能为空", nil)
	}
	if h.TerminalType == "" {
		h.TerminalType = "xterm-256color"
	}

	// 记录是否显式配置了跳板机：新建/编辑 WSL 主机时配跳板属于非法配置；
	// 但从已有 SSH 主机切换为 WSL 时属于迁移，应当静默清理旧跳板字段。
	explicitJump := h.IsWSL() && h.JumpHostID != ""
	if h.IsWSL() {
		if err := wslx.ValidateLaunch(h.WSLDistro, h.WSLUser, h.WSLDir); err != nil {
			return domain.Host{}, err
		}
		// "~" 与空值同义，统一存空，避免界面与同步出现两种写法。
		if h.WSLDir == "~" {
			h.WSLDir = ""
		}
		h.Address, h.Port, h.Username = "", 0, ""
		h.AuthMethod, h.KeyID, h.ProxyCommand, h.JumpHostID = "", "", "", ""
	} else {
		h.WSLDistro, h.WSLUser, h.WSLDir = "", "", ""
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
	var prev *domain.Host
	if isNew {
		h.ID = newID("host")
		h.CreatedAt = nowTime
	} else {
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
	if explicitJump && (prev == nil || prev.IsWSL()) {
		return domain.Host{}, domain.NewError(domain.CodeInvalid, "WSL 主机不支持跳板机", nil)
	}
	h.UpdatedAt = nowTime

	// 跳板机链路校验：把新配置代入主机列表后跑一次解析，自引用、环、缺失、
	// 超深与 ProxyCommand 冲突都能一次覆盖，避免把非法链路写进 hosts.json。
	if err := a.validateJumpChain(hosts, h); err != nil {
		return domain.Host{}, err
	}

	if h.IsWSL() {
		// WSL 主机不使用凭证；从 SSH 改为 WSL 时清理残留的密码/口令。
		if prev != nil && !prev.IsWSL() {
			if err := a.cred.Delete(credential.HostPasswordKey(h.ID)); err != nil {
				return domain.Host{}, domain.NewError(domain.CodeInternal, "清除凭证失败", err)
			}
			_ = a.cred.Delete(credential.HostPassphraseKey(h.ID))
			a.sync.NotifyLocalChange()
		}
		h.HasPassword = false
		h.KeyHasPassphrase = false
	} else {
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

	// 清理指向该主机的跳板引用：删除跳板机后，依赖它的主机退回直连，
	// 而不是留下一条指向已删除主机的悬挂链路（下次连接必然失败）。
	referencesCleared := false
	for i := range hosts {
		if hosts[i].JumpHostID == id {
			hosts[i].JumpHostID = ""
			hosts[i].UpdatedAt = now()
			referencesCleared = true
		}
	}
	if referencesCleared {
		a.notify("info", "该主机被用作跳板，相关主机已改为直连")
	}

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
	if h.IsWSL() {
		return a.testWSLHost(h, start), nil
	}
	// 未提供密码时回退到已保存的凭证。
	if in.Password != nil && *in.Password != "" {
		h.HasPassword = true
	}
	client, closeChain, err := a.dialChainEphemeral(h, in)
	if err != nil {
		return TestHostResult{OK: false, Message: domain.MessageOf(err), DurationMs: time.Since(start).Milliseconds()}, nil
	}
	version := string(client.SSH().ServerVersion())
	closeChain()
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

// 拨号超时：单跳沿用原有 20s；整条链路另有总预算，避免多级跳逐跳叠加。
const (
	hopTimeout   = 20 * time.Second
	chainBudget  = 60 * time.Second
	keepAliveGap = 30 * time.Second
)

// dialHost 使用已保存的凭证建立连接（不经跳板）。
func (a *App) dialHost(h domain.Host) (*sshx.Client, error) {
	// 空 HostInput 表示"不使用任何临时覆盖"，密码/口令全部从凭证库读取。
	return a.dialHostOver(h, HostInput{}, nil, hopTimeout)
}

// dialHostOver 建立到 h 的连接。parent 非 nil 时表示经跳板：传输层改为在
// parent 上打开一条 direct-tcpip 通道，本机的 ProxyCommand 随之失效。
func (a *App) dialHostOver(h domain.Host, in HostInput, parent *sshx.Client, timeout time.Duration) (*sshx.Client, error) {
	if h.IsWSL() {
		return nil, domain.NewError(domain.CodeInvalid, "该操作仅支持 SSH 主机", nil)
	}
	prefs, err := a.prefs.Load()
	if err == nil {
		a.verifier.SetPolicy(prefs.HostKeyPolicy)
	}

	auth, err := a.authMaterials(h, in)
	if err != nil {
		return nil, err
	}
	if timeout <= 0 {
		timeout = hopTimeout
	}
	opts := sshx.DialOptions{
		Address:           h.AddressString(),
		User:              h.Username,
		Auth:              auth,
		Timeout:           timeout,
		HostKeyCallback:   a.verifier.Callback(),
		KeepAliveInterval: keepAliveGap,
	}
	if parent != nil {
		// 每跳的凭证、指纹校验、keepalive 都取自该跳自己的配置，互不串味。
		opts.Dialer = func(ctx context.Context, address string) (net.Conn, error) {
			return parent.DialTCP(ctx, address)
		}
	} else {
		opts.ProxyCommand = h.ProxyCommand
	}
	return sshx.Dial(opts)
}

// dialChainEphemeral 为"测试连接"建立一条临时链路：逐跳拨号但不进连接池，
// 返回的 close 会按逆序关闭整条链，不影响正在使用的会话。
func (a *App) dialChainEphemeral(h domain.Host, in HostInput) (*sshx.Client, func(), error) {
	chain, err := a.resolveChain(h)
	if err != nil {
		return nil, nil, err
	}
	clients := make([]*sshx.Client, 0, len(chain))
	closeAll := func() {
		for i := len(clients) - 1; i >= 0; i-- {
			_ = clients[i].Close()
		}
	}
	var parent *sshx.Client
	for i, hop := range chain {
		// 临时密码/口令只作用于目标主机，跳板机一律用已保存凭证。
		override := HostInput{}
		if i == len(chain)-1 {
			override = in
		}
		client, err := a.dialHostOver(hop, override, parent, hopTimeout)
		if err != nil {
			closeAll()
			if len(chain) > 1 {
				return nil, nil, wrapHopError(err, i, hop, len(chain))
			}
			return nil, nil, err
		}
		clients = append(clients, client)
		parent = client
	}
	return parent, closeAll, nil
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
