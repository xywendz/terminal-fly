# 本地 WSL 会话支持技术方案

> 状态：**已确认并实施**（2026-12-29 评审通过；D1–D5 决策见 §16；实现与验证记录见 §17）
>
> 关联：`project.md` 第 2 章（需求）、第 6 章（核心流程）、第 12 章（演进方向）
>
> 参照体例：`docs/jump-host-design.md`

---

## 1. 背景与目标

### 1.1 现状

terminal-fly 目前只有一种连接类型：SSH（`domain.Host` 没有类型字段，`OpenSession` 一律走
`acquireClientChain → sshx.Client.NewShell`）。Windows 用户日常还有一半终端工作在本地 WSL 里
（Ubuntu / Debian / openSUSE 等），现在必须另开 Windows Terminal 或 VS Code，与本工具的
主机管理、标签分组、分屏、命令历史、收藏夹、批量执行完全割裂。

本机探测命令（`wsl.exe` / `reg.exe`）在当前沙箱被安全策略拦截，无法在此环境做实机输出采集；
因此下文的可行性结论来自**官方文档 + 仓库现有依赖源码**，并在 §3.2 列出必须在真机补齐的验证清单。

### 1.2 目标

| 编号 | 目标 | 验收要点 |
| --- | --- | --- |
| G1 | 在主机列表里新增「本地 WSL」类型主机 | 可选择发行版、可选用户、可选起始目录；与 SSH 主机共用分组/标签/颜色/备注/搜索/同步 |
| G2 | 双击即开交互式 WSL 终端 | 完整 PTY：颜色、光标、resize、`vim`/`htop`/`tmux`、中文输入、粘贴、鼠标上报 |
| G3 | 复用现有会话能力 | 多标签、分屏、标签分组、连接日志、关闭确认、命令历史、收藏夹、批量执行全部可用 |
| G4 | 自动发现发行版 | 打开新建/编辑对话框即列出本机已安装发行版，标注 WSL 版本与默认发行版；支持刷新 |
| G5 | 失败可诊断 | 未安装 WSL、无发行版、发行版被注销、用户不存在、目录不存在等都有明确文案，不出现乱码或静默退出 |
| G6 | 零新增第三方依赖 | 仅把已在 `go.mod` 中的 `conpty` 从 indirect 提升为直接依赖；UTF-16LE 解码用标准库 `unicode/utf16` |
| G7 | WSL 主机支持文件传输面板 | 经 `wsl.exe` 走 tar 管道：浏览目录、上传/下载（含目录递归）、新建目录、删除、进度与取消，保留 Unix 权限位（D3 确认，本期实现，见 §15） |

### 1.3 非目标（本期不做）

- 「一键导入本机全部 WSL 发行版」快捷入口（D2 确认不做；用户通过新建主机对话框逐个选择发行版）
- WSL 发行版管理（安装、注销、`wsl --terminate`、改默认发行版）
- WSL 容器（`wslc`，2026 年新能力）与 WSLg 图形应用
- Windows 本机 PowerShell / cmd 会话（架构上可复用本次抽象，但不在本期范围）
- WSL 内 `rz`/`sz`（zmodem 经 ConPTY 不可靠，且本地文件本可直接访问）
- WSL 主机作为跳板机、或经跳板机连接 WSL（语义上不成立，保存时校验拒绝）
- 跨设备同步后的发行版自动映射（另一台机器没有同名发行版时，连接失败并提示重新选择）

---

## 2. 方案选型

### 2.1 候选方案

| 方案 | 做法 | 结论 |
| --- | --- | --- |
| **A. ConPTY + `wsl.exe`（选中）** | 用 Windows Pseudo Console 启动 `wsl.exe -d <distro>`，把 ConPTY 的输入输出管道接到前端 xterm.js | **是** |
| B. 普通管道 + `wsl.exe` | `exec.Cmd` 的 Stdin/Stdout 管道直接接 `wsl.exe` | 否 |
| C. WSL 内跑 sshd 再走 SSH | 把 WSL 当一台 SSH 主机 | 否 |
| D. 拉起 Windows Terminal / `wsl.exe` 新窗口 | 只做启动器 | 否 |

**为什么选 A：**

1. **真 PTY 语义**。ConPTY 是 Windows Terminal、VS Code 终端在用的同一套机制：窗口尺寸变化
   经 `ResizePseudoConsole` 传给 `wsl.exe`，WSL 再向 Linux 侧发 `SIGWINCH`，`vim`、`htop`、
   `tmux` 的整屏重绘与鼠标上报才能正确工作。
2. **`wsl.exe` 被当作普通控制台程序**。它检测到控制台（伪控制台也算）后按终端模式运行：
   分配 Linux pty、设置 `TERM`、把 UTF-8 输出直接写到控制台；方案 B 下没有控制台，
   拿不到窗口尺寸变化、`TERM` 与行/信号语义都不可靠，且退出后无法区分「正常结束」与「启动失败」。
3. **不引入外部依赖**。`github.com/UserExistsError/conpty`（v0.1.4，MIT，纯 Go，无 CGO）
   已作为 Wails 的间接依赖存在于 `go.mod` / `go.sum`，本机无需联网拉新包；Windows 构建仍是
   `CGO_ENABLED=0`。
4. **不绕开用户环境**。不要求用户装 sshd、配端口、管密钥；WSL 会话以当前 Windows 用户在
   发行版里的默认用户（或指定用户）运行，与用户在 Windows Terminal 里敲 `wsl` 完全一致。
5. **与现有会话模型同构**。`wslx.Session` 只需要 `Write / Resize / Close` 三个方法，就能塞进
   现有 `sessionEntry`、`session:log`、`terminal:data`、`terminal:state` 这套事件流，
   前端 xterm 侧零改动（只是多一个 `kind` 标记）。

**为什么否掉其它方案：**

- **B（管道）**：无 resize、无 `SIGWINCH`、`TERM` 不可控；ConPTY 本来就能避免这些问题，没有理由退而求其次。
- **C（sshd）**：要求用户在每个发行版里装 `openssh-server`、配端口和密钥，把「本地开箱即用」变成了运维任务；
  而且每个发行版实例都要额外起守护进程，与 WSL 的按需启停模型冲突。
- **D（外部终端）**：终端不在应用内，标签、分屏、历史、收藏全部失效，等于没做集成。

### 2.2 关键机制（已核实）

