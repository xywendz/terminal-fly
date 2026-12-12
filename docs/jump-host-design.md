# 跳板机穿透（ProxyJump）技术方案

> 状态：已实施（2026-12-12）
>
> 关联：`project.md` 第 6 章（核心流程）、第 12 章（演进方向「跳板机（多级 ProxyJump）配置化」）

---

## 1. 背景与目标

### 1.1 现状

`domain.Host` 已有 `ProxyCommand` 字段，能把连接交给本机命令（如 `nc`、`ssh -W`）。
但它只是"把问题转嫁给外部程序"，实际使用中有四个硬伤：

| 问题 | 说明 |
| --- | --- |
| 依赖外部程序 | Windows 上要装 OpenSSH 客户端或 `nc`，路径还得对 |
| 凭证割裂 | 跳板机的账号密码/私钥要在命令里再写一遍，绕开凭证库 |
| 无指纹校验 | 外部命令的 host key 校验结果回不到应用，绕开 known_hosts |
| 无 UI 关联 | 只是一段字符串，无法提示"这台机器经哪台跳板"、无法排查 |

`project.md` 已把「跳板机（多级 ProxyJump）配置化」列为高优先级演进项。

### 1.2 目标

| 编号 | 目标 | 验收要点 |
| --- | --- | --- |
| G1 | 在主机配置里选择另一台**已保存主机**作为跳板机 | 不写命令、不装外部程序、凭证仍从凭证库取 |
| G2 | 支持多级跳（A→B→C） | 链式配置自然支持，链路预览可见 |
| G3 | 跳板机与目标都走现有基础设施 | 连接池复用、逐跳指纹校验、连接日志逐跳上报 |
| G4 | 一次改造，全部能力生效 | 终端、SFTP 传输、scp 命令、测试连接、下发公钥自动穿透 |

### 1.3 非目标（本期不做）

- 端口转发 `-L` / `-R` / `-D`、SOCKS 代理（属另一条演进线）
- 跳板机上的交互式 OTP 输入框（见 §9.2）
- SSH Agent 转发（`-A`）
- 跳板机连接的多路复用守护进程（ControlMaster 风格，见 §14）

---

## 2. 方案选型

| 方案 | 做法 | 结论 |
| --- | --- | --- |
| A. 拼 `ProxyCommand`（`ssh -J` / `ssh -W`） | 沿用现有字段，由用户在命令里写跳板 | **否**：依赖外部 ssh、凭证割裂、无法逐跳校验指纹 |
| B. 本地端口转发链（`ssh -L`） | 起本地端口，再连本地端口 | **否**：要管端口生命周期，失败态难回收，仍是外部进程 |
| C. **原生 `direct-tcpip` 通道（选中）** | 在跳板机的 SSH 连接上开一个到目标 `host:port` 的通道，通道里再跑一次 SSH 握手 | **是** |
| D. 跳板机上执行 `ssh target` | 终端里套一层 shell | **否**：SFTP/传输/端口能力全部失效，且多一层 shell 转义 |

**为什么选 C**：

1. **端到端加密**。SSH 握手发生在"本机 ↔ 目标主机"之间，跳板机只转发 TCP 字节流。
   跳板机既看不到目标主机的密码/私钥，也看不到终端内容——这是相对方案 A/D 的本质优势。
2. **零外部依赖**。`golang.org/x/crypto/ssh` 自带 `Client.DialContext(ctx, "tcp", addr)`，
   正是 `direct-tcpip` 通道的客户端实现（即 OpenSSH `-W` 的等价物）。
3. **逐跳可控**。每一跳都是一个独立的 `sshx.Client`，天然继承连接池、keepalive、
   指纹校验、连接日志。
4. **跳板机零侵入**。不在跳板机落任何文件、不改 `authorized_keys`、不需要装工具，
   只要 sshd 允许 `direct-tcpip`（默认允许）。

---

## 3. 数据模型

### 3.1 字段设计

```go
// domain.Host 新增
// JumpHostID 指向前置跳板机（另一台已保存主机的 ID）。空 = 直连。
JumpHostID string `json:"jump_host_id,omitempty"`
```

**为什么是单字段而不是 `[]string` 链路数组**：

- 与 OpenSSH `ProxyJump` 语义一致，用户心智负担最低；
- 多级跳通过**链式引用**自然表达（目标→A，A→B，B 直连），不需要维护数组顺序；
- 每台主机只关心"我的上一跳是谁"，配置项永远只有一个下拉框；
- 链路顺序由解析算法推导（§4），不存在"数组顺序写反"这类错误。

