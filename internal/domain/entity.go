// Package domain 定义终端客户端的内核实体与端口契约。
//
// 本包不依赖任何外部库（除标准库），上层 app / bridge / sshx 都围绕这里
// 的类型做编排，保证业务语义集中且可测试。
package domain

import "time"

// AuthMethod 描述主机使用的认证方式。
type AuthMethod string

const (
	// AuthPassword 使用保存的密码登录。
	AuthPassword AuthMethod = "password"
	// AuthKey 使用密钥对登录（可带 passphrase）。
	AuthKey AuthMethod = "key"
	// AuthAgent 使用本机 SSH Agent。
	AuthAgent AuthMethod = "agent"
	// AuthKeyboard 使用 keyboard-interactive（常见于 OTP/双因子）。
	AuthKeyboard AuthMethod = "keyboard-interactive"
)

// HostKeyPolicy 描述服务端主机指纹校验策略。
type HostKeyPolicy string

const (
	// HostKeyStrict 未知主机直接拒绝连接。
	HostKeyStrict HostKeyPolicy = "strict"
	// HostKeyTOFU 首次连接自动信任并记录指纹，指纹变化时拒绝。
	HostKeyTOFU HostKeyPolicy = "tofu"
	// HostKeyInsecure 不校验主机指纹（仅调试用，界面会显著警告）。
	HostKeyInsecure HostKeyPolicy = "insecure"
)

// HostKind 描述主机的连接类型。空值等价于 ssh（兼容没有该字段的老数据）。
type HostKind string

const (
	// HostKindSSH 通过 SSH 连接远端主机。
	HostKindSSH HostKind = "ssh"
	// HostKindWSL 通过 wsl.exe 打开本机 Windows Subsystem for Linux 会话。
	HostKindWSL HostKind = "wsl"
)

// Host 是一台可连接的主机配置（SSH 主机或本机 WSL 发行版）。
// 密码/私钥等敏感信息不落在这里，只保存凭证库中的引用键。
type Host struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Group    string   `json:"group,omitempty"`
	Kind     HostKind `json:"kind,omitempty"`
	Address  string   `json:"address"`
	Port     int      `json:"port"`
	Username string   `json:"username"`

	// 以下三个字段仅 Kind == wsl 时有效：
	// WSLDistro 是发行版注册名（wsl.exe -d 的参数）；WSLUser 为空表示发行版默认用户；
	// WSLDir 为空表示家目录（~）。
	WSLDistro string `json:"wsl_distro,omitempty"`
	WSLUser   string `json:"wsl_user,omitempty"`
	WSLDir    string `json:"wsl_dir,omitempty"`

	AuthMethod AuthMethod `json:"auth_method"`
	// KeyID 指向 keys.json 中的密钥元数据（AuthMethod 为 key 时有效）。
	KeyID string `json:"key_id,omitempty"`
	// TerminalType 作为 TERM 传给远端，默认 xterm-256color。
	TerminalType string `json:"terminal_type,omitempty"`
	// Charset 预留字段：远端字符集，默认 UTF-8。
	Charset string `json:"charset,omitempty"`

	// ProxyCommand 预留：本地代理命令（如 nc -X 5 -x ...）。
	ProxyCommand string `json:"proxy_command,omitempty"`

	// JumpHostID 指向前置跳板机（另一台已保存主机的 ID），空表示直连。
	// 多级跳通过链式引用表达：目标的 JumpHostID 指向 A、A 的 JumpHostID 指向 B，
	// 拨号顺序即 B → A → 目标。与 ProxyCommand 互斥（保存时校验）。
	JumpHostID string `json:"jump_host_id,omitempty"`

	Tags  []string `json:"tags,omitempty"`
	Color string   `json:"color,omitempty"`
	Notes string   `json:"notes,omitempty"`

	// 是否在凭证库中保存了密码（界面用于提示"已保存密码"）。
	HasPassword bool `json:"has_password"`
	// 密钥是否带 passphrase。
	KeyHasPassphrase bool `json:"key_has_passphrase"`

	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	// omitzero（不是 omitempty）：time.Time 是结构体，omitempty 对零值无效，
	// 会序列化成 "0001-01-01T00:00:00Z"，前端曾把它当成真实时间显示。
	LastUsedAt time.Time `json:"last_used_at,omitzero"`
}