| 机制 | 结论 | 来源 |
| --- | --- | --- |
| 启动发行版 | `wsl.exe -d <Distro> [-u <User>] [--cd <Dir>]`；不带命令时启动发行版默认 shell（读 `/etc/passwd` 的登录 shell） | Microsoft Learn《Basic commands for WSL》及 `wsl --help` 文档转述 |
| 指定起始目录 | `--cd <Directory>` 设置 Linux 侧工作目录；`wsl ~` 等价于在用户家目录启动 | 同上 |
| 不经默认 shell 执行 | `--exec, -e <CommandLine>`；`--` 原样传递后续命令行（测试连接用 `--exec /bin/true`） | 同上 |
| 枚举发行版 | `wsl.exe --list --quiet` 只输出版本名；`--list --verbose` 含状态与 WSL 版本但带表头且列文本随系统语言变化 | 同上 |
| 输出编码 | `wsl.exe` 自身的管理类输出（列表/错误）为 **UTF-16LE**；发行版内命令经 pty 输出为 **UTF-8** | 已知行为，列入 §3.2 待真机复核 |
| ConPTY Go 封装 | `conpty.Start(cmdline, opts...)`、`Resize(width, height)`、`Read/Write`、`Close`（终止进程）、`Wait(ctx)` 返回退出码；`IsConPtyAvailable()` 判断系统支持；要求 Windows 10 1809+ | pkg.go.dev `UserExistsError/conpty@v0.1.4` |
| 文件互访（后续扩展用） | `\\wsl.localhost\<Distro>\...`（旧式 `\\wsl$\<Distro>\...`）从 Windows 访问 Linux 文件系统 | Microsoft Learn《Working across file systems》 |
| 现有依赖 | `conpty v0.1.4`、`golang.org/x/text v0.42.0` 已在 `go.mod`（indirect）；`golang.org/x/sys` 已直接依赖（含 `windows/registry`） | `go.mod` |

---

## 3. 技术可行性核验

### 3.1 已确认可行

| 维度 | 结论 |
| --- | --- |
| 依赖可用性 | 不需要新增模块；`conpty` 仅 Windows 构建标签，放在 `//go:build windows` 文件里即可，Linux/macOS 的 `go test ./internal/...` 不受影响 |
| 构建链路 | 纯 Go，`CGO_ENABLED=0` 成立；`build/gui.ps1` 无需改动 |
| 与现有事件流兼容 | `wslx.Session` 产出字节流 → 复用现有 12ms/64KB 合批（抽成 `internal/termio`）→ `terminal:data`（base64）→ xterm.js，前端协议不变 |
| 会话抽象 | `app.sessionEntry.sess` 当前是具体类型 `*sshx.Session`，改为 3 方法接口即可同时容纳 SSH 与 WSL，调用点（关闭/写入/resize/列举/退出清理）全部不用改逻辑 |
| 平台隔离 | `internal/wslx` 用 `wslx_windows.go` + `wslx_other.go` 双文件：非 Windows 返回 `ErrUnsupported`，`ListWSLDistros` 返回 `available=false`，macOS 端界面自动隐藏 WSL 选项 |
| 存储与同步 | `Host` 加字段即随 `hosts.json` 与 Gist 载荷自动持久化/同步；`SanitizeForSync` 只清凭证标记，不会丢字段；老数据缺 `kind` 视为 `ssh`，零迁移 |
| 安全面 | 不新增网络监听、不写注册表、不落新凭证；WSL 主机不需要密码/私钥，`secrets.json` 无新增条目 |

### 3.2 待真机验证清单（编码首日先做，结论回填本节）

因本机探测被沙箱拦截，以下 7 项必须先在真实 Windows 10/11 + WSL 环境跑通再进入功能编码：

| # | 验证项 | 方法 | 不通过时的退路 |
| --- | --- | --- | --- |
| V1 | `conpty.Start` 启动 `wsl.exe -d <distro> --cd ~` 能拿到交互 shell，`Ctrl+C`、`vim`、`htop`、中文输入正常 | 30 行 Go 探针程序 | 若 ConPTY 与 `wsl.exe` 有版本兼容问题，检查是否需把 `wsl.exe` 包一层 `cmd /c`；仍不行则回退方案 B + 固定尺寸（体验降级，需重新评审） |
| V2 | `conpty.Resize` 触发 Linux 侧 `SIGWINCH`（`trap 'echo WINCH' WINCH` 或 `stty size` 变化） | 探针内 resize 后读 `stty size` | 记录受影响的 WSL 版本，文档标注最低版本要求 |
| V3 | 发行版 shell 退出后 `Read` 返回错误、`Wait` 返回退出码；`Close` 能可靠终止 `wsl.exe` 且 Linux 侧 shell 随之退出 | 探针 + `ps -ef` 检查残留 | 若 `Close` 后仍有残留，追加 `wsl.exe --terminate <distro>` 仅在无其他会话时执行（需评估误杀风险） |
| V4 | ConPTY 下 `echo $TERM`、`locale` 的实际值；非 UTF-8 locale 时中文是否乱码 | 探针 | 若 `TERM` 缺失，用 `ConPtyEnv` 合并 `WSLENV=TERM/u` + `TERM=<host.TerminalType>`；若 locale 为 C/POSIX，文档提示用户在发行版内配置 `LANG`，或在主机表单增加可选 locale |
| V5 | `wsl.exe --list --quiet` 输出确为 UTF-16LE（含 BOM）、无发行版时的退出码与 stderr 形态 | 探针打印十六进制 | 改用注册表 `HKCU\Software\Microsoft\Windows\CurrentVersion\Lxss` 作为主数据源 |
| V6 | 无控制台的 GUI 进程（`-H windowsgui`）里 `conpty.Start` 与 `exec.Command`（`CREATE_NO_WINDOW`）均不闪黑框 | 编译后的 exe 实跑 | 调整 `SysProcAttr` 标志组合 |
| V7 | 旧版 inbox WSL（未升级 Store 版）是否支持 `--cd`、`-u` | 在旧版环境跑 `wsl --help` | 启动失败时自动去掉 `--cd` 重试一次，并记连接日志 |

> 说明：以上都是**实现细节层面的验证**，任一项不通过都有明确退路，不改变 §4–§8 的总体架构。

---

## 4. 数据模型

### 4.1 `domain.Host` 扩展

```go
// HostKind 描述主机的连接类型。空值等价于 ssh（兼容老数据）。
type HostKind string

const (
    HostKindSSH HostKind = "ssh"
    HostKindWSL HostKind = "wsl"
)

// domain.Host 新增字段
Kind      HostKind `json:"kind,omitempty"`       // 空 = ssh
WSLDistro string   `json:"wsl_distro,omitempty"` // 发行版注册名，如 "Ubuntu-22.04"
WSLUser   string   `json:"wsl_user,omitempty"`   // 空 = 发行版默认用户
WSLDir    string   `json:"wsl_dir,omitempty"`    // 空 = ~；非空须以 "/" 或 "~" 开头
```

辅助方法（`domain` 包，供 app/bridge/前端序列化共用）：

```go
func (h Host) IsWSL() bool          // Kind == "wsl"
func (h Host) EffectiveKind() HostKind // 空 → ssh
```

`AddressString()` 对 WSL 主机返回 `wsl://<distro>`，避免日志/提示里出现 `:22` 这种无意义端口。

**为什么复用 `Host` 而不是另建一张「本地环境」表**：

- 分组、标签、标识色、备注、排序、搜索、最近使用、Gist 同步、删除确认、命令历史的
  `host_id/host_name`、收藏命令的 `host_id` 全部天然复用，不需要第二套 CRUD 与同步逻辑；
- 用户可以在同一列表里把「本机 WSL」和 SSH 主机放在同一个分组（如「开发环境」），
  也可以给 WSL 主机起别名（如「本地 Ubuntu（项目 A）」）；
- 代价只是 `SaveHost` / `TestHost` / `OpenSession` 里多一个按 `Kind` 的分支，以及表单多一个类型切换。

### 4.2 校验与归一化（`app/hosts.go`）