代价：查看完整链路需要解析。用界面上的「链路预览」和列表徽标补齐（§8）。

### 3.2 运行时会话信息

```go
// domain.SessionInfo 新增（仅展示，不落盘）
// JumpHosts 是本次会话经过的跳板机名称，按拨号顺序。
JumpHosts []string `json:"jump_hosts,omitempty"`
```

### 3.3 关键常量

| 常量 | 值 | 位置 | 说明 |
| --- | --- | --- | --- |
| `MaxJumpDepth` | 4 | `domain` | 不含目标主机，最多 4 级跳板（总链路 5 段） |
| `hopTimeout` | 20s | `app` | 单跳拨号+握手超时（沿用现有拨号超时） |
| `chainBudget` | 60s | `app` | 整条链路总预算，超出立即失败，避免逐跳叠加成 100s 卡死 |

### 3.4 持久化与同步

- 落 `hosts.json`，字段 `jump_host_id`，空值 `omitempty` → **老数据零迁移**。
- 同步载荷 `SyncPayload.Hosts` 是 `[]domain.Host`，新字段自动随 Gist 同步，无需改同步协议。
- 已知限制：若另一台设备运行旧版本客户端，其写回时可能丢弃未知字段（与历史新增字段同样的问题，不做版本协商）。

---

## 4. 链路解析

```go
// resolveChain 返回按拨号顺序排列的链路，最后一个元素是目标主机。
// 例：target.JumpHostID=A, A.JumpHostID=B → [B, A, target]
func (a *App) resolveChain(target domain.Host) ([]domain.Host, error)
```

算法：从 `target.JumpHostID` 出发**反向回溯**（目标→A→B），边回溯边记录，最后 `reverse`。

校验（全部返回 `CodeInvalid`，带可读链路文本）：

| 场景 | 文案示例 |
| --- | --- |
| 自引用 | `跳板机不能是主机自身` |
| 跳板机不存在 | `跳板机「xxx」不存在，可能已被删除` |
| 形成环 | `跳板机链路存在环：A → B → A` |
| 超过深度 | `跳板机最多 4 级，当前链路：B → A → C → D → E` |
| 与 ProxyCommand 并存 | `已配置 ProxyCommand 的主机不能再指定跳板机，请清空其一` |

**环检测**用 `visited map[string]bool` 边走边查，同时充当深度上限的兜底（防止死循环）。

> 保存时校验一次（`SaveHost`），解析时再校验一次（`resolveChain`）。
> 后者不可省：`hosts.json` 可能被手工编辑，或同步把环从另一台设备带回来。

---

## 5. 连接建立流程

### 5.1 逐跳拨号

```
resolveChain(target) = [B, A, target]

第 1 跳 B：net.DialTimeout("tcp", B.addr)  ──► SSH 握手/认证 ──► Client(B)
第 2 跳 A：Client(B).DialTCP(A.addr)       ──► SSH 握手/认证 ──► Client(A)
第 3 跳 target：Client(A).DialTCP(target.addr) ──► SSH 握手/认证 ──► Client(target)
```

每一跳的 `ssh.ClientConfig` 各自独立：用户名、认证材料、HostKeyCallback 都取自该跳的
`domain.Host`，因此**跳板机用的是跳板机自己的凭证**，目标机用目标的凭证，互不串味。

### 5.2 连接池与引用计数

关键决策：**每个 hop 单独进池，key = 该 hop 的 host ID**。

```
clients: map[hostID]*pooledClient{client, refs}

打开 3 个目标的终端（都经跳板 B）：
  Client(B)   refs = 3   ← 一条跳板连接，3 个 direct-tcpip 通道
  Client(T1)  refs = 1
  Client(T2)  refs = 1
  Client(T3)  refs = 1
```

- 获取顺序 `[B, A, target]`，释放顺序**逆序** `[target, A, B]`，与引用计数语义一致；
- 每个 `release` 闭包负责"释放自己 + 释放上一跳"，用 `sync.Once` 包裹（沿用现有
  `sessionEntry.releaseRef` 的防重复释放思路）；
- 任一 hop 获取失败，立即回滚已获取的前序 hop，不留悬挂引用；
- 池内连接被 keepalive 判定死亡后，下一次获取会 `Alive()` 失败并重建，整条链路自动恢复。

**收益**：同一跳板机被 N 台目标主机共用时只占 1 条 SSH 连接，与 OpenSSH ControlMaster 效果相当，
且不需要额外守护进程。

### 5.3 主机指纹校验

`HostKeyVerifier.Callback()` 以握手时的 `hostname` 为键，而 `hostname` 就是该跳的
`opts.Address`（`host:port`）。因此：

