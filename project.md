# terminal-fly 架构与业务设计

> 轻量级 SSH 桌面客户端 · Go + Wails v3 + Vue 3
>
> 本文档记录系统的分层结构、领域模型、关键流程与技术决策，是后续维护与扩展的
> 主要依据。面向使用者的说明见 `README.md`。

---

## 1. 项目定位

`terminal-fly` 是一个面向日常运维的 SSH 桌面客户端。它不追求做成"全家桶"，
而是把高频动作做顺手：

| 诉求 | 设计回应 |
| --- | --- |
| 主机多、密码记不住 | 主机配置与凭证分离存储，密码/私钥走系统级加密 |
| 密钥散落在磁盘各处 | 内置密钥管理：生成、导入、导出、指纹、passphrase |
| 命令记不住 | 自动记录命令历史 + 带目录分类的命令收藏夹 |
| 传文件要开另一个工具 | 内置 SCP/SFTP 传输面板，终端内直接支持 `rz`/`sz` |
| 升级要手动下载 | GitHub Release 自动更新（含 SHA256 校验） |

**明确的非目标**：不做 Web 端、不做 CLI 子命令、不做会话录制、
不做端口转发与隧道管理。这些留作演进方向（见第 12 节）。

参考实现：同目录下的 `db-fly` 项目（Wails v3 + Vue 3 的多数据库客户端）。
本项目沿用其"分层 + 门面 + 凭证分离"的骨架，但业务内核完全不同。

---

## 2. 需求拆解

### 2.1 功能需求

| 编号 | 需求 | 验收要点 |
| --- | --- | --- |
| F1 | 密码与密钥管理 | 密码加密存储；密钥可生成/导入/导出；passphrase 支持；主机引用密钥 |
| F2 | 命令历史 | 终端内执行过的命令自动入库；可搜索、可重放、可删除、可清空；有数量上限 |
| F3 | 命令收藏夹 | 支持多级目录分类；命令可增删改；点击插入或直接执行；记录使用次数 |
| F4 | SCP 与 lrzsz | 可视化远端文件浏览与上传下载；支持 `scp` 风格命令；终端内 `rz`/`sz` 直接可用 |
| F5 | GitHub 自动更新 | 启动检查 + 周期检查 + 手动检查；校验和验证；自动替换并重启 |
| F6 | 终端分屏 | 左右 / 上下分屏，最多 4 个；分屏间切换焦点；分隔条可拖拽；关分屏不关会话 |
| F7 | 跳板机穿透 | 选择已保存主机作为跳板；支持多级；逐跳指纹校验；传输/命令/测试连接一并穿透 |
| F8 | Windows 本地 WSL | 在主机列表中选择已安装发行版，经 ConPTY 打开交互式终端；复用分屏/历史/收藏/批量/文件面板；详细设计见 `docs/wsl-design.md` |

### 2.2 非功能需求

- **安全**：密码与私钥不得以明文落盘；主机指纹变化必须阻断连接；WSL 用户可控字段只作为独立 argv 传入，不拼 shell 命令。
- **可靠**：高频写入（历史）不得影响配置读写；文件损坏不得拖垮全部数据。
- **性能**：终端输入输出要有"跟手"的延迟感；`cat` 大文件不得卡死界面。
- **可维护**：业务内核与界面解耦，核心解析逻辑可单元测试。

---

## 3. 总体架构

### 3.1 分层

```
┌──────────────────────────────────────────────────────────────┐
│  frontend/  Vue 3 + Pinia + xterm.js                         │
│  只通过 Call.ByName 调用桥接方法，通过事件订阅接收推送          │
└───────────────────────────┬──────────────────────────────────┘
                            │ JSON（方法调用 / 事件）
┌───────────────────────────▼──────────────────────────────────┐
│  internal/bridge   门面层                                     │
│  参数校验、base64 编解码、错误码包装（"[code] message"）        │
└───────────────────────────┬──────────────────────────────────┘
┌───────────────────────────▼──────────────────────────────────┐
│  internal/app      应用服务层（用例编排）                      │
│  主机 / 密钥 / 收藏 / 历史 / 会话池 / 传输 / 设置               │
└──────┬──────────────────────────────────┬────────────────────┘
       │                                  │
┌──────▼───────────────┐        ┌─────────▼────────────────────┐
│ internal/sshx        │        │ internal/wslx (仅 Windows)    │
│ SSH 基础设施          │        │ 发行版探测 · ConPTY 会话      │
│ 拨号·会话·传输·密钥    │        │ tar 管道文件操作              │
└──────┬───────────────┘        └─────────┬────────────────────┘
       │        两者共用                   │
       └────────────┬─────────────────────┘
                    ▼
        internal/termio（12ms / 64KB 输出合批）

┌──────────────────────────────────────────────────────────────┐
│ internal/platform/*  jsonfile / store / credential            │
│ 原子写 / 仓储 / 加密（与 sshx、wslx 平级）                     │
└───────────────────────────┬──────────────────────────────────┘
       │                                  │
┌──────▼──────────────────────────────────▼────────────────────┐
│  internal/domain    实体 + 错误码（仅依赖标准库）               │
└──────────────────────────────────────────────────────────────┘

        cmd/terminal-fly-gui   Wails 入口（窗口/托盘/更新装配）
        internal/selfupdate    GitHub Release 更新配置
```

**依赖方向单一**：`cmd → bridge → app → (sshx, wslx, termio, platform) → domain`。
`domain` 不依赖任何外部库，因此可以被任意层引用而不会形成环。

### 3.2 目录结构

```
terminal-fly/
├── cmd/terminal-fly-gui/      Wails 入口（main.go 仅 Windows，stub.go 兜底）
├── internal/
│   ├── domain/                实体、错误码、默认偏好
│   ├── app/                   应用服务（用例）
│   ├── bridge/                前端 JSON 门面 + Wails 服务注册
│   ├── sshx/                  SSH 拨号、PTY 会话、SFTP 传输、密钥、scp 解析
│   ├── wslx/                  Windows 本地 WSL：探测、ConPTY 会话、tar 管道文件操作
│   ├── termio/                SSH 与 WSL 共用的终端输出合批
│   ├── platform/
│   │   ├── jsonfile/          原子 JSON 读写原语
│   │   ├── store/             各数据文件的仓储
│   │   └── credential/        DPAPI / AES-GCM 凭证库
│   └── selfupdate/            Wails 更新器配置 + GitHub 资产传输优化
├── frontend/                  Vue 3 前端
├── build/                     构建脚本与 Windows 资源
├── .github/workflows/         测试 + 构建 + 发布
├── project.md                 本文档
└── README.md
```

---

## 4. 领域模型

### 4.1 实体关系

```
Host ────引用───► KeyMeta
 │                  │
 │                  └─ 私钥本体 → 凭证库（key/<id>/private）
 ├─ 密码/passphrase → 凭证库（host/<id>/password, host/<id>/passphrase）
 │
 └─ 运行时产生 ──► SessionInfo（不落盘）
                     │
                     ├─► HistoryEntry（落盘，可追溯主机）
                     └─► TransferTask（内存保留最近 200 条）

Folder ──ParentID──► Folder（自引用，构成目录树）
   ▲
   └── Command.FolderID（目录删除时命令回到根）
```

### 4.2 关键实体字段说明

**Host**（主机）

| 字段 | 说明 |
| --- | --- |
| `ID` | 内部主键，`host_xxxxxxxx` |
| `Name` | 显示名，全局唯一（保证 `scp` 命令与快速连接无歧义） |
| `Group` | 分组名，界面按此聚合 |
| `Kind` | `""`（兼容旧数据，等同 `ssh`）或 `wsl`；会话表 `SessionInfo.Kind` 同义 |
| `WSLDistro` / `WSLUser` / `WSLDir` | 仅 `Kind=wsl` 有效：发行版名、可选用户、可选起始目录（空等同 `~`）；WSL 主机清空 SSH 专属字段且不保存凭证，`AddressString()` 返回 `wsl://<distro>` |
| `AuthMethod` | `password` / `key` / `agent` / `keyboard-interactive` |
| `KeyID` | 引用密钥元数据 |
| `HasPassword` | 仅表示"凭证库里是否存了密码"，密码本身不在本结构 |
| `ProxyCommand` | 支持 `%h`/`%p` 占位符的本地代理命令；与 `JumpHostID` 互斥 |
| `JumpHostID` | 前置跳板机（另一台已保存主机的 ID），空表示直连；多级跳靠链式引用 |
| `LastUsedAt` | 最近连接时间，用于界面排序提示 |