// EffectiveKind 返回归一化后的连接类型：空值视为 ssh。
func (h Host) EffectiveKind() HostKind {
	if h.Kind == HostKindWSL {
		return HostKindWSL
	}
	return HostKindSSH
}

// IsWSL 报告该主机是否是本机 WSL 发行版。
func (h Host) IsWSL() bool { return h.Kind == HostKindWSL }

// AddressString 返回 host:port 形式的网络地址；WSL 主机返回 wsl://<发行版>。
func (h Host) AddressString() string {
	if h.IsWSL() {
		return "wsl://" + h.WSLDistro
	}
	port := h.Port
	if port <= 0 {
		port = 22
	}
	return h.Address + ":" + itoa(port)
}

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	var buf [8]byte
	i := len(buf)
	neg := v < 0
	if neg {
		v = -v
	}
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

// KeyType 是密钥算法类型。
type KeyType string

const (
	KeyED25519 KeyType = "ed25519"
	KeyRSA2048 KeyType = "rsa-2048"
	KeyRSA4096 KeyType = "rsa-4096"
	KeyECDSA   KeyType = "ecdsa-p256"
)

// KeyMeta 是密钥对的公开元数据；私钥本体存放在凭证库。
type KeyMeta struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	Type          KeyType   `json:"type"`
	PublicKey     string    `json:"public_key"`
	Fingerprint   string    `json:"fingerprint"`
	Comment       string    `json:"comment,omitempty"`
	HasPassphrase bool      `json:"has_passphrase"`
	Source        string    `json:"source,omitempty"` // generated | imported
	CreatedAt     time.Time `json:"created_at"`
}

// Folder 是命令收藏的目录节点，通过 ParentID 组成树。
type Folder struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	ParentID  string    `json:"parent_id,omitempty"`
	Sort      int       `json:"sort"`
	CreatedAt time.Time `json:"created_at"`
}

// Command 是一条收藏命令。
type Command struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Command     string   `json:"command"`
	Description string   `json:"description,omitempty"`
	FolderID    string   `json:"folder_id,omitempty"`
	HostID      string   `json:"host_id,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	UsageCount  int      `json:"usage_count"`
	// 同上：收藏命令的零值 LastUsedAt 不能发到前端。
	LastUsedAt time.Time `json:"last_used_at,omitzero"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// HistoryEntry 是一条命令历史。
type HistoryEntry struct {
	ID         string    `json:"id"`
	At         time.Time `json:"at"`
	HostID     string    `json:"host_id,omitempty"`
	HostName   string    `json:"host_name,omitempty"`
	SessionID  string    `json:"session_id,omitempty"`
	Command    string    `json:"command"`
	Source     string    `json:"source"` // terminal | manual | favorite
	ExitCode   int       `json:"exit_code,omitempty"`
	DurationMs int64     `json:"duration_ms,omitempty"`
}

// SessionStatus 是会话状态机取值。
type SessionStatus string

const (
	SessionConnecting SessionStatus = "connecting"
	SessionActive     SessionStatus = "active"
	SessionClosed     SessionStatus = "closed"
	SessionError      SessionStatus = "error"
)

// SessionInfo 描述一个活动会话（不含任何凭证）。
type SessionInfo struct {
	ID       string `json:"id"`
	HostID   string `json:"host_id"`
	HostName string `json:"host_name"`
	// Kind 是会话类型（ssh | wsl），前端据此区分展示与能力入口。
	Kind       HostKind      `json:"kind,omitempty"`
	Address    string        `json:"address"`
	Username   string        `json:"username"`
	Title      string        `json:"title"`
	Status     SessionStatus `json:"status"`
	Cols       int           `json:"cols"`
	Rows       int           `json:"rows"`
	StartedAt  time.Time     `json:"started_at"`
	EndedAt    time.Time     `json:"ended_at,omitempty"`
	ExitReason string        `json:"exit_reason,omitempty"`
	// JumpHosts 是本次会话经过的跳板机名称（拨号顺序），仅用于界面展示。
	JumpHosts []string `json:"jump_hosts,omitempty"`
	// Transferring 表示当前是否有 lrzsz/trzsz 传输在进行。
	Transferring bool `json:"transferring"`
}