`SaveHost` 按 `Kind` 分流：

| 规则 | SSH 主机（现状不变） | WSL 主机 |
| --- | --- | --- |
| 名称非空 + 全局唯一 | 保持 | 保持 |
| 地址 / 端口 / 用户名 / 认证方式 | 保持 | **忽略并清空**（`Address=""`、`Port=0`、`Username=""`、`AuthMethod=""`、`KeyID=""`、`ProxyCommand=""`、`JumpHostID=""`） |
| `WSLDistro` | 清空 | 必填；1–64 字符，不含控制字符，**不得以 `-` 开头**（防 `wsl.exe` 参数注入） |
| `WSLUser` | 清空 | 可选；`^[A-Za-z_][A-Za-z0-9._-]{0,31}$` |
| `WSLDir` | 清空 | 可选；须以 `/` 或 `~` 开头，不含控制字符与 NUL，长度 ≤ 1024 |
| `TerminalType` | 默认 `xterm-256color` | 同上（作为 WSLENV 注入 TERM 的候选值，见 V4） |
| 跳板机 | 现有校验 | 保存时拒绝：`WSL 主机不支持跳板机`；同时 `validateJumpChain` 拒绝任何以 WSL 主机为跳板的 SSH 主机 |
| 凭证 | 现有逻辑 | 不读写凭证库；若由 SSH 改为 WSL，删除该主机在凭证库里的密码与口令条目，并置 `HasPassword=false`、`KeyHasPassphrase=false` |
| 发行版是否存在 | — | **保存时不强制**（允许先配主机、后装发行版），连接与测试连接时校验并给出明确提示 |

`HostDraft` / `ToHost` 同步增加 `Kind`、`WSLDistro`、`WSLUser`、`WSLDir` 四个字段。
`SaveHost` 在 `Kind` 为空时写入 `ssh` 与否均可，读取侧按 `EffectiveKind()` 兜底。

### 4.3 运行时会话信息

```go
// domain.SessionInfo 新增（仅展示，不落盘）
Kind HostKind `json:"kind,omitempty"` // "ssh" | "wsl"，前端据此隐藏传输/rz 入口
```

WSL 会话的 `SessionInfo` 取值：`Address = "wsl://<distro>"`、`Username = <wsl_user 或 "default">`、
`JumpHosts = nil`、`Transferring = false`。

### 4.4 持久化与同步

- `hosts.json` 新增 `kind / wsl_distro / wsl_user / wsl_dir`，全部 `omitempty`；老文件无这些键 → 视为 SSH，行为不变。
- Gist 同步载荷是 `[]domain.Host`，新字段自动随行；已知限制与跳板机一致：旧版本客户端写回时可能丢弃未知字段（不做版本协商）。
- 同步到另一台电脑后，若那边没有同名发行版：列表正常显示，连接/测试时提示 `发行版「xxx」不存在或未注册，请重新选择`，不影响其它主机。

---

## 5. 发行版发现与探测（`internal/wslx`）

### 5.1 对外 API

```go
// Distro 是一个已注册的 WSL 发行版。
type Distro struct {
    Name      string `json:"name"`      // 注册名，原样用于 wsl.exe -d
    Version   int    `json:"version"`   // 1 | 2；未知为 0
    IsDefault bool   `json:"is_default"`
}

// Status 是一次探测的结果。
type Status struct {
    Available bool     `json:"available"` // wsl.exe 可用且至少有一个发行版
    Reason    string   `json:"reason,omitempty"` // 不可用时的可读原因
    Distros   []Distro `json:"distros"`
}

func Probe() Status                       // 枚举 + 可用性判断（带 3s 总超时）
func DistroExists(name string) (bool, error) // Probe 的轻量封装，供连接前预检
```

非 Windows 平台由 `wslx_other.go` 提供同签名实现：`Probe()` 返回 `Available=false, Reason="当前平台不支持 WSL"`。

### 5.2 探测流程

```
1. 定位 wsl.exe：%SystemRoot%\System32\wsl.exe，不存在则回退 PATH 查找
   └─ 都没有 → Available=false, Reason="未检测到 wsl.exe，请先在 Windows 中安装并启用 WSL"
2. 执行 wsl.exe --list --quiet（HideWindow + CREATE_NO_WINDOW，3s 超时）
   ├─ 退出码 != 0 或输出为空 → 读 stderr（按 UTF-16LE/UTF-8 自动解码）
   │    ├─ 输出为空且 stderr 为空 → Reason="未安装任何 WSL 发行版，请先执行 wsl --install"
   │    └─ 其它 → Reason="WSL 不可用：" + 首行 stderr
   └─ 退出码 == 0 → 按行切分、去 BOM/NUL/空白，得到发行版名列表
3. 尽力补充元数据（失败忽略，不影响列表）：
   - 读注册表 HKCU\Software\Microsoft\Windows\CurrentVersion\Lxss
     · 根值 DefaultDistribution(GUID) 与子键 DistributionName 对照 → IsDefault
     · 子键 Version(DWORD 1/2) → Version
   - 注册表不可读时：Version=0、IsDefault=false
4. 排序：默认发行版在前，其余按名称不区分大小写排序
```

**为什么以 CLI 为主、注册表为辅**：CLI 是微软公开接口，能反映「WSL 实际认可的发行版」；
注册表只用来补齐默认标记与版本号这类「锦上添花」的信息，且读取失败可无感降级。
（若 V5 发现 CLI 输出格式有变，交换主次即可，对外 API 不变。）

### 5.3 文本解码

`wsl.exe` 管理类输出为 UTF-16LE，需要统一的 `decodeWSLText(b []byte) string`：

- 含 BOM `FF FE` → 按 UTF-16LE 解；
- 无 BOM 但 `len(b) >= 2 && b[1] == 0`（ASCII 区出现规律性零字节）→ 按 UTF-16LE 解；
- 否则按 UTF-8 解，非法字节替换为 `\uFFFD`。

使用 `golang.org/x/text/encoding/unicode`（已在 `go.mod`，提升为直接依赖）。

---

## 6. WSL 会话实现（`internal/wslx/session.go`）

### 6.1 对外 API

```go
type SessionOptions struct {
    Distro string
    User   string // 空 = 默认用户
    Dir    string // 空 = "~"
    Term   string // 空 = xterm-256color
    Cols   int
    Rows   int

    OnData func(data []byte)
    OnExit func(reason string)
}

func NewSession(id string, opts SessionOptions) (*Session, error)

func (s *Session) Write(data []byte) error
func (s *Session) Resize(cols, rows int) error
func (s *Session) Close() error
func (s *Session) Size() (cols, rows int)
```

### 6.2 命令行构造

```
"C:\Windows\System32\wsl.exe" -d "<distro>" [-u "<user>"] --cd "<dir 或 ~>"
```

- 参数逐个做 Windows 命令行转义（含空格的参数加双引号，内嵌双引号按 `\"` 规则转义，
  结尾反斜杠加倍），实现 `quoteWinArg(string) string`，单测覆盖。