**KeyMeta**（密钥元数据）

只存公钥、指纹、算法与"是否加密"，私钥与 passphrase 在凭证库。
这样即使 `keys.json` 被读取，也无法直接用于登录。

**Command / Folder**（收藏）

目录通过 `ParentID` 组成任意深度树；`Sort` 保留同级顺序。
删除目录采用"递归删除目录 + 命令回到未分类"策略，避免误删长期积累的命令。

**HistoryEntry**（历史）

`Source` 区分来源（`terminal` 自动捕获 / `manual` 手动添加 / `favorite` 收藏执行），
`HostID` + `HostName` 冗余保存，主机删除后历史仍可读。

### 4.3 状态机

**会话（SessionInfo.Status）**

```
connecting ──► active ──► closed
     │            │
     └────────────┴──────► error（连接/建链失败，不落库）
```

- `connecting`：已占位注册，Shell 尚未就绪（此阶段不接受输入）。
- `active`：可读写、可 resize。
- `closed`：远端退出或被手动断开；标签页保留内容供回看，用户手动关闭。

**传输（TransferTask.Status）**

```
pending ──► running ──┬──► done
                      ├──► failed
                      └──► canceled
```

---

## 5. 数据存储设计

### 5.1 文件布局

数据目录默认 `~/.terminal-fly`，可用环境变量 `TERMINAL_FLY_HOME` 覆盖。

| 文件 | 内容 | 写入频率 |
| --- | --- | --- |
| `config.json` | 用户偏好 | 低（改设置时） |
| `hosts.json` | 主机列表 | 低 |
| `groups.json` | 分组名（含尚无主机的空分组） | 低 |
| `keys.json` | 密钥元数据 | 低 |
| `favorites.json` | 目录树 + 收藏命令 | 中 |
| `history.json` | 命令历史 | **高** |
| `known_hosts.json` | 主机指纹（TOFU） | 低 |
| `secrets.json` | 加密凭证 | 低 |
| `credential.salt` | 非 Windows 的 KDF 盐值 | 一次 |
| `credential.key` | 非 Windows 生效的 AES 密钥（首次成功解密后落盘） | 一次 |
| `sync_state.json` | 同步状态、Gist ID、ETag、基准哈希、限流恢复时间、删除标记、凭证同步开关 | 低 |
| `sync_base.json` | 三方合并基准快照（含凭证密文） | 低 |

**为什么拆这么多文件**：历史是最高频写入源。若与主机配置同文件，每敲一条命令都要
重写全部连接信息，既慢又容易在异常退出时把配置写坏。拆开后，任一文件损坏也只
影响对应功能。

**原子写**：`jsonfile.Write` 先写临时文件、`Sync`、再 `Rename` 覆盖。
Windows 上 `Rename` 覆盖是原子操作，可避免断电产生半个 JSON。

### 5.2 凭证加密

```
                 ┌──────────── Windows ────────────┐
明文 ──加密──►   │ DPAPI (CryptProtectData)        │  密文绑定当前系统用户
                 └─────────────────────────────────┘
                 ┌──────────── 其他平台 ───────────┐
明文 ──加密──►   │ AES-256-GCM，密钥 = KDF(secret) │  首次来自 MASTER_KEY
                 └─────────────────────────────────┘  或本机派生值；成功后
                                                      写入 credential.key
```

- Windows 使用纯 `syscall` 调用 `crypt32.dll`，**不需要 CGO**，与 `CGO_ENABLED=0`
  的构建方式兼容。
- 非 Windows 使用 AES-256-GCM；`secrets.json` 记录加密实现名，实现不匹配时直接
  报错而不是返回乱码。密钥第一次成功解密后写入 `credential.key`（0600），
  后续启动不再依赖主机名/HOME/USER/环境变量；老密文会先尝试用历史派生值解开，
  成功后透明迁移。密文存在但盐值丢失时直接报错，不允许静默换盐。
- 空密码不进入加密流程（DPAPI 拒绝空输入），以空串标记。

### 5.3 凭证键名约定

```
host/<hostID>/password      主机密码
host/<hostID>/passphrase    主机级私钥 passphrase（优先级高于密钥级）
key/<keyID>/private         私钥本体（OpenSSH/PEM 文本）
key/<keyID>/passphrase      密钥级 passphrase
```

约定集中在 `credential` 包中，避免各处硬编码字符串导致清理不干净
（删除主机时按 `host/<id>/` 前缀批量删除）。

### 5.4 凭证同步（可选）

默认同步载荷只含元数据；用户可在设置页设置「同步口令」并打开两个开关，把主机密码
或密钥私钥/passphrase 纳入同步。约定：

- 口令存本机凭证库 `sync/passphrase`，**不上传**；明文凭证先经
  PBKDF2-SHA256（210000 轮）+ AES-256-GCM 加密（`internal/platform/secretbox`），
  密文以 `SyncPayload.Secrets` 进入同一个 Gist 文件。
- 每台设备各自决定开关：关闭只停止本机上传，不删除远端已有密文。
- 明文未变时复用同一份密文（缓存 + 明文哈希），避免随机 nonce 让每轮同步都误判
  "本地有改动"；收到远端密文后若合并结果与之相同，也直接沿用，不重复加密。
- 每条凭证带 `UpdatedAt`；空值 + 时间戳表示"已清除"，使删除密码也能跨设备传播。
  合并规则在 `domain.MergeSecrets`：新者胜，同时间非空优先，90 天前的清除标记丢弃。
- 口令错误时标记 `SecretsLocked` 并原样保留远端密文，界面提示重新输入口令；
  不会用空串覆盖 Gist 里的加密凭证。
- 命令历史、已知主机指纹、偏好设置永不进入同步载荷。

### 5.5 同步调度与配额保护

- **触发时机**：启动时检查一次（延迟 3 秒，等前端订阅 `sync:state`），此后只由
  本地同步数据改动触发；没有固定周期轮询，空闲时不消耗 GitHub 配额。远端改动
  在下一次启动或本地改动时由三方合并带回，急需拉取时用设置页「立即同步」。
- **变更指纹**：主机、分组、收藏、密钥、删除标记的写入统一经过 `App.saveHosts`
  等包装方法；保存后计算同步载荷哈希并与上次指纹比较，只有真的变了才排队同步。
  偏好、历史等本机数据的写入不经过这些入口，不会触发网络请求。远端数据落盘期间
  置 `applying` 标志，避免合并流程自己再触发一轮同步。
- **前台 / 后台锁**：用户手动同步（`SyncNow`）等待工作锁，不丢请求；后台触发
  （`tick`）用 `TryLock`，已有同步在跑时直接合并到下一次。启动检查用 `run`
  等待锁，保证「改完立刻退出」的改动不被丢掉。
- **条件读取**：本地相对基准没变化时，用 `If-None-Match` 读 Gist；命中 304 直接
  返回，GitHub 不计入速率限制。写入前的 ETag 校验同样走条件 GET，PATCH 永远
  不带条件请求头（GitHub 对不安全方法会返回 400）。
- **限流退避**：403/429 且响应头表明配额用尽或次限流时，解析恢复时间存入
  `SyncState.RateLimitedUntil` 并推送到前端状态；窗口内所有同步请求直接跳过，
  限流不计入失败次数，成功同步后清零。
- **删除传播**：删除主机 / 分组 / 目录 / 收藏 / 密钥时写入 `SyncTombstone`
  （保留 90 天），随载荷一起同步，避免另一台设备把已删除记录重新合并回来。

---

## 6. 核心流程

### 6.1 连接建立

```
用户双击主机
  │
  ├─ app.GetHost → 校验存在
  ├─ acquireClient(host)
  │    ├─ 连接池命中且 keepalive 存活 → 引用 +1，复用
  │    └─ 未命中 → dialHost()
  │         ├─ prefs 载入 → 同步主机指纹策略
  │         ├─ authMaterials() → 密码 / 私钥 / agent / keyboard-interactive
  │         ├─ sshx.Dial()：TCP（或 ProxyCommand）→ 握手 → 认证
  │         │    └─ HostKeyVerifier 校验指纹（TOFU / strict / insecure）
  │         └─ 启动 30s keepalive
  ├─ 注册会话占位条目（防止 Shell 秒退导致引用泄漏）
  ├─ client.NewShell()：RequestPty → 建立 trzsz 过滤器 → Shell()
  ├─ 回填 sess，标记 active，emit terminal:state
  └─ touchHost() 更新最近使用时间
```

**连接池**：同一主机的多个标签页、传输任务共享一条 SSH 连接（SSH 本身支持多
channel 复用）。引用计数归零才真正关闭，既省去重复认证（尤其是有 2FA 的场景），
也避免服务端因连接数超限拒绝。