- 跳板机 B 的指纹记在 `known_hosts.json` 的 `B:22` 下；
- 目标机 T 的指纹记在 `T:22` 下；
- 任一跳指纹变化都会独立阻断，报错文案带该跳地址。

**无需改动 knownhosts 结构**。

### 5.4 超时预算

| 阶段 | 超时 |
| --- | --- |
| TCP 连接（第 1 跳） | 20s |
| `direct-tcpip` 通道打开（后续跳） | `min(剩余预算, 20s)`，通过 `context.WithTimeout` 传给 `DialContext` |
| SSH 握手 + 认证 | 20s（`ssh.ClientConfig.Timeout`） |
| 整条链路 | 60s 总预算，逐跳递减，耗尽即失败 |

不做"每跳各 20s 简单叠加"，否则 5 段链路最坏 100s，用户会以为程序卡死。

### 5.5 连接日志

沿用 `session:log` 事件，逐跳上报：

```
info    开始连接 内网DB (root@10.0.0.9:22)
info    跳板链路：本机 → bastion(10.0.0.1) → 内网DB(10.0.0.9)
info    第 1/2 跳：连接 bastion root@10.0.0.1:22
info    第 1/2 跳：已建立（direct-tcpip 通道 → 10.0.0.9:22）
info    第 2/2 跳：连接目标 10.0.0.9:22
success 连接完成，终端已就绪（总耗时 1832 ms）
```

失败时明确指出是第几跳、哪台机器，而不是笼统的"连接失败"。

---

## 6. sshx 层改造（`internal/sshx/client.go`）

只加两个小口子，**不引入任何 host/池概念**，保持基础设施层的纯粹：

### 6.1 `DialOptions.Dialer`

```go
type DialOptions struct {
    // ... 现有字段

    // Dialer 可选：自定义底层传输建立方式。
    // 非 nil 时优先于 ProxyCommand 与 net.Dial，跳板机链路用它把上一跳的
    // direct-tcpip 通道接进来。
    Dialer func(ctx context.Context, address string) (net.Conn, error)
}
```

`dialTransport` 优先级改为：`Dialer` > `ProxyCommand` > `net.DialTimeout`。
（保存时已禁止跳板机与 ProxyCommand 并存，此处优先级只是防御性兜底。）

### 6.2 `Client.DialTCP`

```go
// DialTCP 在已有连接上打开一条到 address 的 direct-tcpip 通道。
// 它就是 OpenSSH `-W` 的实现，供下一跳的 SSH 握手复用。
func (c *Client) DialTCP(ctx context.Context, address string) (net.Conn, error) {
    conn, err := c.ssh.DialContext(ctx, "tcp", address)
    // 错误映射为 CodeNetwork，文案带 address
    return conn, err
}
```

### 6.3 现有行为不变

`Dial(opts)` 的签名与语义完全不变，`Dialer == nil` 时行为与今天一致 —— 现有调用点、
现有测试、ProxyCommand 用户全部不受影响。

---

## 7. app 层改造（`internal/app`）

### 7.1 合并重复的连接获取逻辑

现状 `acquireClient` 与 `acquireClientWithLog` 是两份几乎相同的池逻辑（各 25 行）。
引入链路后如果继续复制会变成四份，因此先合并：

```go
func (a *App) acquireClient(h domain.Host) (*sshx.Client, func(), error) {
    return a.acquireClientLogged(h, nil, time.Now())
}

// acquireClientLogged 是唯一的连接获取入口：解析链路 → 逐跳取池/拨号 → 返回带释放的客户端。
func (a *App) acquireClientLogged(h domain.Host, log logFunc, start time.Time) (*sshx.Client, func(), error)
```

`OpenSession` 改调 `acquireClientLogged`，行为与日志格式保持不变。

### 7.2 拨号函数拆分

```go
// dialHost 保留原签名（无跳板时走这里，语义不变）
func (a *App) dialHost(h domain.Host) (*sshx.Client, error)

// dialHostOver 用 parent 作为传输层建立到 h 的连接；parent == nil 时等价于 dialHost。
func (a *App) dialHostOver(h domain.Host, in HostInput, parent *sshx.Client) (*sshx.Client, error)
```

`dialHostWithOverride`（测试连接用）改为"临时链路"：逐跳 `sshx.Dial`，**不进池**，
测试结束整条链路一起关闭，不影响正在使用的会话。

### 7.3 测试连接（`TestHost`）

- 跳板机用**已保存凭证**，目标机允许用表单里的临时密码覆盖（保持现有语义）；
- 失败信息带跳数与跳板机名称；
- 临时链路不入池、不触发 `touchHost`。