- 三个用户可控字段在保存时已做字符集校验（§4.2），启动前再校验一次（防 `hosts.json` 被手改或同步带入脏数据）。
- 不带命令 → 启动发行版默认 shell；这样 `zsh`/`fish` 用户的登录 shell 也被尊重。
- 起始目录默认传 `~`：否则 `wsl.exe` 会把应用进程的 Windows 当前目录（通常是安装目录）
  映射成 `/mnt/c/Program Files/...`，体验很差。

### 6.3 数据通路

```
ConPTY 输出 ──► cpty.Read(32KB) ──► termio.Sink（12ms / 64KB 合批）──► OnData ──► 前端 xterm.js
前端输入   ──► OnData 反解 base64 ──► Session.Write ──► cpty.Write ──► Linux pty
窗口尺寸   ──► Session.Resize ──► cpty.Resize(cols, rows) ──► ResizePseudoConsole ──► SIGWINCH
```

与 SSH 会话的差异：

| 项 | SSH 会话 | WSL 会话 |
| --- | --- | --- |
| 底层 | `ssh.Session` + `TrzszFilter` | `conpty.ConPty`（不套 TrzszFilter） |
| 连接复用 | 同主机多标签共享一条 SSH 连接（连接池） | 每个标签一个 `wsl.exe` 进程，**不池化**（无共享对象；WSL2 的发行版实例本身由 WSL 服务复用） |
| 传输 | `rz/sz/trz/tsz` 可用 | 不支持（`UploadToSession` 返回明确错误） |
| 指纹校验 | 有 | 不适用（本机） |
| 退出原因 | `ssh.ExitError` → `退出码 N` | `cpty.Wait` 退出码 → `退出码 N` / `WSL 会话已结束` |

### 6.4 生命周期

```
NewSession:
  cpty, err := conpty.Start(cmdline, conpty.ConPtyDimensions(cols, rows))
     ├─ ErrConPtyUnsupported → CodeInternal "当前 Windows 版本不支持伪终端（需 Windows 10 1809 及以上）"
     └─ 其它错误 → CodeInternal "启动 WSL 失败：..."（带 wsl.exe 路径）
  go readLoop():
     for { n, err := cpty.Read(buf); if n>0 { sink.Write(buf[:n]) }; if err != nil { break } }
     code, _ := cpty.Wait(ctx)     // 退出码；0 → "WSL 会话已结束"，非 0 → "退出码 N"
     sink.Close(); 标记 closed; OnExit(reason)

Write: 加锁检查 closed → cpty.Write(data)
Resize: 加锁检查 closed → cpty.Resize(cols, rows)（cols 作 width、rows 作 height）
Close: 标记 closed → sink.Close() → cpty.Close()（终止 wsl.exe；Linux 侧 pty 主端关闭后 shell 收到 SIGHUP）
```

**细节约束**：

- `OnExit` 恰好回调一次：`readLoop` 结束（正常退出）与 `Close` 都可能触发，用 `sync.Once` 保护；
  `Close` 之后不再向上层发 `OnExit`（与现有 `CloseSession` 语义一致：主动关闭由 app 层发状态）。
- `Close` 幂等，可重复调用。
- `Read` 阻塞在管道上，`cpty.Close()` 会关闭管道句柄使其返回，避免 goroutine 泄漏。
- ConPTY 输出中 LF 会变成 CRLF，xterm.js 正常处理，无需额外转换。

### 6.5 输出合批下沉到 `internal/termio`

`sshx/session.go` 里的 `outputSink`（12ms 窗口 / 64KB 上限 / Close 只停发不关资源）被两种会话共用。
把它移到新包 `internal/termio`（约 80 行，含原单测），`sshx` 与 `wslx` 各自 `termio.NewSink(...)`。
纯搬迁，SSH 行为不变，避免 `wslx` 反向依赖 `sshx`。

---

## 7. 应用层改造（`internal/app`）

### 7.1 会话接口

```go
// terminalSession 是 app 层对「一条交互式终端会话」的最小依赖。
type terminalSession interface {
    Write(data []byte) error
    Resize(cols, rows int) error
    Close() error
}

// fileUploader 是可选能力：仅 SSH 会话实现（rz/sz 上传）。
type fileUploader interface {
    UploadFiles(paths []string) error
}
```

- `sessionEntry.sess` 由 `*sshx.Session` 改为 `terminalSession`；`sshx.Session` 现有方法签名已满足。
- `UploadToSession`：`sess.(fileUploader)` 成功则调用，否则返回
  `CodeInvalid`：`当前会话不支持 rz/sz 传输（WSL 会话请直接在终端内使用 cp 或 /mnt/c 访问 Windows 文件）`。
- `WriteSession / ResizeSession / CloseSession / closeSessionsOfHost / App.Close / ListSessions` 逻辑不变。

### 7.2 `OpenSession` 分支

```
OpenSession(req)
 ├─ GetHost / Load prefs / 生成 id 与 logID / log("开始连接 …")
 ├─ if host.IsWSL() → openWSLSession(host, req, id, logID, log, start)
 │    1. 预检：wslx.DistroExists(host.WSLDistro)
 │         └─ 不存在 → log(error) + 返回 CodeNotFound "发行版「xxx」不存在或未注册，请在主机设置中重新选择"
 │    2. log("info", "正在启动 WSL 发行版 <distro>（用户 <user|默认>，目录 <dir|~>）")
 │    3. 构造 SessionInfo{Kind: wsl, Address: "wsl://"+distro, Username: user|"default", …}
 │    4. 先注册占位 entry（与 SSH 相同的原因：Shell 可能立刻退出），release = nil
 │    5. log("info", "正在分配伪终端（term=…, cols×rows）")
 │    6. wslx.NewSession(id, …)
 │         ├─ 失败 → 删 entry、log(error)、返回错误
 │         └─ 成功 → entry.sess = sess；若 entry 已被 OnExit 移除 → 返回
 │                   CodeNetwork "WSL 会话在启动后立即结束，请检查发行版与用户配置"
 │    7. touchHost / log(success, "连接完成，终端已就绪（总耗时 N ms）") / emit terminal:state
 └─ 否则：保持现有 SSH 链路（acquireClientChain → NewShell）
```

> 说明：`wsl.exe` 的启动是异步的——`conpty.Start` 成功只代表进程已创建，发行版冷启动
> （WSL2 需拉起轻量 VM）可能耗时数秒，期间 `terminal:data` 会先收到 wsl.exe 的启动提示或空输出。
> 连接日志里「正在启动 WSL 发行版」与「连接完成」两条足以让用户知道在等什么。
> 若 V1 发现 `conpty.Start` 在发行版不存在时也会立即成功，则把「预检发行版」提升为强依赖（本来就是强依赖，仅当 `Probe` 失败时降级放行）。

### 7.3 `TestHost` 分支

```
if host.IsWSL() {
    wslx.DistroExists(distro) 失败 → {OK:false, Message:"发行版「xxx」不存在或未注册"}
    wslx.Test(distro, user, dir, 30s)   // exec: wsl.exe -d <distro> [-u user] --cd <dir> --exec /bin/true
      · 超时 30s（WSL2 冷启动可能 5–15s）
      · 退出码 0 → {OK:true, Message:"连接成功", ServerVersion:"WSL 2 · Ubuntu-22.04"}
      · 非 0 → {OK:false, Message: 解码后的 stderr 首行，兜底 "WSL 启动失败（退出码 N）"}
}
```