**连接日志标签页**：点击连接后前端立即创建一个"连接日志"占位标签页
（`frontend/src/runtime/connectLog.ts`），后端在拨号 / 认证 / 建 Shell 各阶段通过
`session:log` 事件逐步上报。事件用前端生成的 `log_id` 关联（会话 ID 要等建链完成
才产生），成功后占位页替换为真实终端、日志迁到会话 ID 名下；失败则保留日志并
提供"重试 / 关闭"。注意：SSH 另开 exec 通道拿不到交互式 shell 的上下文，
日志只覆盖连接过程，不包含会话建立后的终端输出。

### 6.2 跳板机穿透（ProxyJump）

**为什么不用 ProxyCommand**：它把连接交给本机命令，跳板凭证要在命令里另写一遍、绕开
凭证库；host key 校验结果回不到应用；界面上也看不出"这台机器经哪台跳板"。跳板机改成
配置化后，每台主机只需选另一台**已保存主机**作为前置跳板。

**模型是链式的**：`Host.JumpHostID` 只记录"我的上一跳是谁"，多级跳由链式引用自然表达。
拨号顺序由反向回溯得出：

```
目标 T 的 JumpHostID = A，A 的 JumpHostID = B
→ 解析结果 [B, A, T]，即 本机 → B → A → T
```

**传输层是原生 direct-tcpip 通道**，不依赖外部程序：

```
第 1 跳 B：net.DialTimeout("tcp", B.addr)   ──► SSH 握手/认证 ──► Client(B)
第 2 跳 A：Client(B).DialTCP(A.addr)        ──► SSH 握手/认证 ──► Client(A)
第 3 跳 T：Client(A).DialTCP(T.addr)        ──► SSH 握手/认证 ──► Client(T)
```

通道里传的是裸 TCP 字节流，第二次握手在"本机 ↔ 目标"之间完成。因此**跳板机看不到目标
主机的密码、私钥与终端内容**，也不需要在跳板机上落文件或装工具。

三个实现要点：

1. **逐跳独立**：每跳的凭证、指纹校验、keepalive 都取自该跳自己的主机配置；跳板机的
   指纹单独记在 `known_hosts.json` 里，任一跳变化都独立阻断。
2. **逐跳池化**：`clients` 仍以 host ID 为键，每跳各占一个条目。同一跳板被 3 台目标
   共用时只有 1 条跳板连接、3 条通道；目标连接已在池中时走快路径，不再给跳板加引用。
3. **逆序释放**：获取顺序 `[B, A, T]`，释放顺序 `[T, A, B]`；任一跳失败立即回滚前序引用。

**校验规则**：自引用、跳板机不存在、链路成环、超过 `MaxJumpDepth`（4 级）、与
`ProxyCommand` 并存。保存时校验一次，连接时再校验一次——后者防手工改 `hosts.json`
或同步从别的设备带回坏数据。

**超时**：单跳 20s，整链 60s 总预算并逐跳递减。5 段链路若每跳各等 20s，用户会以为卡死。

**日志**逐跳上报，失败时明确指出第几跳、哪台机器：

```
info    跳板链路：本机 → bastion → 内网DB
info    第 1/2 跳：连接跳板 bastion (root@10.0.0.1:22)
info    第 2/2 跳：连接目标 10.0.0.9:22
```

**自动生效**：SFTP 传输、目录浏览、`scp` 命令、下发公钥、测试连接都经由 `acquireClient`，
所以一次改造全部获得穿透能力，不需要逐个改调用点。

**已知限制**：跳板机只允许交互式 OTP 时无法完成认证（`keyboard-interactive` 仍用保存的
密码应答首轮提示）；跳板机 sshd 设置 `AllowTcpForwarding no` 时链路不可用，报错文案会
直接指向该配置；跳板机重启会断开所有经它的目标连接。

### 6.3 终端数据通路

```
远端 stdout ──► TrzszFilter ──► outputSink ──► base64 ──► 事件 terminal:data
                                    ▲                         │
                                    │ 合批 12ms / 64KB         ▼
                                                          前端终端总线
                                                               │
                                                    xterm.write(Uint8Array)

键盘输入 ──► xterm.onData ──► base64 ──► WriteSession ──► io.Pipe ──► TrzszFilter ──► 远端 stdin
```

三个关键设计：

1. **插入 TrzszFilter**：它扫描字节流，识别到 `rz`/`sz`/`trz`/`tsz` 的协议握手
   就接管文件内容，其余字节原样透传。终端组件完全不需要感知 zmodem 的存在。
2. **输出合批**：SSH 单次读可能只有几十字节，逐块走 IPC 会让渲染抖动。
   `outputSink` 以 12ms 为窗口合并，超过 64KB 立即发送，兼顾延迟与吞吐。
3. **base64 而非字符串**：终端输出可能是任意字节（GBK 文件名、跨块的多字节
   UTF-8 序列、二进制控制序列）。JSON 字符串会把非法 UTF-8 替换成 U+FFFD，
   直接损坏数据；base64 + `Uint8Array` 则由 xterm 的解码器自行处理跨块序列。

**前端缓冲**：连接建立瞬间远端就会吐 banner 和提示符，而终端组件要等会话信息
返回后才订阅。`terminalBus` 为尚无订阅者的会话暂存最多 256KB 输出，订阅时回放，
避免出现"连上了但终端是空白的"。

### 6.4 命令历史捕获

客户端无法直接知道远端执行了什么，因此在**本地输入流**上做行缓冲：

```
字符流 ──► CommandTracker
             ├─ 可打印字符 → 追加缓冲
             ├─ Backspace  → 删除末字符
             ├─ Ctrl+U     → 清空缓冲
             ├─ Ctrl+C     → 丢弃当前行
             ├─ Enter      → 提交（若本行可信）
             └─ 转义序列/Tab/Ctrl 组合键 → 标记"不可信"并清空缓冲
```

**为什么"不可信"就放弃记录**：用户按上方向键召回历史命令时，本地缓冲里只有
新敲的字符，不等于真实命令行。宁可少记，也不能写入一条错误命令误导用户。

去重：同一会话、同一命令、1.5 秒内重复上报直接丢弃——终端的 CR/LF 有时会被
上报两次，用户真正连续执行同一命令通常间隔更久。

**已知盲区与处理**：

- 用 Tab 补全、上方向键、Ctrl+R 搜索或粘贴输入的命令行会被标记为"不可信"而放弃。
  例如 `less /var/lo<Tab>` 看上去就是"less 没被记录"。这是有意的取舍：
  本地缓冲无法知道补全/召回后真实的命令行，写错的代价高于漏记。
  要 100% 覆盖需要远端 shell 集成（`PROMPT_COMMAND` 上报），属于后续演进方向。
- `less` / `vim` / `top` 等全屏程序占用终端期间，用户敲的键是给程序的，不是 shell 命令。
  `AltScreenDetector` 在**输出字节流**里识别 `ESC[?1049h` / `ESC[?1049l`
  （兼容 `?47`、`?1047`，且支持跨 chunk 截断），进入时 `suspend()`、退出时 `resume()`。
  否则 `q`、`/` 等残留按键会拼到下一条 shell 命令前面。
- 后端只记录"用户按回车提交的命令行"，不记录全屏程序内部的按键，
  也不记录命令的执行结果/退出码（`HistoryEntry` 里预留了字段但未填充）。

### 6.5 收藏夹

- 目录树由 `Folder.ParentID` 自引用构成，前端递归渲染（支持两级以上）。
- 同一目录内命令名唯一；跨目录可重名。
- 点击行为由设置决定：`insert`（插入不执行，适合需要改参数的命令）或
  `execute`（直接执行，适合 `df -h` 这类固定命令）。
- 每次执行 `TouchCommand` 累加使用次数，列表按使用频率排序。

### 6.6 文件传输（SCP / SFTP）

**协议选择**：`scp` 自 OpenSSH 9.0 起默认走 SFTP 协议。本项目直接实现 SFTP，
理由：正确处理大文件、符号链接、权限位，无需自己实现旧的 scp 协议状态机，
且能顺带提供远端目录浏览能力。

**两种入口**

1. **可视化面板**：远端目录浏览 → 勾选 → 上传/下载，逐文件生成任务卡片，
   显示进度、速度、剩余量，可单独取消。
2. **scp 命令**：解析 `scp [-r] [-P 端口] src dest`，按 `user@host` 匹配已保存
   的主机后执行同一套传输逻辑。