### 7.4 保存与删除

| 位置 | 变更 |
| --- | --- |
| `HostDraft` / `ToHost` | 增加 `JumpHostID` 字段 |
| `SaveHost` | 校验：非自身、存在、无环、≤ `MaxJumpDepth`、与 `ProxyCommand` 互斥 |
| `DeleteHost` | 删除后把所有 `JumpHostID == id` 的主机置空（避免悬挂引用），并记 tombstone（不变） |

### 7.5 自动获得穿透的能力（无需改动）

`acquireForTransfer`、`ListRemote`、`RemoteMkdir`、`remoteProbe`、`RunScpCommand`、
`CopyPublicKeyToHost` 全部经由 `acquireClient`，因此 SFTP 传输、目录浏览、scp 命令、
下发公钥自动穿透 —— 这是选择"在 acquireClient 层做链路"的核心收益。

---

## 8. 前端改造（`frontend/src`）

| 文件 | 变更 |
| --- | --- |
| `api/types.ts` | `Host.jump_host_id`、`HostDraft.jump_host_id`、`SessionInfo.jump_hosts` |
| `components/HostDialog.vue` | 新增「跳板机」下拉（排除自身，按分组/名称排序，含"直连"选项）+ 链路预览 `本机 → bastion → 目标`；与 ProxyCommand 并存时即时提示 |
| `components/ui/HostRow.vue` | 有跳板时名称后显示链图标，tooltip 展示完整链路 |
| `stores/workspace.ts` | 分组拖拽时复制 Draft 需带 `jump_host_id`（否则移分组会把跳板配置清空） |
| 删除确认 | 若该主机被 N 台主机用作跳板，确认框提示"删除后这 N 台主机将改为直连" |
| 侧边栏搜索 | haystack 加入跳板机名称，便于"搜 bastion 找出所有走它的机器" |
| 标签页 | tooltip 增加 `via bastion`（`SessionInfo.jump_hosts` 已有值） |

界面不做"链路拓扑图"（本期），只做**下拉 + 一行链路预览**，控制改动面。

---

## 9. 错误处理

### 9.1 错误码与文案

| 场景 | 错误码 | 文案 |
| --- | --- | --- |
| 链路配置非法（环/缺失/自引用/超深） | `invalid_argument` | 见 §4 表格 |
| 第 1 跳 TCP 失败 | `network` | `第 1 跳（跳板 bastion 10.0.0.1:22）连接失败：…` |
| 跳板认证失败 | `auth_failed` | `跳板机 bastion 认证失败，请检查其密码/密钥配置` |
| `direct-tcpip` 被拒 | `network` | `跳板机 bastion 拒绝了到 10.0.0.9:22 的通道（可能 sshd 禁用了 AllowTcpForwarding）` |
| 目标握手失败 | `network` | `经跳板 bastion 连接 10.0.0.9:22 失败：…` |
| 跳板指纹变化 | `host_key_changed` | 沿用现有文案，地址为跳板机地址 |

### 9.2 已知限制（写进 project.md）

1. 跳板机若只允许**交互式 OTP**，无法在本期完成认证（`keyboard-interactive` 仍用保存的密码
   自动应答首轮提示）；建议跳板机改用密钥或已保存密码。
2. 跳板机 sshd 若设置 `AllowTcpForwarding no`，链路不可用，报错文案已明确指向该配置。
3. 跳板机重启会同时断开所有经它的目标连接（共享一条底层连接），重连即可。

---

## 10. 安全设计

| 关注点 | 处理 |
| --- | --- |
| 传输机密性 | 端到端 SSH：跳板机只见密文字节流，看不到目标凭证与终端内容 |
| 凭证存放 | 跳板机凭证同样存本机凭证库（DPAPI / AES-GCM），不进 `hosts.json`、不进日志 |
| 日志脱敏 | 只打印 `用户名@地址:端口` 与跳数，任何密码/passphrase 不落日志 |
| 指纹校验 | 逐跳独立校验，沿用 TOFU/strict/insecure 策略；跳板机与目标各自一条记录 |
| 跳板机侵入 | 不写文件、不改 `authorized_keys`、不执行远端命令 |
| 误配风险 | 保存时环检测 + 深度上限，避免自引用导致连接风暴 |

---

## 11. 兼容性