`TestHostResult.ServerVersion` 复用现有字段展示「WSL 版本 · 发行版名」，前端「测试连接」的展示无需改结构。

### 7.4 能力分流与守卫

传输类入口按 `host.IsWSL()` 分流到 §15 的 `wslx` 文件后端，其余 SSH-only 入口用
`requireSSH(host domain.Host) error`（`CodeInvalid`：`该操作仅支持 SSH 主机`）拦截：

| 入口 | 行为 |
| --- | --- |
| `Upload` / `Download` / `ListRemote` / `RemoteMkdir` / `RemoteRemove` / `RemoteHome` | WSL 主机走 `wslx` tar 管道后端（§15）；SSH 主机保持原 SFTP 逻辑。`acquireForTransfer` 仅服务 SSH 分支，WSL 分支在进入前已分流 |
| `RunScpCommand` | WSL 主机地址为空，不会匹配 `user@host` 语法；若解析结果命中 WSL 主机则拒绝：`scp 命令不支持 WSL 主机，请在传输面板中操作` |
| `CopyPublicKeyToHost` | 拒绝，文案：`WSL 主机不需要下发公钥` |
| `dialHost* / authMaterials / resolveChain / validateJumpChain` | 防御性拒绝，避免绕过上层守卫把 WSL 主机当 SSH 拨号 |
| `UploadToSession`（rz/sz） | WSL 会话不实现 `fileUploader`，返回 `当前会话不支持 rz/sz 传输（WSL 会话请使用传输面板，或直接在终端内使用 cp）` |

### 7.5 新增桥接方法

```go
// bridge/hosts.go
func (b *Bridge) WSLStatus() app.WSLStatus // 透传 wslx.Probe()；非 Windows 返回 available=false
```

前端 `api/client.ts` 增加 `wslStatus()`；`App` 层不缓存探测结果（一次约 100–300ms，只在打开对话框/点刷新时调用）。

---

## 8. 前端改造（`frontend/src`）

| 文件 | 变更 |
| --- | --- |
| `api/types.ts` | `Host`/`HostDraft` 增加 `kind?: "ssh" \| "wsl"`、`wsl_distro?`、`wsl_user?`、`wsl_dir?`；`SessionInfo` 增加 `kind?`；新增 `WSLDistro`、`WSLStatus` 类型 |
| `api/client.ts` | 新增 `wslStatus(): Promise<WSLStatus>` → `call("WSLStatus")` |
| `components/HostDialog.vue` | 顶部新增「连接类型」分段控件：`SSH 主机` / `本地 WSL`（非 Windows 平台或 `available=false` 时隐藏 WSL 项并显示原因）。选 WSL 时：隐藏地址/端口/用户名/认证/密钥/跳板/ProxyCommand 区域；显示**发行版下拉**（默认发行版带「默认」标记，右侧刷新按钮，无发行版时给出安装提示）、**用户**（可选，占位「留空使用发行版默认用户」）、**起始目录**（可选，占位 `~`）、名称（新建时随发行版自动填入，可改）；分组/标签/颜色/备注保留。编辑已有 WSL 主机时若其发行版已不在列表中，下拉保留该项并标「不可用」。保存前校验与后端一致（发行版必填、用户/目录格式） |
| `components/ui/HostRow.vue` | WSL 主机：副标题显示 `<distro>`（有用户时 `user@<distro>`），名称后加 `WSL` 小徽标（与跳板链接图标同位置逻辑，二者互斥）；tooltip 显示 `WSL · <distro> · 用户 <user|默认> · 目录 <dir|~>` |
| `stores/workspace.ts` | ① `openSession` 占位 `SessionInfo` 增加 `kind` 与 WSL 的 `address/username` 展示值；② 搜索 haystack 加入 `wsl_distro`、`wsl_user`；③ 复制 Draft 的辅助函数（分组拖拽等）补齐 `kind / wsl_distro / wsl_user / wsl_dir`，避免移动分组把 WSL 配置清空（同跳板机那次修复的坑） |
| `components/Sidebar.vue` | 无需结构改动；搜索过滤走 `workspace.ts`。（D2 确认不做「一键导入全部发行版」入口） |
| `App.vue` | ① 快速连接面板（`Ctrl+K`）副标题按 `kind` 显示；② 传输视图/分栏对 WSL 会话照常可用（后端走 §15 tar 管道）；③ 终端面板的拖拽上传（rz）在 WSL 会话上禁用，依赖后端 `UploadToSession` 的明确报错 |
| `components/TransferPanel.vue` | 浏览/上传/下载/新建目录/删除对 WSL 会话直接可用（会话驱动，无需过滤）；仅 `scp` 命令输入框在 WSL 目标下禁用并提示「WSL 主机请直接使用上方文件列表上传/下载」；`runtime/sessionCwd.ts` 的 `ensureSessionCwd` 走 `RemoteHome`，自动兼容 |
| `components/HostDialog.vue`（删除确认/校验） | WSL 主机不显示密码/口令输入框；从 SSH 切到 WSL 保存后，后端已清凭证，前端表单同步清空密码状态 |

界面不做 WSL 专用拓扑图或发行版管理页，控制改动面。

---

## 9. 错误处理

| 场景 | 错误码 | 文案 |
| --- | --- | --- |
| 非 Windows 平台调用 WSL 能力 | `invalid_argument` | `当前平台不支持 WSL` |
| 未找到 `wsl.exe` | `not_found` | `未检测到 wsl.exe，请先在 Windows 中安装并启用 WSL` |
| WSL 未启用/无发行版 | `not_found` | `未安装任何 WSL 发行版，请先执行 wsl --install` |
| 发行版不存在/已注销 | `not_found` | `发行版「xxx」不存在或未注册，请在主机设置中重新选择` |
| 用户不存在 | `invalid_argument` | `WSL 用户「xxx」不存在：<wsl.exe 首行错误>`（由 wsl.exe 报错映射，见下） |
| 起始目录不存在 | `invalid_argument` | `起始目录「/xxx」不存在或不可访问：<wsl.exe 首行错误>` |
| ConPTY 不可用 | `internal_error` | `当前 Windows 版本不支持伪终端（需 Windows 10 1809 及以上）` |
| `conpty.Start` 失败 | `internal_error` | `启动 WSL 失败：<系统错误>` |
| 会话启动后立即结束 | `network` | `WSL 会话在启动后立即结束，请检查发行版与用户配置` |
| 对 WSL 会话调 `UploadToSession` | `invalid_argument` | `当前会话不支持 rz/sz 传输（WSL 会话请使用传输面板，或直接在终端内使用 cp）` |
| 对 WSL 主机下发公钥 / 走 scp 命令 | `invalid_argument` | `WSL 主机不需要下发公钥` / `scp 命令不支持 WSL 主机，请在传输面板中操作` |
| WSL 文件面板：路径非法（相对路径/含 `..`/控制字符） | `invalid_argument` | `路径必须是绝对路径且不能包含 ..` |
| WSL 文件面板：读取目录/解包/打包失败 | `not_found` / `network` | `读取目录失败：<wsl.exe 首行>` 等，按场景取前缀 |
| WSL 上传目标是目录且未勾选递归 | `invalid_argument` | `目标是目录，请勾选“包含子目录”`（与 SFTP 一致） |
| WSL 下载目录且未勾选递归 | `invalid_argument` | `远端是目录，请勾选“包含子目录”`（与 SFTP 一致） |
| 删除非空目录 | `network` | `删除失败：<stderr 首行>`（rmdir 与 rm 均失败） |
| 保存时 WSL 字段非法 | `invalid_argument` | `发行版名称不能为空/非法`、`用户名格式不正确`、`起始目录须以 / 或 ~ 开头` |
| 把 WSL 主机设为跳板 / 给 WSL 配跳板 | `invalid_argument` | `WSL 主机不支持跳板机` |