```
scp -r ./dist root@10.0.0.5:/var/www
        │              │
        │              └─ SplitRemoteSpec → Remote{Host, User, Port}
        └─ 本地路径（Windows 盘符 C:\ 不会被误判为远端）
```

**改名语义**：`scp a.txt host:/tmp/b.txt` 中远端路径不是目录时，按目标文件名
处理而不是把它当成目录名（会先 `stat` 探测一次）。下载方向同理。

**目录默认值**：打开传输面板（整页或下半框）时，选中连接后不再固定落在 home，
而是进入该连接的**当前远端目录**。交互式 shell 的 cwd 无法通过新开 exec 通道取到
（`pwd` 只会得到 home），因此前端在终端数据流上做 best-effort 跟踪：
shell 提示里的 OSC 7（`ESC]7;file://...`）优先，本地输入的 `cd` / `cd -` 次之，
两者都没有时用 `RemoteHome` 作为基线，并补放基线就绪前的 `cd`。传输面板浏览目录
时也会回写该目录，方便下次打开接着上次的位置。

**WSL 文件面板（仅 Windows）**：WSL 主机不走 SFTP，而是复用同一套传输任务/进度/取消机制，
由 `internal/wslx` 经 `wsl.exe --exec` 直接调用具体 Linux 二进制：

- 上传：Go 侧打 tar 流 → `tar -xf - -C <dir>`；下载：`tar -cf - -C <parent> <base>` → Go 侧解包
- 目录列表：GNU `find -printf`（名称/类型/大小/权限/mtime，NUL 分隔），busybox 环境降级为 `ls -1Ap`
- 保留 Unix 权限位与符号链接，比 UNC（`\\wsl$\`）直拷更完整；`scp` 命令与 `rz`/`sz` 对 WSL 不可用
- 所有用户可控值经严格校验后作为独立 argv 传入，不拼 shell 命令；解包拒绝路径穿越

**传输实现要点**

- 目录传输先扫描统计总字节数，再逐文件复制，进度条才有正确的分母。
- 每 120ms 上报一次进度（`reporter`），避免高频事件压垮前端。
- 取消通过关闭的 channel 传递，在每次 Read 前检查，已传输部分保留。
- 传输复用会话连接；没有活动会话时临时拨号，任务结束后关闭。

**lrzsz**：`rz`/`sz` 由 trzsz 过滤器处理。下载目录来自设置项（配置后 `sz` 直接
落盘不弹窗），上传通过系统文件对话框选择。传输过程中终端会显示进度条，同时
前端标签页显示"传输中"状态。

### 6.7 自动更新

```
启动 10s 后 ──► 检查 ──┬─ 无新版本 → 静默结束
                       └─ 有新版本 → 打开 Wails 内置更新窗口
之后每 6 小时重复          （下载进度 / 校验结果 / 重启并应用）

设置页"检查更新" ──► 立即检查，无论是否有新版本都显示窗口
```

- 版本号由 `git describe --tags` 经 `-ldflags` 注入。
  `v1.2.3-4-gdeadbee` 会被规整为 `1.2.3+4.gdeadbee`（build metadata），
  否则 SemVer 会认为它比 `v1.2.3` 更旧。
- 发布产物：
  - `terminal-fly-gui-windows-amd64.zip`：Windows 更新载荷，内含根目录 exe。
  - `terminal-fly-gui-darwin-universal.zip`（或单架构 `arm64`/`amd64`）：macOS 更新载荷，内含顶层 `terminal-fly.app`。
  - 各平台安装包（exe / dmg）与 `checksums.txt`。
  资产匹配器只认 zip，避免把安装包当成待替换的可执行文件；macOS 优先同架构
  zip，找不到时回退到 universal zip。
- **网络优化**：`githubAssetTransport` 拦截 `github.com/.../releases/download/...`
  请求，改用 `api.github.com/repos/.../releases/assets/{id}` 下载。部分网络能访问
  API 却访问不了下载域名，这一层把"检查得到但下不动"变成可用。校验和与字节
  完全一致，不影响安全性。
- **快速检查**：`fastProvider` 先用一次不跟随跳转的 `/releases/latest` 请求读最新
  tag；若 SemVer 判定已是最新，直接返回，不再调 API、也不下载 `checksums.txt`。
  有新版本时由它把 release 的 tag、资产名、大小和 SHA256 摘要传给下载层。
- **断点续传缓存**：缓存键由 `API base + tag + 资产名 + 大小 + SHA256 摘要` 组成，
  meta 文件记录 ETag / Last-Modified / Size / Digest / 更新时间（TTL 7 天），
  通过临时文件 + 原子重命名写入；`Init` 时清理过期 meta、孤儿 `.part` 与中断的
  `.tmp`。读取时校验摘要格式与大小一致性，任何不匹配都退回全量下载，最终仍以
  Wails 的 SHA256 校验为准。

### 6.8 单实例与托盘菜单

```
托盘右键 ──┬─ 显示主窗口 / 隐藏窗口
           ├─ 设置 ──► 显示主窗口并发 `terminal-fly:open-settings` 事件打开设置对话框
           ├─ 检查更新 ──► 与设置页同一个入口（updatesReady 未就绪则弹提示）
           ├─ 关于 terminal-fly ──► 系统原生对话框：版本 + 说明 + 仓库
           └─ 退出 terminal-fly
```

- 托盘图标 tooltip 显示"terminal-fly · 轻量 SSH 终端"：Windows 托盘区没有
  常驻文字，鼠标悬停时才提示项目名称，便于多应用区分。

**单实例**（`internal/platform/singleinstance`，仅 Windows 生效）：

```
启动 ──► updater.HandleHelperMode()   // 更新 helper 子进程在此就地消化
     ──► CreateMutexW("terminal-fly-single-instance")
           ├─ 拿到锁 ──► 正常启动，进程退出时内核自动释放
           └─ ERROR_ALREADY_EXISTS ──► MessageBox 提示
                                       + FindWindow(标题) 置前已有窗口
                                       + 本进程直接退出
```

- 用命名互斥体而不是锁文件：进程被强杀、蓝屏都不会留下需要人工清理的僵尸锁。
- 名字不带 `Global\` 前缀，落在当前登录会话的命名空间——多用户同时登录各能开一个。
- 判定必须直接读 `CreateMutexW` 的 `GetLastError`：`x/sys/windows.CreateMutex`
  在"互斥体已存在"时返回的是有效句柄 + `nil` error，用它判断会静默失效。
- **顺序很关键**：`updater.HandleHelperMode()` 必须排在单实例检查之前。更新器是
  把本 exe 以 helper 模式重新拉起来做二进制替换的，那时父进程还活着，先做单实例
  检查会把 helper 当成"重复启动"踢掉，更新随之失败。

### 6.9 Windows 本地 WSL 会话

`OpenSession` 按 `Host.EffectiveKind()` 分流：SSH 走 `acquireClientChain → sshx.Client.NewShell`，
WSL 走 `openWSLSession → wslx.NewSession`。两者统一实现 `terminalSession` 接口
（`Write` / `Resize` / `Close`），因此会话池、连接日志、命令历史、批量执行等上层逻辑无需分支。

```
发行版发现：wsl.exe --list --quiet（UTF-16LE/UTF-8 解码）
            + 注册表 HKCU\...\Lxss 补版本与默认发行版
启动会话：  wsl.exe -d <distro> [-u <user>] --cd <dir>
            └─ conpty.Start（ConPTY，真实 PTY 语义：resize / SIGWINCH / 全屏 TUI）
                 └─ termio.Sink（12ms / 64KB 合批）→ terminal:data(base64)