| 场景 | 影响 |
| --- | --- |
| 老 `hosts.json` | 无 `jump_host_id` 字段 → 空值 → 直连，行为不变 |
| 现有 ProxyCommand 用户 | 不配跳板时完全不变；一旦配跳板则要求清空 ProxyCommand |
| 同步（Gist） | 载荷结构不变，新字段随 Host 同步；旧版本客户端可能丢字段（已知限制） |
| 连接池 / 会话 / 传输 | 对外接口不变，`SessionInfo` 只增字段 |

---

## 12. 测试计划

### 12.1 单元测试（Go）

| 文件 | 覆盖 |
| --- | --- |
| `internal/app/jump_test.go` | `resolveChain`：直连、单跳、三级链、自引用、环、缺失主机、超深、ProxyCommand 冲突 |
| `internal/app/jump_test.go` | `SaveHost` 校验分支（含错误码断言） |
| `internal/sshx/client_test.go` | `Dialer` 优先级（Dialer > ProxyCommand > net.Dial）；Dialer 返回错误时的错误码映射 |

### 12.2 集成测试（已落地，进程内 SSH 服务端）

`internal/sshx/chain_test.go` 用 x/crypto 起两个进程内服务端（bastion 实现 direct-tcpip），
覆盖真实握手与通道转发，不依赖外部 sshd 或容器：

1. `TestDialThroughJumpHost`：经跳板打开通道 → 通道内二次握手 → 执行命令拿到输出；
2. `TestDialThroughJumpHostForwardingDisabled`：跳板拒绝转发时错误码为 `network`，
   文案指向 `AllowTcpForwarding`。

`internal/app/jump_dial_test.go` 覆盖 app 层编排：

3. `TestAcquireClientPoolsEachHop`：同一目标两次获取只建一条目标连接、一条跳板连接，
   引用计数分别为 2 / 1；释放一个引用不关连接，全部释放后池清空；
4. `TestAcquireClientRollsBackOnTargetFailure`：目标不可达时回滚跳板引用，池中不留残留。

### 12.3 待人工验收（真实环境）

1. 两台真实 sshd（target 仅内网可达）→ 单跳、两级跳各验一次；
2. 经跳板打开终端、SFTP 浏览、上传下载、`scp` 命令、下发公钥；
3. 跳板机重装/换指纹 → 验证阻断；
4. 同一跳板下开 3 个目标终端 → `ss -tn` 确认跳板只有 1 条连接。

### 12.4 前端

`vue-tsc` 类型检查 + 手工验收：下拉排除自身、链路预览、环提示、删除提示、徽标 tooltip。

---

## 13. 任务拆解（确认后按序执行）

| # | 阶段 | 主要文件 | 产出 |
| --- | --- | --- | --- |
| 1 | 领域与校验 | `domain/entity.go`、`app/hosts.go`、`app/jump.go`、`app/jump_test.go` | 字段 + `resolveChain` + 保存校验 + 单测 |
| 2 | SSH 基础设施 | `sshx/client.go`、`sshx/client_test.go` | `Dialer`、`DialTCP`、优先级与错误映射 |
| 3 | 链路编排 | `app/sessions.go`、`app/hosts.go` | `acquireClientLogged` 合并、逐跳池化、日志、TestHost 临时链路 |
| 4 | 前端 | `types.ts`、`HostDialog.vue`、`HostRow.vue`、`workspace.ts`、`Sidebar.vue` | 下拉、预览、徽标、删除提示 |
| 5 | 文档与验收 | `project.md`、`README.md`、本文件 | 第 6 章新增小节、字段表、常量表、限制说明 |

依赖顺序：1 → 2 → 3 → 4 → 5（2 可与 1 并行）。

---

## 14. 风险与备选

| 风险 | 影响 | 应对 |
| --- | --- | --- |
| 跳板机成为单点 | 跳板重启 → 所有经它的目标连接断开 | 明确报错并保留"重试"；不自动重连（避免会话状态错乱） |
| 深链延迟叠加 | 5 段链路首连变慢 | 60s 总预算 + 逐跳日志，让用户看到卡在哪一跳 |
| 共享跳板连接的耦合 | 一个目标的异常关闭不影响其它目标（通道独立），但底层连接断开会影响全部 | 依赖 keepalive 及时感知；后续可做"链路健康检查 + 自动重建" |
| 未来需要多路复用守护 | 每台目标机仍各自建链 | 演进方向：ControlMaster 风格的共享跳板通道池（本期不做） |

### 备选方案（若否决原生通道）

退回方案 A：把 `ProxyCommand` 做成"选主机自动生成 `ssh -W %h:%p bastion`"。
优点是实现量小；缺点是仍依赖外部 ssh、跳板凭证要用户自己配、无法逐跳校验指纹。
**仅在明确放弃 G1/G3 时才考虑。**