**wsl.exe 错误文本映射**：`wsl.exe` 的报错是自然语言且随系统语言变化，不按文案关键字做分支，
统一走「`decodeWSLText` 后取首行，拼到固定前缀后面」；能结构化判断的只有退出码与「发行版是否在 Probe 列表里」。

---

## 10. 安全设计

| 关注点 | 处理 |
| --- | --- |
| 命令注入 | 三个用户可控字段（发行版/用户/目录）保存时字符集校验 + 启动前二次校验；命令行参数逐个做 Windows 引号转义；发行版/用户不得以 `-` 开头，目录必须以 `/` 或 `~` 开头 |
| 凭证 | WSL 主机不存任何密码/私钥；从 SSH 改为 WSL 时清理该主机凭证条目；终端内 `sudo` 由 Linux 自行处理，应用不接触密码 |
| 环境变量 | 默认继承当前进程环境；`wsl.exe` 只按 `WSLENV` 白名单向 Linux 透传，Windows 侧密钥类变量不会进入发行版。若 V4 需要注入 `TERM`，只追加 `TERM/u` 一项，且保留用户原有 `WSLENV` 内容 |
| 子进程窗口 | 探测/测试命令一律 `HideWindow + CREATE_NO_WINDOW`；GUI 进程不闪控制台窗口 |
| 权限边界 | 不写注册表、不调用 `--terminate`、不修改发行版配置；`CloseSession` 只结束自己启动的 `wsl.exe` 进程 |
| 同步数据 | 同步只传 `kind/wsl_*` 配置文本，不涉及本机路径（`WSLDir` 是 Linux 路径，无 Windows 用户名泄露风险；`WSLUser` 为 Linux 用户名） |
| 日志脱敏 | 连接日志只打印发行版名、用户、目录与耗时，不含环境变量与进程句柄 |

---

## 11. 兼容性与平台差异

| 场景 | 影响 |
| --- | --- |
| 老 `hosts.json` / 老 Gist 快照 | 无 `kind` → 按 `ssh` 处理，零迁移 |
| 旧版本客户端读取含 WSL 主机的数据 | 未知字段可能被丢弃（与跳板机字段同样的已知限制）；最坏退化成「无地址的 SSH 主机」，连接时报地址为空 |
| macOS / Linux 构建 | `wslx_other.go` 提供同签名桩；界面隐藏 WSL 选项；`go test ./internal/...`、`go vet` 不受影响 |
| Windows 10 1809 以下 | ConPTY 不可用 → 启动时返回明确错误；README 本就要求 WebView2（Win10 多数已满足 1809+） |
| WSL 1 与 WSL 2 | 均通过 `wsl.exe` 启动，行为一致；WSL 2 冷启动更慢，测试连接超时放宽到 30s |
| 无 `--cd` 的旧版 inbox WSL | 见 V7：启动失败时去掉 `--cd` 重试一次并记日志（起始目录退化为 `/mnt/<盘符>` 当前目录） |
| SSH 会话 | 仅 `sessionEntry.sess` 类型由具体类型改为接口、`outputSink` 搬家，行为与事件格式完全不变 |

---

## 12. 测试计划

### 12.1 单元测试（Go，跨平台可跑）

| 文件 | 覆盖 |
| --- | --- |
| `internal/wslx/args_test.go` | `buildLaunchArgs` / `buildExecArgs` / `buildCommandLine`：无用户/有用户、无目录/有目录、含空格与引号的发行版名、结尾反斜杠；`quoteWinArg` 边界；`ValidateLaunch` / `ValidateRemotePath` 拒绝 `-` 开头、控制字符、`..`、相对路径 |
| `internal/wslx/decode_test.go` | `decodeWSLText`：UTF-16LE 带 BOM / 无 BOM / UTF-8 / 非法字节 / 奇数长度；`firstLine` |
| `internal/wslx/parse_test.go` | `parseDistroNames`：空输出、BOM、`\r\n`、尾随空行、乱序；`parseFindOutput` / `parseLsOutput` / `sortEntries` |
| `internal/wslx/tarstream_test.go` | `WriteTar` / `UnpackTar` 往返、路径穿越防护、符号链接 best-effort |
| `internal/termio/sink_test.go` | 原 `outputSink` 测试迁入：12ms 合批、64KB 立即投递、Close 后不再投递 |
| `internal/app/wsl_host_test.go` | `SaveHost` 校验矩阵：发行版必填/非法字符、用户格式、目录前缀、SSH↔WSL 切换字段清空与凭证清理、WSL 不能作跳板/配跳板；`TestHost`、`OpenSession` 分支、`requireSSH` 守卫 |

### 12.2 集成测试（仅 Windows + 已装 WSL 环境，`//go:build windows`）

| 用例 | 断言 |
| --- | --- |
| `wslx.Test` 对真实发行版 | 返回 nil，耗时记录 |
| 起一个真实 `wslx.Session`，执行 `echo $((1+1))` 后 `exit` | 输出含 `2`，`OnExit` 收到 `WSL 会话已结束`，`Wait` 退出码 0 |
| `exit 3` | `OnExit` 收到 `退出码 3` |
| 启动后 `Resize(120, 40)` 再执行 `stty size` | 输出 `40 120` |
| 发行版名不存在 | `NewSession` 或 `OnExit` 快速返回可读错误，不挂起 |
| 并发两个 Session | 互不干扰，各自独立退出 |

### 12.3 手工验收（真实环境）

1. 未装 WSL 的 Windows：打开新建主机 → WSL 项隐藏/禁用并显示原因；后端 `WSLStatus` 返回 `available=false`；
2. 有 2 个发行版的 Windows：下拉列出并标注默认；保存后侧边栏显示 WSL 徽标与发行版名；
3. 双击连接：出现连接日志（启动 → 分配伪终端 → 就绪），进入 shell；`vim`、`htop`、`tmux`、`Ctrl+C`、方向键、中文输入、粘贴、选中即复制均正常；
4. 拖拽窗口改变大小 / 分屏 / 关闭分屏：`stty size` 与 `vim` 重绘跟随变化；
5. 同一发行版开 3 个标签：3 个独立 shell，互不影响；关闭标签后 `ps -ef` 无残留 `wsl.exe`；
6. 命令历史、收藏夹插入/执行、批量执行对 WSL 会话生效；
7. 删除/修改正在使用的 WSL 主机 → 会话按现有逻辑关闭或保持；
8. 测试连接：存在/不存在发行版、不存在用户、不存在目录三种文案；
9. 传输面板对 WSL 主机可用（tar 管道浏览/上传/下载/新建目录/删除，含进度与取消），`scp` 命令框禁用并提示「WSL 主机请直接使用上方文件列表上传/下载」；
10. 与 GitHub 同步后，另一台机器上 WSL 主机可见；有同名发行版可连，无则提示重新选择。