```

- `rz`/`sz` 由 sshx 的 `TrzszFilter` 提供，WSL 会话不实现 `fileUploader`，
  `UploadToSession` 对 WSL 返回明确错误；文件传输统一用 §6.6 的 tar 管道面板。
- WSL 主机不能配跳板、也不能当跳板机；不支持下发公钥。
- 非 Windows 平台由 `wslx_other.go` 同签名桩返回 `ErrUnsupported`，保证跨平台构建与测试。
- 完整可行性论证、错误映射、安全设计与真机验收清单见 `docs/wsl-design.md`。

---

## 7. 接口设计

### 7.1 桥接方法（前端 → 后端）

方法 ID 规则：`github.com/xywendz/terminal-fly/internal/bridge.Bridge.<Method>`。

| 分组 | 方法 |
| --- | --- |
| 元信息 | `Info` `Ping` `WSLStatus` |
| 主机 | `ListHosts` `GetHost` `SaveHost` `DeleteHost` `TestHost` `Groups` `CreateGroup` `RenameGroup` `DeleteGroup` |
| 密钥 | `ListKeys` `GenerateKey` `ImportKey` `RenameKey` `KeyHosts` `DeleteKey(id, force)` `ExportKey` `CopyPublicKeyToHost` |
| 收藏 | `ListFavorites` `SaveCommand` `DeleteCommand` `TouchCommand` `MoveCommand` `CreateFolder` `RenameFolder` `DeleteFolder` |
| 历史 | `ListHistory` `RecordCommand` `DeleteHistory` `ClearHistory` `GetHistoryStats` |
| 会话 | `OpenSession` `CloseSession` `WriteSession` `ResizeSession` `ListSessions` `UploadToSession` |
| 传输 | `Upload` `Download` `CancelTransfer` `ListTransfers` `ClearFinishedTransfers` `ListRemote` `RemoteHome` `RemoteMkdir` `RemoteRemove` `RunScpCommand` |
| 设置 | `GetSettings` `SavePreferences` `KnownHosts` `ForgetHostKey` |
| 同步 | `SyncStatus` `SyncLoginStart` `SyncLoginPoll` `SyncLoginCancel` `SyncLogout` `SyncNow` `SyncSetGistID` `SyncSetPassword` `SyncSetOptions` `SyncNotifyActive` |

**错误约定**：Go 侧把业务错误包装成 `"[code] message"` 文本，前端
`toAppError()` 还原为 `{code, message}`。这样在 Wails 只能 reject 字符串的限制下
仍能按错误码分支（例如 `host_key_changed` 时引导用户去设置页清除指纹）。

错误码：`invalid_argument` `not_found` `conflict` `auth_failed` `host_key_changed`
`network` `forbidden` `internal` `canceled`。

### 7.2 事件（后端 → 前端）

| 事件 | 载荷 | 说明 |
| --- | --- | --- |
| `terminal:data` | `{session_id, data(base64)}` | 终端输出 |
| `terminal:state` | `SessionInfo` | 状态变更（含断开原因） |
| `session:log` | `{log_id, session_id, time, level, message}` | 连接过程日志（拨号/认证/Shell） |
| `transfer:state` | `{session_id, transferring}` | lrzsz 传输开关 |
| `transfer:task` | `TransferTask` | 传输进度快照 |
| `hostkey:event` | `HostKeyEvent` | 首次信任 / 指纹变化 |
| `app:notify` | `{level, message}` | 后端主动提示 |

反向事件：前端发 `terminal-fly:check-updates` 触发一次可见的更新检查。

### 7.3 主机保存的凭证语义

`SaveHost` 的入参中密码/口令使用**三态指针**：

| 值 | 含义 |
| --- | --- |
| `null` | 保持不变（编辑时用户没动密码框） |
| `""` | 清除已保存的凭证 |
| 非空 | 写入/覆盖 |

避免"编辑主机时密码框为空就把密码删了"这类经典问题。

### 7.4 提交类型与实体分离（Draft / Input）

前端**不直接复用 `domain` 实体作为入参**，而是各自有一套只含可编辑字段的提交类型：

| 实体 | 提交类型 | 位置 |
| --- | --- | --- |
| `domain.Host` | `app.HostDraft`（+ `app.HostInput` 包装凭证） | `internal/app/hosts.go` |
| `domain.Command` | `app.CommandInput` | `internal/app/favorites.go` |
| `domain.KeyMeta` | `app.KeyInput` | `internal/app/keys.go` |

提交类型刻意**不包含**时间戳（`CreatedAt`/`UpdatedAt`/`LastUsedAt`）、`UsageCount` 以及凭证状态位（`HasPassword`/`KeyHasPassphrase`）：

- 这些字段由服务端维护，客户端无权也不应该传；保存时从既有记录继承，新建时由服务端生成。
- 技术上更关键：`time.Time` 字段会走 Wails 的 JSON 解码器。新建记录时前端手里没有时间戳，只能传 `""`，解码器会报
  `could not parse argument #0: parsing time "" as "2006-01-02T15:04:05Z07:00": cannot parse "" as "2006"`，
  整个调用在进入业务代码前就失败了。

`internal/app/draft_test.go` 用反射守住这条约束：`HostDraft`/`CommandInput`/`KeyInput` 一旦出现 `time.Time` 字段，测试立刻失败。

---

## 8. 前端设计

### 8.1 组件树

```
App.vue                         布局、全局事件、快捷键、对话框编排
├── Sidebar.vue                 主机分组列表、搜索、底部导航
├── TerminalTabs.vue            区域标签栏 + 分屏布局（分隔条 / 空区域）
│   └── TerminalPane.vue        xterm 实例（每会话一个，display:none 保活）
├── FavoritesPanel.vue          目录树 + 命令列表
├── HistoryPanel.vue            按日期分组的命令历史
├── TransferPanel.vue           远端浏览 + scp 命令 + 任务列表
├── BatchPanel.vue              向多个会话下发同一组命令
├── HostDialog.vue              主机新建/编辑 + 连接测试
├── KeyDialog.vue               密钥生成/导入/导出/重命名/删除
├── SettingsDialog.vue          分组 tab：外观/终端/传输/安全/同步/关于
└── ui/                         Modal、ConfirmDialog、ToastHost、Icon
```

### 8.2 状态管理

| Store | 职责 |
| --- | --- |
| `workspace` | 主机、分组、会话、标签分组（定义 + 归属）、当前视图、设置（含主题应用） |
| `panes` | 分割树、每块区域的标签顺序与活动标签、焦点区域（见 8.8） |
| `toast` | 轻提示队列（最多 4 条） |
| `confirm` | Promise 化的确认框：`await confirmAction({...})` |

终端输出不进 Pinia：高频字节流走 `runtime/terminalBus` 按会话 ID 定向分发，
避免把大对象塞进响应式系统造成无谓的依赖追踪开销。

### 8.3 渲染要点

- 每个会话对应一个 `TerminalPane`，切换标签/分屏只改槽位坐标与 `display`，绝不用 `v-if`，
  保证切回来时滚动位置、历史输出都在。同一区域里只有活动标签的槽位可见，其余 `display:none`
  但仍挂载（见 8.8）。
- 从其它面板切回终端时调用 `fitActive()` 重新测量尺寸（`display:none` 期间
  容器宽高为 0，fit 会算错）。
- `ResizeObserver` + 40ms 防抖处理窗口缩放，避免频繁触发远端 resize。
- 右键：有选中内容则复制，否则粘贴（符合 Windows 终端习惯）。
- 历史行显示精确到秒的 `HH:mm:ss`（`title` 里是完整 `YYYY-MM-DD HH:mm:ss`），
  分组标题负责展示日期；相对时间只在主机列表等次要位置使用。
- 时间字段用 `omitzero` 而不是 `omitempty`：`time.Time` 是结构体，`omitempty` 对零值无效，
  会把 `0001-01-01T00:00:00Z` 发给前端并显示成一条 2025 年前的"使用时间"。
  前端 `parseTime()` 也把年份 ≤ 1 的值视为无时间，兼容磁盘上已有的旧数据。
- **全局禁用浏览器原生右键菜单**（`main.ts` 捕获阶段 `contextmenu` → `preventDefault`）。
  原生菜单里的「重新加载」会重载 WebView，后端随即 Close 掉所有 SSH 连接；
  Wails 自带的处理在输入框/选中文本等场景会放行原生菜单，所以要兜底。
  `preventDefault` **不阻断事件传播**，终端的右键复制/粘贴和分组的自定义右键菜单都照常工作。
- 主机分组行有自定义右键菜单（在此分组新建主机 / 重命名 / 删除 / 折叠展开），
  用 Teleport 渲染到 body 并按视口边界夹取位置；点击外部、Esc、失焦、窗口缩放时关闭。
  「未分组」是伪分组，菜单里不出现重命名/删除。
- 标签栏的右键菜单分两类：**标签**（关闭 / 移到右侧或下方新分屏 / 移动到分组 / 重命名所在分组）与
  **标签分组**（重命名 / 收起展开 / 改颜色 / 关闭组内标签 / 删除分组）。条目统一"图标 +
  文本 + 右侧快捷键提示"三段式，危险项（关标签、关组内标签）用 danger 色；分组项带
  颜色点，当前所属分组右侧打勾。菜单渲染后用 `getBoundingClientRect` 反向修正位置，
  贴边时整体推回视口内（不用"估算高度"的魔法数字），Esc 关闭。
- 标签栏按**区域**渲染：每块分屏一条，所以菜单项里的"组内标签数""关闭组内标签"都只
  统计当前区域内的成员（`MenuState.leafId` 记来源区域），不会误关另一块分屏里的标签。