// MaxJumpDepth 是跳板机链路的最大级数（不含目标主机），超过即拒绝连接。
// 深链的失败代价随级数线性放大（每一跳都要拨号+握手），因此设硬上限。
const MaxJumpDepth = 4

// TransferDirection 表示传输方向。
type TransferDirection string

const (
	TransferUpload   TransferDirection = "upload"
	TransferDownload TransferDirection = "download"
)

// TransferStatus 是传输任务状态。
type TransferStatus string

const (
	TransferPending  TransferStatus = "pending"
	TransferRunning  TransferStatus = "running"
	TransferDone     TransferStatus = "done"
	TransferFailed   TransferStatus = "failed"
	TransferCanceled TransferStatus = "canceled"
)

// TransferTask 描述一次 SCP/SFTP 文件传输。
type TransferTask struct {
	ID          string            `json:"id"`
	SessionID   string            `json:"session_id,omitempty"`
	HostID      string            `json:"host_id"`
	Direction   TransferDirection `json:"direction"`
	LocalPath   string            `json:"local_path"`
	RemotePath  string            `json:"remote_path"`
	Name        string            `json:"name"`
	Total       int64             `json:"total"`
	Transferred int64             `json:"transferred"`
	Speed       int64             `json:"speed"`
	Status      TransferStatus    `json:"status"`
	Error       string            `json:"error,omitempty"`
	StartedAt   time.Time         `json:"started_at"`
	FinishedAt  time.Time         `json:"finished_at,omitempty"`
}

// Percent 返回 0-100 的完成百分比。
func (t TransferTask) Percent() float64 {
	if t.Total <= 0 {
		if t.Status == TransferDone {
			return 100
		}
		return 0
	}
	p := float64(t.Transferred) / float64(t.Total) * 100
	if p > 100 {
		p = 100
	}
	return p
}

// RemoteEntry 是远端目录列表项（SFTP 浏览）。
type RemoteEntry struct {
	Name    string    `json:"name"`
	Path    string    `json:"path"`
	IsDir   bool      `json:"is_dir"`
	Size    int64     `json:"size"`
	Mode    string    `json:"mode"`
	ModTime time.Time `json:"mod_time"`
}

// Preferences 是跨会话共享的用户偏好。
type Preferences struct {
	Theme          string        `json:"theme"` // system | light | dark
	FontFamily     string        `json:"font_family"`
	FontSize       int           `json:"font_size"`
	LineHeight     float64       `json:"line_height"`
	CursorStyle    string        `json:"cursor_style"` // block | bar | underline
	Scrollback     int           `json:"scrollback"`
	CopyOnSelect   bool          `json:"copy_on_select"`
	CaptureHistory bool          `json:"capture_history"`
	HostKeyPolicy  HostKeyPolicy `json:"host_key_policy"`
	DownloadDir    string        `json:"download_dir"`
	UploadDir      string        `json:"upload_dir"`
	HistoryLimit   int           `json:"history_limit"`
	ConfirmClose   bool          `json:"confirm_close"`
	// ClickBehavior 决定点击收藏命令是插入还是直接执行。
	ClickBehavior string `json:"click_behavior"` // insert | execute
	Language      string `json:"language"`
}

// DefaultPreferences 返回默认偏好。
func DefaultPreferences() Preferences {
	return Preferences{
		Theme:          "system",
		FontFamily:     "Cascadia Mono, Consolas, Menlo, monospace",
		FontSize:       14,
		LineHeight:     1.2,
		CursorStyle:    "block",
		Scrollback:     5000,
		CopyOnSelect:   false,
		CaptureHistory: true,
		HostKeyPolicy:  HostKeyTOFU,
		HistoryLimit:   5000,
		ConfirmClose:   true,
		ClickBehavior:  "insert",
		Language:       "zh-CN",
	}
}

// Settings 是设置面板一次性读取的聚合视图。
type Settings struct {
	Preferences Preferences `json:"preferences"`
	DataDir     string      `json:"data_dir"`
	Version     string      `json:"version"`
	CipherName  string      `json:"cipher_name"`
	Platform    string      `json:"platform"`
}