### 12.4 前端

`npm run typecheck` + 手工走查：类型切换表单显隐、发行版下拉刷新、默认标记、不可用项保留、徽标 tooltip、搜索命中发行版名、分组拖拽后配置不丢、快速连接面板显示。

---

## 13. 任务拆解（已确认，按序执行）

| # | 阶段 | 主要文件 | 产出 |
| --- | --- | --- | --- |
| 0 | 真机探针验证 | 临时探针（验证后删除） | §3.2 七项结论回填本文件；若环境不允许，转为 §12.2 Windows 集成测试用例，随编码交付 |
| 1 | 领域与校验 | `domain/entity.go`、`app/hosts.go`、`app/wsl.go`、`app/wsl_*_test.go` | `Kind/wsl_*` 字段、`SaveHost` 分流、`TestHost` 分支、`WSLStatus`、`requireSSH` 守卫 + 单测 |
| 2 | 基础设施 | `internal/wslx/{probe,session,fs,exec,decode}.go`、`wslx_other.go`、`internal/termio/sink.go`、`sshx/session.go` 改引用 | 探测、ConPTY 会话、tar 管道文件后端、文本解码、合批下沉 + 单测（含 Windows 集成测试） |
| 3 | 应用层编排 | `app/app.go`、`app/sessions.go`、`app/transfer.go`、`app/keys.go` | `terminalSession` 接口、`OpenSession` 分支、`UploadToSession` 能力判定、传输按 `kind` 分流到 SFTP / wslx、公钥/拨号/跳板守卫 |
| 4 | 桥接 | `bridge/hosts.go` | `WSLStatus()` |
| 5 | 前端 | `api/types.ts`、`api/client.ts`、`HostDialog.vue`、`HostRow.vue`、`workspace.ts`、`App.vue`、`TransferPanel.vue` | 类型切换表单、发行版下拉（含刷新）、徽标、搜索、占位信息、scp 输入禁用 |
| 6 | 文档与验收 | `README.md`、`project.md`、本文件 | 特性说明、限制、字段表、本文件状态与验收记录 |

依赖顺序：0 → 1 → 2 → 3 → 4 → 5 → 6（1 与 2 可并行，2 的探测/文件后端不依赖 1）。

规模预估（行数量级，不含测试）：`wslx` 约 800 行（会话 200 + 文件 400 + 探测/解码/执行 200）、`termio` 约 80 行、app 约 260 行、前端约 260 行、bridge 约 10 行。

---

## 14. 风险与备选

| 风险 | 影响 | 应对 |
| --- | --- | --- |
| ConPTY 与特定 WSL 版本配合异常（V1/V2） | 终端不可用或 resize 失效 | 第 0 步先验证；失败先试 `cmd /c` 包装，再不行退回管道方案并重新评审（会失去 resize 与信号语义） |
| `wsl.exe` 列表/错误输出编码或格式变化（V5） | 发现功能失效 | 解码函数兼容 UTF-16LE/UTF-8；主数据源可切换为注册表 `Lxss` |
| 旧版 inbox WSL 不支持 `--cd`（V7） | 起始目录不生效 | 失败重试不带 `--cd`，日志标注降级 |
| ConPTY 下 `TERM`/locale 不理想（V4） | 颜色或中文异常 | `WSLENV=TERM/u` 注入；locale 交给用户在发行版内配置并在 FAQ 说明 |
| WSL2 冷启动慢 | 首次连接等待数秒，用户以为卡住 | 连接日志分阶段提示；测试连接超时 30s；不做额外重试避免重复拉起 |
| `Close` 后 Linux 侧残留后台进程 | 资源占用 | 关闭 pty 主端会让前台进程组收到 SIGHUP；验收第 5 项检查；必要时文档说明 `nohup` 类进程属正常行为 |
| 用户把 WSL 主机同步到没有该发行版的机器 | 连接失败 | 明确文案提示重新选择发行版，不自动改配置 |
| 未来 WSL 引入新容器类型（`wslc`） | 概念混淆 | 本期只面向「发行版」；`wslc` 是容器，不是 `wsl -d` 的发行版，不在范围 |

### 备选方案（若 ConPTY 路线被否决）

退回方案 B（`exec.Cmd` + 管道）：实现量更小（约省 1/3 的 `wslx` 代码），但窗口 resize 不可用、
`TERM`/`SIGWINCH` 语义不完整，全屏 TUI 体验明显下降；且仍需 `wsl.exe` 启动参数与发现逻辑。
**仅在 V1/V2 确认 ConPTY 不可用时考虑。**

---

## 15. WSL 文件面板（本期实现：tar 管道，D3 确认）

`app/transfer.go` 的六个传输入口按 `host.IsWSL()` 分流到 `wslx` 文件后端，`RemoteEntry` /
`TransferTask` / 传输面板 UI 与事件流完全复用，不新增数据结构。

### 15.1 操作映射

| app 入口 | wslx 函数 | Linux 侧命令（均经 `wsl.exe -d <distro> [-u <user>] --exec`，不经过默认 shell） |
| --- | --- | --- |
| `ListRemote` | `ListDir(distro, user, path)` | `find <dir> -mindepth 1 -maxdepth 1 -printf '%y\0%m\0%s\0%T@\0%f\0'`；busybox 环境回退 `ls -1Ap <dir>` |
| `RemoteHome` | `Home(distro, user)` | `--cd ~ --exec /bin/pwd` |
| `RemoteMkdir` | `Mkdir(distro, user, path)` | `/bin/mkdir -p <path>` |
| `RemoteRemove` | `Remove(distro, user, path)` | 先 `/bin/rmdir <path>`；失败再 `/bin/rm -f <path>`（非空目录两步都失败 → 报错，保持 SFTP 的「仅空目录可删」语义） |
| `Upload` | `Upload(distro, user, local, target, opts)` | Go `archive/tar` 打包 → `tar -xf - -C <remoteDir>`；改名场景解包后再 `mv` |
| `Download` | `Download(distro, user, remote, local, opts)` | `tar -cf - -C <parent> <base>` → Go `archive/tar` 解包到本地 |
| `TestHost` | `Test(distro, user, dir, timeout)` | `--cd <dir 或 ~> --exec /bin/true` |

**为什么用 `--exec` 且不拼 `sh -c`**：用户可控数据（路径、目录名）只作为独立 argv 传给具体可执行文件，
不经过 shell 解析，既避免注入也避免「Windows 命令行 → wsl.exe → Linux shell」两层引号转义出错。
路径统一校验为绝对 Linux 路径（`/` 开头、无 NUL/控制字符、`Clean` 后不变），相对路径与 `..` 在进入 `wslx` 前拒绝。

### 15.2 目录列表