- 传输页与收藏页的「刷新」是**应用内数据重读**，绝不触发页面重载。
- 终端主题固定深色，不随应用主题切换——ANSI 调色板以深色底设计。

### 8.4 侧边栏布局

侧边栏固定 262px，自上而下四段：**品牌头 / 搜索 / 主机列表 / 底部导航**。

信息架构上区分"切换主视图"和"打开弹窗"两类动作：

| 位置 | 内容 | 性质 |
| --- | --- | --- |
| 品牌头右侧 | 密钥、设置、新建主机（实心 accent） | 打开弹窗的动作 |
| 底部 | 终端 / 收藏 / 历史 / 传输 | 切换主视图 |

早期版本把两类动作塞进同一行、同一套样式，262px 宽要放 6 个按钮约需 305px，
既放不下也读不出层级。现在底部只留视图切换，动作上移。

底部采用**分段控件**：一条 `--panel-2` 轨道 + 4 个等宽单元，单元内图标在上、
标签在下（`flex-direction: column`），选中态用 `accent-soft` 底色 + accent 文字 +
加粗。选中底色刻意不用 `--bg-elevated`——本项目深色主题里 elevated 比 panel-2 更暗，
"抬高"的视觉语义会反过来。

`终端` 单元右上角带活跃会话数徽标，切到收藏/历史/传输时仍能看到还有几个终端在跑。
徽标挂在单元角上而不是图标角上：终端图标是个方框，压住它的角会让图标看着缺一块。

分组管理：搜索框下方有「主机分组」工具条（新建分组），分组名悬停时出现重命名/删除按钮。
后端用 `groups.json` 单独保存分组名——"新建了一个还没放主机的空分组"无法从 `hosts.json`
推导出来。重命名为原子用例：先把组内主机的 `group` 改掉，再更新分组清单；
删除时可把组内主机迁到其它分组或"未分组"。`未分组` 是展示用的伪分组，不可编辑/删除。

### 8.5 终端下方传输分栏

状态栏的「传输」按钮把传输面板作为**下半框**打开，终端留在上半框，
传文件时可以同时看远端命令输出。侧边栏的「传输」仍是整页视图，两者互斥。

- 下半框按 `sessionId` 归属：在会话 A 打开后，切到会话 B 会自动隐藏，
  切回 A 才恢复；每个会话各自记着开关状态。整页传输视图与下方分栏互斥，
  侧边栏切到整页传输会清空这些归属。
- 下半框实例新建时按 `activeSessionId` 选中连接，目录沿用 6.6 节的 cwd 跟踪；
  连接占位页（`log_xxx`）换成真实会话 ID 时，面板归属一起迁移，不会刚连上就消失。
- 分栏高度默认 300px、最小 180px，上限受窗口高度约束（给终端至少留 220px），
  拖拽期间只改临时高度，松手才写回并触发 xterm `fitAll()`，避免逐帧重排。
- 高度存 localStorage（`tf.transfer.bottomHeight`）而非 `preferences.json`：
  它取决于窗口尺寸，不应跨设备同步。双击拖柄恢复默认高度。
- 文件列表与传输记录各自 `overflow-y:auto`；从 `.xfer` 到 `.xfer__browser` /
  `.xfer__side` 的整条 flex 链都要 `min-height:0`。漏掉任意一层，flex 项默认
  `min-height:auto` 会被内容撑高，滚动容器永远不触发，底部按钮反而被外层裁掉。

### 8.6 快捷键

| 快捷键 | 动作 |
| --- | --- |
| `Ctrl + K` | 快速连接面板 |
| `Ctrl + T` | 新建主机 |
| `Ctrl + W` | 关闭当前会话 |
| `Ctrl + ,` | 设置 |
| 双击主机 | 连接 |
| 双击标签 | 关闭 |
| `Alt + Shift + →` | 向右分屏（当前标签连同会话搬进新区域） |
| `Alt + Shift + ↓` | 向下分屏 |
| `Alt + Shift + W` | 关闭当前区域（标签并入相邻区域，会话不关） |

### 8.7 设置页：分组 tab

旧版设置是一条长滚动页，六段内容纵向排开，"改个字号要滚三屏"。改成
**左侧分组导航 + 右侧内容区**的 tab 结构，任一分组一步可达。

| 分组 | 内容 | 归组理由 |
| --- | --- | --- |
| 外观 | 主题、光标样式、字体、字号、行高、回滚行数 | 都是"看得见"的渲染参数，改完要能立刻对比 |
| 终端 | 历史记录开关与容量、选中即复制、关闭确认、收藏点击行为 | 都是"敲命令时的行为"，与渲染无关 |
| 传输 | 下载 / 上传默认目录 | 只服务 lrzsz，独立成组不干扰其它设置 |
| 安全 | 指纹策略、凭证加密实现、已信任主机 | 可改项与只读信息同处一屏，便于核对 |
| 同步 | GitHub 登录、Gist、凭证同步 | 有异步状态（授权轮询 / 同步中 / 口令锁），单独一页 |
| 关于 | 版本、平台、数据目录、仓库、检查更新 | 纯只读，放最后 |

设计要点：

- **弹窗固定高度**（`min(560px, 100vh - 220px)`），左栏不滚动、右栏独立滚动。
  切分组时把右栏 `scrollTop` 归零，否则从"安全"切到"外观"会落在半截。
- **未保存检测**：打开时把 `preferences` 序列化成 baseline，保存成功后重新取基线；
  有变更时页脚出现"有未保存的更改"，"保存设置"按钮才可点。
- **分组脏标记**：按字段归属逐组比较，改过的分组在 tab 右侧显示小圆点。
  用户改完切到别的分组时仍能看出哪里动过，不必来回翻。
- **同步页即时生效**：登录、凭证开关、同步口令都直接调后端，与"保存设置"无关。
  页脚副标题写明这一点，避免用户以为没点保存就丢了。
- 分组切换用 `v-show` 而不是 `v-if`：保留输入焦点与滚动位置，也不重建组件
  （授权轮询在 setup 里，重建会重启轮询）。
- 主题用**分段控件**（三选一）而不是下拉框：选项少、需要即时对比效果。
- 每个分组内部用卡片（`border + panel-2`）分块，而不是一条到底的扁平表单；
  一屏内的字段数控制在 6 个以内，超出就再拆一块。

### 8.8 终端分屏

采用**编辑器分组**模型（`frontend/src/stores/panes.ts`）：整块终端区被切成若干
**区域**，每个区域有自己的标签栏和自己的活动标签。分屏不是"给会话加一个显示位"，
而是"**把会话连同它的标签一起搬到另一块区域**"。

**数据模型**：一棵二叉分割树。

```
PaneNode = Leaf { id, tabs: string[], activeId }    // 一块区域：自己的标签 + 活动标签
         | Split { id, dir: row|col, ratio, a, b }  // 一次切分
```

- `row` = 左右分（竖直分隔条），`col` = 上下分（水平分隔条）。
- 最多 4 个叶子（`MAX_PANES`），再分屏给提示，不静默失败。
- 布局在渲染时算成百分比矩形：`row` 时左子 `w × ratio`、右子 `w × (1-ratio)`，
  递归即可支持"先左右分、再在下半部上下分"。
- **标签顺序由区域持有**（`leaf.tabs`），会话注册表 `workspace.sessions` 只负责生命周期。
  这样"这块区域里第几个标签"不需要在全局数组里做偏移换算。
- **只存内存不落盘**：SSH 会话本身重启即消失，恢复一份指向已死会话的布局没有意义。

**动作与语义**

| 动作 | 行为 |
| --- | --- |
| 分屏（按钮 / 快捷键 / 标签右键） | 源区域**还有别的标签**时，把当前标签连同会话搬进新区域；只剩一张标签时新区域留空，直接打开快速连接面板 |
| 点击标签 | 该区域切到这张标签，同时把它设为全局活动会话（`Ctrl+W`、状态栏都跟着变） |
| 点击区域任意处 | 聚焦该区域，活动会话跟着切过去 |
| 拖标签到另一块区域的标签栏 | 会话搬到那块区域（追加到末尾） |
| 关闭区域（区域栏 ×/`Alt+Shift+W`） | 区域里的标签**并入相邻区域**，会话一个都不关；关区域是布局操作 |
| 会话断开 / 关闭 | 从区域里摘掉这张标签；区域空了就显示空面板，不自动折叠 |
| 新连接 | 落进**当前焦点区域**（`followActive`），不需要额外回调 |

**为什么"只剩一张标签时不搬"**：搬走会把源区域掏空，用户明明是想"左右各看一个"，
结果一半屏幕变成空面板。此时新区域留空并提示选择连接，两个区域最终都有内容；
有第二张标签时搬走才有意义（源区域还留着剩下的标签）。两种结果都满足"分屏 =
多出一块区域"，不会出现"点了没反应"。

**为什么叶子持有标签、而不是"每块区域一个组件树"**：`TerminalPane` 每个会话只允许
一个实例，靠隐藏保活（滚动位置、历史输出都在）。若按区域位置挂载组件，会话在区域
之间移动就会重建 xterm、丢掉回滚缓冲。现在渲染分两层：

1. **终端层**：每会话一个绝对定位槽位，坐标 = 所属区域矩形扣掉标签栏高度；
   同一区域里非活动的标签 `display:none`（组件不销毁）。
2. **区域外壳层**：`pointer-events:none`，只画标签栏与空面板，压在终端层之上。

标签栏高度是常量（`TAB_H = 34px`），所以槽位坐标用
`top: calc(<y>% + 34px)` / `height: calc(<h>% - 34px)` 就能精确对齐，
不需要测量 DOM，也不需要给每块区域再套一层 flex 容器。

**窄区域**：区域宽度用 CSS 容器查询（`container-type: inline-size`）自适应。
窄于 250px 时收起"向右分/向下分"两个按钮，把宽度让给标签（状态栏按钮与快捷键
作用于焦点区域，功能不丢）；窄于 220px 时隐藏空面板的副标题，避免碎成四行。

**分隔条拖拽**：拖拽期间只改本地临时 ratio（只影响样式），松手才写回 store 并
`fitAll()`——与侧边栏、下方传输分栏同一套策略，避免逐帧触发 xterm 重排。
比例夹在 15%~85%，防止把某一侧拖没。

### 8.9 标签分组

标签分组是**运行期的临时归类**：把几台机器圈在一起看，进程退出即消失。
需要长期保留的组织关系请用主机分组（`groups.json`，见 5.1）。

**不持久化的理由**：分组描述的是"这几个还活着的会话算一组"，SSH 会话本身不跨进程
存活，把分组写进 localStorage 只会在下次启动时留下一堆指向已死会话的脏数据。
旧版本用 `tf.tabGroups.v1` 存过，现已移除（`utils/tabGroups.ts` 只剩类型与配色）。

| 交互 | 行为 |
| --- | --- |
| 拖标签到另一个标签**正中间** | 并入目标所在分组；目标还没分组就现场建一个（自动命名"分组 N"），两者一起放进去 |
| 拖标签到标签**左/右 30%** | 纯排序（跨区域时即搬到那块区域） |
| 拖标签到分组标题 | 移入该分组，追加到组尾 |
| 拖标签到标签栏空白处 | 移回未分组 |
| **双击分组名** | 就地变成输入框（同一位置、同一行高），回车/失焦提交，Esc 放弃 |
| 单击分组名 / 箭头 / 圆点 / 计数 | 收起或展开该组 |
| 分组右键 | 重命名 / 收起展开 / 改颜色 / 关闭组内标签 / 删除分组（标签保留） |

**单击与双击在同一元素上**：组名既是"收起"热区又是"重命名"入口。箭头、圆点、计数
这三个明确不是组名的位置**立即**收起；只有组名本身把收起延迟 220ms 执行，双击时
取消这次待执行的收起。这样两个手势都成立，且高频的收起动作在箭头处零延迟。

**收起是纯展示状态**：组内标签只是不渲染，会话仍留在原区域、原位置。展开后布局、
标签顺序、分屏位置原样回来，不需要重新安排。若区域的活动标签正好被收起，显示层会
退到该区域第一张可见标签（`effectiveActive`），不会白屏。

**分组与区域的关系**：分组定义与归属是全局的（`workspace.tabGroups` /
`workspace.sessionGroup`），渲染是分区域的。同一分组跨区域时，各自区域的标签栏里
各显示一个组标题，只列出本区域内的成员——右键菜单的"关闭组内 N 个标签"也只统计
本区域，避免误关另一块分屏里的会话。

**分组的视觉编码**（旧版只有一个灰色小标题，看不出哪些标签属于它）：

- 整组是一块**带自己颜色的容器**：7% 同色底 + 42% 同色描边 + 左侧 3px 实色条，
  把组头和它的所有成员圈在一起；未分组标签保持中性色，两边一眼可分。
- 组头是更深一档的色片：组名用分组色加粗、数量做成圆形徽标，拖放命中时整块容器
  点亮（不是只亮标题）。
- **组内成员**左缘一条同色细线，活动项再补一条同色下划线——既标出归属，又不改
  背景色盖掉连接状态点。
- 颜色变量在 JS 里算出 rgba（`tint()`），不用 `color-mix()`：Wails 的 WebView
  版本跨度大。亮色分组色在浅色主题下压在白底上读不清，所以另算一份 52% 亮度的
  `ink()`，由 `html[data-theme="dark"] .tgroup { --tgroup-fg }` 一处切换；
  描边、底色、色条仍用原色。
- scoped 样式里写主题选择器要用 `:global(html[data-theme="dark"] .tgroup)` 把整条
  选择器包起来；只包前半段时 Vue 编译器会丢掉后面的 `.tgroup`。

---

## 9. 安全设计

| 面 | 措施 |
| --- | --- |
| 凭证落盘 | DPAPI（Windows）/ AES-256-GCM；`secrets.json` 与业务配置物理分离 |
| 文件权限 | 数据目录 `0700`，凭证文件 `0600` |
| 主机指纹 | 默认 TOFU：首次记录、之后不一致直接拒绝并报 `host_key_changed` |
| 中间人提示 | 指纹变化时同时推送事件与错误提示，并在设置页提供"忘记指纹"入口 |
| 私钥展示 | 导出私钥需二次确认，明文仅在弹窗内展示 |
| 代理命令 | 仅执行用户显式配置的 `ProxyCommand`，不做任何隐式命令拼接 |
| 跳板机链路 | 端到端 SSH：跳板机只见密文字节流，看不到目标凭证与终端内容；逐跳独立校验指纹；跳板机凭证同样存本机凭证库 |
| 删除保护 | 密钥默认拒绝删除被引用的实例，界面二次确认后可强制删除并清除主机引用；删除目录不删除其中命令 |
| 同步凭证 | 上传前用同步口令做 PBKDF2-SHA256 + AES-256-GCM 加密；口令只存本机凭证库；口令错误不覆盖远端密文 |
| 数据目录覆盖 | 仅支持环境变量，避免被远端数据影响 |
| WSL 参数与路径 | 发行版/用户/起始目录/远端路径严格白名单校验；经 `--exec` 独立 argv 传给具体 Linux 二进制，不拼 shell；解包拒绝 `..` 与绝对路径穿越 |

**已知风险**：非 Windows 平台在未设置 `TERMINAL_FLY_MASTER_KEY` 时使用"主机名 +
用户目录"派生密钥，能防随手翻看，但挡不住拿到同机同用户的攻击者。生产环境
应显式设置该环境变量。

---

## 10. 构建与发布

### 10.1 本地构建

```powershell
# 一次性准备
go install github.com/wailsapp/wails/v3/cmd/wails3@v3.0.0
cd frontend; npm install; cd ..

# 一键构建（前端 → 资源内嵌 → 图标 → exe → 安装包）
pwsh -File build/gui.ps1
```

产物：`dist/terminal-fly-gui.exe`（约 16 MB）、
`dist/terminal-fly-setup-windows-amd64.exe`。

**为什么不需要 MinGW**：Wails v3 在 Windows 上的后端是纯 Go，`CGO_ENABLED=0`
即可构建；图标资源通过 `wails3 generate syso`（纯 Go 的 winres）生成 PE 资源。

**NSIS 路径约定**：`installer.nsi` 里的相对路径一律以 `build/windows` 为基准
（`..\..\dist\...`、`..\..\logo.png`）。`gui.ps1` 在调用 makensis 前会
`Push-Location build/windows`，这样无论脚本从仓库根目录还是别处启动，
路径解析都一致。旧版写 `..\dist\...` 且从仓库根目录调用，CI 上报
`File: "..\dist\terminal-fly-gui.exe" -> no files found`。

**macOS 构建**（需要在 macOS 上执行，WebKit 依赖 CGO）：

```bash
./build/gui.sh
```