- GNU `find -printf` 输出 NUL 分隔的 5 元组：`类型(y) \0 八进制权限 \0 大小 \0 mtime(epoch.frac) \0 文件名 \0`。
  - `IsDir = (类型 == 'd')`；权限位转 `fs.FileMode` 后取 `.String()`（如 `drwxr-xr-x`），目录补 `fs.ModeDir`、符号链接补 `fs.ModeSymlink`；
  - `%T@` 解析为 `time.Time`；文件名可含空格/换行，NUL 分隔不受影响。
- `find` 退出码非 0（busybox 无 `-printf`）时回退 `ls -1Ap <dir>`：按行取名，以 `/` 结尾判目录，
  `Size=0`、`Mode=""`、`ModTime` 零值；列表仍可导航、可上传下载，只是大小/时间列缺失。
- 排序：目录在前，名称不区分大小写（与 SFTP 列表一致）。
- 空路径 → 先 `Home` 再列目录。

### 15.3 上传

```
本地文件/目录 ──► archive/tar ──► wsl.exe stdin ──► tar -xf - -C <remoteDir>
```

- 单文件一个条目；目录递归打包（`Recursive=false` 返回 `目标是目录，请勾选"包含子目录"`，与 SFTP 一致），
  同时写入目录条目以保留空目录；符号链接按链接本身打包。
- 权限位统一写 `0644`（文件）/ `0755`（目录），mtime 取本地值；不猜测可执行位。
- 解包前先 `mkdir -p <remoteDir>`；`RemoteFile`（改名）场景：解包到 `remoteDir` 后 `mv <remoteDir>/<base> <RemoteFile>`。
- 进度：`Total` = 本地扫描出的总字节数；`Transferred` = 写入 tar 流的字节数（含少量 tar 头开销，百分比在 100 处截断）。
- 取消：终止 `wsl.exe` 并关闭管道；已解包的部分保留（与 SFTP「已传输部分保留」一致）。

### 15.4 下载

```
tar -cf - -C <parent> <base> ──► stdout ──► archive/tar ──► 本地目录
```

- 类型判定：先列 `<parent>` 找到目标项（复用 `ListDir`）。目录且 `Recursive=false` → 返回
  `远端是目录，请勾选"包含子目录"`；不存在 → `not_found`。
- 进度：单文件 `Total` 取列表里的 size；目录 `Total=0`（不预扫描，UI 展示已传输字节与速度，结束后置 100%）。
- 解包：拒绝绝对路径、`..` 与盘符，`filepath.Clean` 后校验仍在目标目录内；目录与常规文件正常落盘；
  符号链接条目尝试 `os.Symlink`，无权限（Windows 默认未开开发者模式）时跳过、不中断任务。
- 取消：终止 `wsl.exe`；已下载的部分保留。

### 15.5 子进程与错误处理

- 所有 `wslx` 子进程：`exec.CommandContext` + `HideWindow + CREATE_NO_WINDOW`；普通操作超时 30s
  （WSL2 冷启动可能 5–15s），传输不设总超时、由用户取消或进程退出结束。
- 非 0 退出码：`decodeWSLText(stderr)` 取首行拼到固定前缀（如 `读取目录失败：<首行>`），
  错误码按场景映射 `not_found` / `network` / `invalid_argument`；能结构化判断的只有退出码与「路径是否为绝对路径」。
- 传输取消沿用 `domain.CodeCanceled`，与 SSH 传输走同一套 `runTransfer` 状态机。

### 15.6 为什么不用 UNC 直拷

| 方案 | 优点 | 缺点 |
| --- | --- | --- |
| UNC 直拷（`\\wsl.localhost\<distro>\...`） | 实现直观、可浏览 | 不保留 Unix 权限位（脚本丢 `+x`）、符号链接/特殊文件处理差、9P 大量小文件慢、依赖 `wsl.localhost` 可用性 |
| **tar 管道（采用）** | 保留权限/符号链接/时间戳；WSL1/WSL2 一致；不依赖 UNC；GNU/busybox 的 `tar` 均支持 `-xf - -C` / `-cf - -C` | 依赖发行版自带 `tar`（绝大多数默认安装）；busybox 的 `find` 缺 `-printf` 时列表降级为仅名称 |

---

## 16. 决策记录（2026-12-29 已确认）

| 编号 | 决策 | 结论 |
| --- | --- | --- |
| D1 | WSL 主机放在现有主机列表，用 `kind` 区分 | **确认**：复用 Host 列表 |
| D2 | 是否提供「一键导入本机全部 WSL 发行版」 | **确认：不做**；在新建主机对话框中逐个选择发行版 |
| D3 | WSL 主机的文件传输面板 | **确认：本期用 tar 管道实现**（§15），不做 UNC 直拷、不延后 |
| D4 | 起始目录默认值 | **确认**：默认 `~` |
| D5 | 发行版列表提供「刷新」按钮 | **确认**：提供 |

实施顺序见 §13，验收以 §12 为准。

---

## 17. 实现与验证记录

### 17.1 实际落点

| 层 | 文件 | 说明 |
| --- | --- | --- |
| 领域 | `internal/domain/entity.go` | `HostKind`、`Host.Kind/WSLDistro/WSLUser/WSLDir`、`SessionInfo.Kind`；空 `kind` 默认 SSH |
| 基础设施 | `internal/termio/sink.go` | 从 `sshx.outputSink` 下沉，SSH 与 WSL 共用 12ms / 64KB 合批 |
| 基础设施 | `internal/wslx/` | `wslx.go` `validate.go` `args.go` `decode.go` `parse.go` `tarstream.go` `progress.go`（跨平台）+ `exec_windows.go` `probe_windows.go` `session_windows.go` `fs_windows.go`（Windows）+ `wslx_other.go`（非 Windows stub） |
| 应用 | `internal/app/app.go` `sessions.go` `hosts.go` `wsl.go` `jump.go` `keys.go` `transfer.go` | `terminalSession` / `fileUploader` 接口、按 `kind` 分流；WSL 显式配跳板报 `invalid_argument`，SSH→WSL 切换则清理旧跳板与凭证 |
| 桥接 | `internal/bridge/hosts.go` | `WSLStatus()` |
| 前端 | `api/types.ts` `api/client.ts` `HostDialog.vue` `ui/HostRow.vue` `stores/workspace.ts` `App.vue` `TransferPanel.vue` | 类型切换/发行版下拉与刷新、WSL 徽标与 tooltip、搜索索引、占位会话信息、transfer scp 禁用与 tar 提示 |

### 17.2 本地验证结果

- `go build ./...`、`GOOS=linux GOARCH=amd64 go build ./...`、`go vet ./internal/...`、`go test ./internal/...` 均通过。
- `cd frontend && npm run typecheck && npm run build` 均通过。
- Windows 集成测试 `internal/wslx/fs_windows_test.go` 在本沙箱因 `wsl.exe` 被安全策略拦截而自动跳过；V1–V7 真机探针与 §12.3 手工验收仍需在允许运行 `wsl.exe` 的 Windows 机器上执行。

### 17.3 与前文的小偏差

- UTF-16LE 解码改用标准库 `unicode/utf16`，因此 `golang.org/x/text` 未提升为直接依赖，仅提升 `github.com/UserExistsError/conpty v0.1.4`。
- 前端当前没有「拖文件到终端」入口，`UploadToSession` 对 WSL 返回明确错误作为后端兜底；rz/sz 仅在面板提示中区分 WSL。