脚本按 arm64 + amd64 各构建一次后用 `lipo` 合成 universal 二进制（单架构失败
自动降级），组装 `dist/terminal-fly.app`（Info.plist / icns / ad-hoc codesign），
再用 `hdiutil` 产出 `dist/terminal-fly-setup-darwin-<arch>.dmg`，并用 `ditto`
把 `.app` 打成 `dist/terminal-fly-gui-darwin-<arch>.zip` 作为更新载荷。
`main.go` 在 Windows 与 macOS 上都初始化 updater；其它平台点击更新会给出明确提示。

### 10.2 CI

| 作业 | Runner | 内容 |
| --- | --- | --- |
| `test` | ubuntu | `go vet` + `go test -race ./internal/...` |
| `gui` | windows | 安装 wails3/NSIS → `build/gui.ps1` → 上传产物 |
| `gui-macos` | macos | 安装 wails3 → `build/gui.sh` → 上传 dmg 产物 |
| `release` | ubuntu | 打标签时：exe 打 zip + 生成 `checksums.txt` + 发布 Release |

业务内核与 SSH 层是跨平台的，因此单元测试放在 Linux runner 上跑（更快、更便宜）；
GUI 外壳需要 Windows，macOS 安装包需要 macOS（WebKit/CGO 无法交叉编译）。

### 10.3 发布流程

```bash
git tag v1.0.0
git push origin v1.0.0
```

工作流自动完成构建、打包、校验和生成与 Release 发布；已安装的客户端会在
6 小时内（或用户手动点击"检查更新"时）收到更新。

---

## 11. 技术决策与权衡

| 决策 | 选择 | 理由 | 代价 |
| --- | --- | --- | --- |
| 桌面框架 | Wails v3 | 纯 Go 后端、产物小、自带更新器与原生对话框 | 生态比 Electron 小；Windows 之外的 GUI 需 CGO |
| 前端框架 | Vue 3 + Pinia | 与参考项目一致，团队熟悉；组合式 API 适合终端这类状态密集界面 | 无 |
| 终端渲染 | xterm.js | 事实标准，ANSI/鼠标/链接/选择都成熟 | 打包体积约 480KB |
| lrzsz | trzsz-go | 成熟的 zmodem/trzsz 实现（Tabby 等在用），省去自研协议 | 上传走它自带的系统对话框 |
| 文件传输 | SFTP | 与 OpenSSH 9.0+ 的 scp 实现一致；能顺带做目录浏览 | 不支持旧 scp-only 服务端 |
| Windows 本地 WSL | ConPTY + `wsl.exe`（见 `docs/wsl-design.md`） | 真 PTY 语义，复用现有 Host 列表与会话能力，零新增依赖 | 仅 Windows 10 1809+；不支持 WSL 内 `rz`/`sz` 与 `scp` 命令 |
| WSL 文件面板 | `wsl.exe --exec` + tar 管道 | 保留 Unix 权限/符号链接，避免 UNC 直拷的语义损失 | 每次操作拉起一次 `wsl.exe`，WSL2 冷启动有等待 |
| 凭证加密 | DPAPI / AES-GCM | 无主密码负担；Windows 零依赖 | 换系统用户后旧密文不可解 |
| 配置存储 | 分文件 JSON | 简单、可读、易备份；高频写入互不干扰 | 数据量大时不如 SQLite |
| 前端调用 | `Call.ByName` 手写封装 | 免去代码生成步骤，类型集中在一处 | 方法名改动需同步两处 |

### 备选方案为何被否

- **自研 ZMODEM**：协议细节多（CRC、转义、批量模式、断点续传），自研风险远大于
  引入成熟库。
- **SQLite 存配置**：引入 CGO 或纯 Go 实现（体积 +2MB），而本项目的写入频率和
  数据量都用不上事务能力。
- **WebSocket 传终端数据**：Wails 已提供事件总线，额外起本地端口既增加攻击面
  也增加复杂度。

---

## 12. 已知限制与演进

### 当前限制

1. 桌面端提供 Windows（exe/NSIS）与 macOS（universal dmg）构建；Linux 需要自备 GTK/WebKit 依赖。
2. SSH Agent 在 Windows 上不支持（未接入 named pipe），会提示改用密钥。
3. 命令历史依赖本地行缓冲，使用方向键召回或 Tab 补全的那一行不会被记录。
4. 传输任务记录只保留最近 200 条且不跨进程持久化。
5. 分屏最多 4 个，布局与标签分组都不跨重启保留；区域只能在树里拆/合，不支持把区域拖到任意位置。
6. 不支持端口转发、会话录制、SFTP 断点续传。
7. 跳板机链路最多 4 级；跳板机若只允许交互式 OTP 无法完成认证；`AllowTcpForwarding no` 的 sshd 不能作为跳板。
8. 本地 WSL 仅 Windows 10 1809+ 可用，需已安装发行版；不支持 WSL 内 `rz`/`sz`、`scp` 命令、跳板机与 WSLg；跨设备同步后若目标机器没有同名发行版需重新选择。

### 演进方向

| 优先级 | 事项 |
| --- | --- |
| 高 | Windows SSH Agent（named pipe）支持 |
| 中 | 会话录制与回放（asciinema 格式） |
| 中 | 端口转发（本地/远程/动态） |
| 中 | 历史记录按主机过滤 + 模糊搜索（fzf 风格） |
| 低 | 配置导入导出（SSH config / MobaXterm 迁移） |
| 低 | 多窗口（分屏已支持，多窗口仍是独立进程级能力） |

---

## 13. 测试策略

| 层次 | 方式 | 覆盖 |
| --- | --- | --- |
| 纯逻辑 | Go 单元测试 | scp 命令解析、偏好归一化、仓储读写 |
| 内核 | Go 单元测试（可扩展） | 收藏目录树、历史去重 |
| 集成 | 手工 + 真实 SSH 服务端 | 连接、PTY、传输、lrzsz |
| 界面 | `vue-tsc` 类型检查 + 手工验收 | 全部面板 |

已覆盖的单元测试：

- `internal/sshx/scpcmd_test.go`：上传/下载/多源/递归/端口/Windows 盘符/错误输入。
- `internal/platform/store/store_test.go`：偏好归一化、读写一致性、空文件容错。
- `internal/termio/sink_test.go`：12ms 合批、64KB 立即投递、Close 后不再投递。
- `internal/wslx/{args,decode,parse,tarstream}_test.go`：命令行拼装与校验、UTF-16LE/UTF-8 解码、发行版与 find/ls 输出解析、tar 往返与路径穿越防护。
- `internal/app/wsl_host_test.go`：WSL 主机保存/切换校验、凭证清理、跳板拒绝、测试连接与会话生命周期。
- `internal/wslx/fs_windows_test.go`：Windows + 真实 WSL 集成测试；无可用发行版时自动跳过。

---

## 14. 附录：关键常量

| 常量 | 值 | 位置 |
| --- | --- | --- |
| 终端输出合批窗口 | 12ms / 64KB | `termio/sink.go`（SSH 与 WSL 共用） |
| 进度上报间隔 | 120ms | `sshx/transfer.go` |
| 拨号超时（单跳） | 20s | `app/hosts.go` |
| 跳板链路总预算 | 60s | `app/hosts.go` |
| 跳板机最大级数 | 4 | `domain/entity.go` |
| keepalive 间隔 | 30s | `sshx/client.go` |
| 历史去重窗口 | 1.5s | `app/history.go` |
| 默认历史上限 | 5000 条 | `domain/entity.go` |
| 传输记录上限 | 200 条 | `app/transfer.go` |
| 更新检查间隔 | 6h | `selfupdate/config.go` |
| 前端输出缓冲上限 | 256KB | `frontend/src/runtime/terminalBus.ts` |
| 下方传输分栏默认高度 | 300px / 最小 180px | `frontend/src/utils/transferPanelLayout.ts` |
| 分屏上限 | 4 个 | `frontend/src/stores/panes.ts` |
| 区域标签栏高度 | 34px | `frontend/src/components/TerminalTabs.vue` |
| 窄区域收起分屏按钮 | 250px | `frontend/src/components/TerminalTabs.vue` |
| 组名单双击判定窗口 | 220ms | `frontend/src/components/TerminalTabs.vue` |
| 拖到标签中间成组区 | 中间 40% | `frontend/src/components/TerminalTabs.vue` |
| WSL 管理命令超时 | 3s | `internal/wslx/wslx.go` |
| WSL 文件操作 / 测试连接超时 | 30s | `internal/wslx/wslx.go` |
| WSL 进度上报间隔 | 120ms | `internal/wslx/wslx.go` |
| 分屏比例夹取 | 15% ~ 85% | `frontend/src/stores/panes.ts` |
