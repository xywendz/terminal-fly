<p align="center">
  <img src="docs/images/banner.png" alt="terminal-fly — 轻量级 SSH 桌面客户端" width="100%" />
</p>

<p align="center">
  <a href="https://github.com/xywendz/terminal-fly/releases/latest"><img src="https://img.shields.io/github/v/release/xywendz/terminal-fly?color=0d9488&label=release" alt="release" /></a>
  <a href="./LICENSE"><img src="https://img.shields.io/badge/license-MIT-0d9488" alt="license" /></a>
  <a href="https://github.com/xywendz/terminal-fly/stargazers"><img src="https://img.shields.io/github/stars/xywendz/terminal-fly?color=0d9488" alt="stars" /></a>
  <img src="https://img.shields.io/badge/platform-Windows%20%7C%20macOS-0d9488" alt="platform" />
  <img src="https://img.shields.io/badge/Go-1.26%20%2B%20Wails%20v3-0d9488" alt="go" />
</p>

<p align="center">
  主机与密钥管理 · 命令历史与收藏夹 · SCP/SFTP 传输 · 终端内直接可用的 <code>rz</code> / <code>sz</code> · Windows 本地 WSL
</p>

<p align="center">
  <a href="#快速开始">快速开始</a> ·
  <a href="#使用指南">使用指南</a> ·
  <a href="#数据与安全">数据与安全</a> ·
  <a href="#常见问题">常见问题</a> ·
  <a href="#参与贡献">参与贡献</a>
</p>

---

## 为什么是 terminal-fly

市面上的 SSH 客户端大致两类：一类是体积庞大的商业套件，另一类是基于 Electron 的现代终端——前者授权麻烦，后者启动慢、内存高。terminal-fly 想做的是第三种：**像原生小工具一样轻，但日常要用的东西一个不少。**

- **轻** —— Go 编译进单个 exe，Windows 下约 16 MB，界面走系统 WebView2，不打包 Chromium，不常驻 Node 进程
- **快** —— 双击主机即连；同一主机的多个标签页共用一条 SSH 连接，不重复认证
- **顺手** —— 命令历史、命令收藏夹、批量执行、SFTP 面板、`scp` 命令、`rz`/`sz` 都在同一个窗口里，不用切工具
- **本地 WSL**（仅 Windows）—— 本地 WSL 发行版和 SSH 主机放在同一份列表里，双击即开真 PTY，共享分屏、历史、收藏、批量执行与文件面板
- **不折腾** —— 免安装解压即用，自带更新器（SHA256 校验后原地替换），不必隔三差五去下载新版

有意没做的：插件市场、主题商店、SSH 隧道管理。功能堆得越多，越容易变成第二个“重”客户端。

| 维度 | 取舍 |
| --- | --- |
| 运行时 | 不带 Electron / Chromium，用系统 WebView2 渲染 |
| 凭证 | 只落密文，私钥不出本机，`hosts.json` 里永远没有密码 |
| 传输 | SSH 走可视化 SFTP 面板、`scp` 命令、终端内 `rz`/`sz`；WSL 走 tar 管道文件面板 |
| 更新 | 应用内检查 + SHA256 校验，失败不覆盖旧版本 |

---

## 特性

**连接与终端**

- **多标签终端** —— 同一主机的多个会话共享一条 SSH 连接，省去重复认证
- **本地 WSL**（仅 Windows）—— 在主机列表里新建「本地 WSL」主机，选择已安装发行版（可指定用户与起始目录），双击通过 ConPTY + `wsl.exe` 打开完整交互式终端；共享分组、标签、颜色、搜索、同步、命令历史、收藏夹、批量执行与分屏
- **分屏** —— 整块终端区可拆成最多 4 块，每块有自己的标签栏；分屏时当前标签连同会话一起搬进新区块，边看日志边敲命令；关区块只合并标签、不关会话
- **标签分组** —— 把一个标签拖到另一个标签正中间就成组；双击组名就地改名；分组只属于本次运行，退出即散
- **主机指纹校验** —— 默认 TOFU：首次信任并记录，之后指纹变化直接拒绝连接
- **lrzsz** —— 在终端里直接 `rz` / `sz`，远端装了 `lrzsz` 就能用，无需另开工具
- **跳板机穿透** —— 选一台已保存主机当跳板即可连内网机器，支持多级；传输、`scp`、测试连接一并穿透，跳板机上无需装任何东西
- **ProxyCommand** —— 需要走代理命令时使用，命令直接透传给 SSH 层（与跳板机二选一）
- **连接日志** —— 连接过程分阶段展示，失败时能看到卡在哪一步

**主机与凭证**

- **主机管理** —— 分组、标签、搜索、标识色、备注；双击即连
- **密码与密钥** —— 密码 / 私钥 / passphrase 走系统级加密（Windows DPAPI，其它平台 AES-256-GCM）
- **密钥工具** —— 内置生成（ED25519 / RSA / ECDSA）、导入、导出、指纹查看

**效率**

- **命令历史** —— 终端里执行过的命令自动入库，可按命令或主机搜索、一键重放或收藏
- **命令收藏夹** —— 多级目录分类，点击可“插入不执行”或“直接执行”，并记录使用次数
- **批量执行** —— 勾选多个会话，把一组命令并行或串行下发，可设间隔、可中途停止
- **快速连接** —— `Ctrl + K` 唤起面板，输入主机名或地址回车即连
- **GitHub 同步** —— 设备码登录，私有 Gist 后台静默同步主机 / 分组 / 收藏 / 密钥元数据；启动检查一次 + 本地数据改动触发（无空闲轮询），条件读取与限流退避节省 API 配额；可选把密码 / 私钥用同步口令加密后一起同步，状态栏显示最后成功时间

**传输**

- **文件传输** —— 可视化远端目录浏览 + 上传/下载，进度与速度实时可见，可单独取消；WSL 主机通过 `wsl.exe` + tar 管道实现同样的浏览/上传/下载/建目录/删除，并保留 Unix 权限位
- **scp 命令** —— 支持 `scp -r -P 2222 ./dist user@host:/var/www` 风格命令（仅 SSH 主机）

**分发与维护**

- **自动更新** —— Windows / macOS 均支持：启动检查 + 每 6 小时轮询 + 手动检查。点「更新」不另开窗口，进度只在设置页「关于」里显示；下载、校验、替换全在后端跑，关掉设置页或把窗口收进托盘都不会中断（重新打开设置页还能接着看），校验通过后自动替换可执行文件并重启；下载支持断点续传（7 天内按版本资产身份复用，过期自动清理）
- **托盘菜单** —— 右键托盘图标即可显示/隐藏窗口、打开设置、检查更新、查看关于（版本与仓库）、退出；鼠标悬停显示项目名称
- **单实例运行** —— 重复启动不会开出第二个进程：弹出提示，并把已在运行的窗口带到前台（藏在托盘里也能找到）
- **单文件分发** —— 一个 exe 就是全部，配置放在用户目录，升级不丢数据

<!--
界面截图就绪后取消注释即可启用，文件名与 docs/images/ 下保持一致。

<p align="center">
  <img src="docs/images/screenshot-main.png" alt="主界面：主机列表与多标签终端" width="100%" />
</p>
<p align="center">
  <img src="docs/images/screenshot-transfer.png" alt="传输面板：远端目录与任务进度" width="49%" />
  <img src="docs/images/screenshot-favorites.png" alt="收藏夹面板" width="49%" />
</p>
-->

---

## 快速开始

### 下载安装

从 [Releases](https://github.com/xywendz/terminal-fly/releases/latest) 下载：

| 平台 | 文件 | 说明 |
| --- | --- | --- |
| Windows | `terminal-fly-setup-windows-amd64.exe` | 安装包（推荐，创建快捷方式与卸载项） |
| Windows | `terminal-fly-gui-windows-amd64.zip` | 免安装，解压即用；也是自动更新使用的包 |
| macOS | `terminal-fly-setup-darwin-universal.dmg` | Universal 二进制，Apple Silicon 与 Intel 通用（首次安装） |
| macOS | `terminal-fly-gui-darwin-universal.zip` | 免安装，解压即用；也是自动更新使用的包 |

- Windows 安装包会请求**管理员权限**，默认安装到 `C:\Program Files\terminal-fly`；用户数据仍保存在 `~/.terminal-fly`，卸载时不会删除
- Windows 10 / 11 需要系统自带的 **WebView2 运行时**（Win11 已内置，Win10 多数已随 Edge 安装）
- macOS 安装包未做公证签名，首次打开若被 Gatekeeper 拦下，右键 → 打开即可
- Linux 暂未提供预编译包，可参考[从源码构建](#从源码构建)，需自备 GTK / WebKit 依赖

首次启动会自动检查更新。

### 三步连上第一台主机

1. **新建主机** —— 点击侧边栏 `+` 或按 `Ctrl + T`，填地址、端口、用户名
2. **选认证方式** —— 密码 / 密钥 / 交互式（keyboard-interactive）/ SSH Agent；保存前可以点“测试连接”验证
3. **双击连接** —— 在主机列表里双击，或 `Ctrl + K` 输入地址回车

Windows 上想连本地 WSL：`Ctrl + T` → 连接类型选「本地 WSL」→ 选择发行版（可选用户与起始目录，默认 `~`）→ 保存并双击。无需密码、密钥或 SSH 服务。

想更省事：先在[密钥管理](#密钥管理)里生成一把 ED25519 密钥，把公钥追加到远端 `~/.ssh/authorized_keys`，之后连任何一台机器都只差一次双击。

### 从源码构建

前置：Go 1.26+、Node.js 20+、Wails v3 CLI；Windows 安装包可选地需要 **NSIS 3**（`makensis` 在 PATH）。缺少 `makensis` 时只生成便携 exe，不会构建安装包；也可用 `TERMINAL_FLY_SKIP_INSTALLER=1` 显式跳过。

```powershell
go install github.com/wailsapp/wails/v3/cmd/wails3@v3.0.0

git clone https://github.com/xywendz/terminal-fly.git
cd terminal-fly
cd frontend; npm install; cd ..

pwsh -File build/gui.ps1
```

产物在 `dist/`：`terminal-fly-gui.exe`；安装 NSIS 后还会生成 `terminal-fly-setup-windows-amd64.exe`。安装包构建后会校验 EXE 内嵌的管理员权限 manifest；双击安装包应弹出 UAC 提示。

> Wails v3 在 Windows 上后端是纯 Go，`CGO_ENABLED=0` 即可构建，**不需要 MinGW**。
> macOS 侧依赖 WebKit（CGO），必须在 macOS 上执行 `bash build/gui.sh`，产出 `.app` 与 `.dmg`。

### 开发模式

```bash
# 终端 A：前端热更新
cd frontend && npm run dev

# 终端 B：后端（wails3 会把 dev server 挂到窗口里）
wails3 dev
```

---

## 使用指南

<p align="center">
  <img src="docs/images/connect-flow.png" alt="一次连接发生了什么：选择主机 → 取出凭证 → SSH 握手 → 打开 PTY → 终端就绪" width="100%" />
</p>

连接失败时，把这张图对着连接日志看，基本能定位到是哪一步出了问题。

### 添加与编辑主机

点击侧边栏右上角 `+`（或 `Ctrl + T`）。填完地址、端口、用户名后选择认证方式：

- **密码** —— 密码加密保存在本地凭证库，不写入 `hosts.json`
- **密钥** —— 从密钥管理里选一个；若私钥带 passphrase 可一并保存
- **交互式** —— keyboard-interactive，常见于 OTP / 双因素场景
- **SSH Agent** —— 使用本机 agent（Windows 暂不支持，会提示改用密钥）

**跳板机**：如果目标机器在内网、只能经堡垒机访问，把「跳板机」下拉指向那台堡垒机即可。
跳板机本身要先保存为一台主机；要跳两级就在堡垒机上也设置跳板机，链路会显示成
`本机 → 外层堡垒 → 内层堡垒 → 目标`。连通走的是原生 SSH 通道，跳板机只转发字节流，
看不到目标机的密码与终端内容。注意：配了跳板机就不能再填 ProxyCommand，两者语义冲突。

主机支持分组、标签、标识色与备注。分组在侧边栏里是一行「文件夹图标 + 名称」，不加底色卡片；标题字号比连接名更重，组内连接用淡引导线连回标题；标题右侧的 `⋯` 与右键菜单等价，可新建主机、重命名、删除、折叠。把主机拖到分组行或组内连接上即移入该分组，拖到列表空白处则移到最外层。不属于分组的连接单独列在“未分组”分隔标题下，不再和分组子项混排；搜索时会自动展开所有分组，避免命中的连接被折叠状态藏起来。侧边栏顶部搜索框可以按名称、地址、标签过滤。点“测试连接”可以在保存前验证配置。

### 本地 WSL（仅 Windows）

在新建/编辑主机对话框顶部把「连接类型」切到「本地 WSL」，发行版下拉会自动列出本机已安装的 WSL 发行版（标注版本与默认项，右侧可刷新）；用户留空则用发行版默认用户，起始目录留空默认 `~`。保存后主机列表中该行带 `WSL` 徽标，副标题显示 `user@<distro>`，搜索可直接命中发行版名或用户名。

- 通过 Windows ConPTY 启动 `wsl.exe -d <distro> [-u <user>] --cd <dir>`，支持窗口 resize、全屏 TUI（`vim`/`htop`/`tmux`）、Ctrl+C 等信号语义
- 与 SSH 主机共用分组、标签/颜色/备注、命令历史、收藏夹、批量执行、分屏与 GitHub 同步；WSL 主机不保存密码或密钥，也不能配置/充当跳板机
- 文件传输面板可用（经 `wsl.exe` 的 tar 管道读写，保留权限位与符号链接）；`scp` 命令与终端内 `rz`/`sz` 仅适用于 SSH 主机
- 需要 Windows 10 1809 及以上（ConPTY）并已安装至少一个 WSL 发行版；同步到另一台机器时，若该机器没有同名发行版会提示重新选择

### 密钥管理

侧边栏底部钥匙图标进入。支持：

- **生成** —— ED25519（推荐）/ RSA 2048 / RSA 4096 / ECDSA P-256，可设 passphrase
- **导入** —— 粘贴或从文件读取 OpenSSH / PEM 私钥
- **重命名** —— 弹窗修改名称，避免浏览器原生 prompt
- **导出** —— 复制公钥到剪贴板；查看私钥明文需二次确认
- **删除** —— 默认拦截仍被主机引用的密钥；二次确认后可强制删除，并自动清除这些主机的密钥引用（需重新配置认证方式）

把公钥追加到远端 `~/.ssh/authorized_keys` 也可以用：

```bash
ssh-copy-id -i <公钥文件> user@host
```

### 命令历史

终端里敲回车时自动记录（可在设置中关闭）。右侧历史面板（`Alt + H`）支持搜索、插入、执行、收藏、删除、清空。

> 说明：历史来自本地输入缓冲。用上方向键召回或 Tab 补全的那一行无法可靠还原，因此不会记录——宁缺毋滥。

### 命令收藏夹

右侧收藏面板（`Alt + F`），按目录组织常用命令。同一目录内名称唯一，删除目录时其中的命令会回到“未分类”而不会被删除。

点击行为可在设置里切换：

- **插入到终端**（默认）—— 适合需要改参数的命令
- **直接执行** —— 适合 `df -h`、`uptime` 这类固定命令

### 批量执行

`Alt + M` 打开批量面板，勾选多个已连接的会话，粘贴一组命令（一行一条，`#` 开头视为注释）：

- **并行 / 串行** 两种模式，串行时可设命令间隔
- 实时显示每个会话的进度，支持中途停止
- 默认把下发的命令记入历史，也可以在面板里关掉

适合一次给几台机器装同一套依赖，或者同步改一批配置。

### 文件传输

侧边栏底部“传输”进入。左侧浏览远端目录（双击进入、勾选后可批量下载/删除），右侧是 `scp` 命令输入框与任务列表。

```bash
scp -r ./dist root@192.168.1.10:/var/www       # 上传
scp root@192.168.1.10:/var/log/app.log ./logs  # 下载
```

`Ctrl + Enter` 执行。命令里的 `user@host` 会自动匹配已保存的主机配置，端口与凭证都不用重填。

WSL 主机不使用 `scp` 命令：在下拉框选中 WSL 会话后，左侧目录浏览、上传、下载、新建目录与删除照常可用，`scp` 输入框会禁用并提示直接用文件列表传输。

### lrzsz

在终端里直接运行：

```bash
sz /var/log/syslog      # 从远端下载（落盘到设置里的下载目录）
rz                      # 上传到远端（弹系统文件选择框）
```

远端需要装有 `lrzsz`。若没配置下载目录，`sz` 会弹出目录选择框。

### 设置

`Ctrl + ,` 或右上角齿轮打开。左侧按分组切换，右侧只显示当前分组，不用再滚一长页：

| 分组 | 内容 |
| --- | --- |
| 外观 | 主题、光标样式、字体、字号、行高、回滚行数 |
| 终端 | 历史记录开关与上限、选中即复制、关闭确认、收藏点击行为 |
| 传输 | lrzsz 的默认下载 / 上传目录 |
| 安全 | 主机指纹策略、凭证加密方式、已信任主机 |
| 同步 | GitHub 登录、Gist、凭证加密同步 |
| 关于 | 版本、平台、数据目录、仓库、检查更新 |

外观与行为改完点「保存设置」才生效（有改动时页脚提示，改过的分组 tab 上有小圆点，可一键还原）；
同步页的登录与开关是即时生效的，不受保存按钮影响。

### 快捷键

| 快捷键 | 动作 |
| --- | --- |
| `Ctrl + K` | 快速连接面板 |
| `Ctrl + T` | 新建主机 |
| `Ctrl + B` | 折叠 / 展开侧边栏 |
| `Ctrl + W` | 关闭当前会话 |
| `Ctrl + ,` | 设置 |
| `Alt + F` | 收藏夹面板 |
| `Alt + H` | 命令历史面板 |
| `Alt + M` | 批量执行面板 |
| `Alt + Shift + →` | 向右分屏（当前标签连同会话搬进新区块） |
| `Alt + Shift + ↓` | 向下分屏 |
| `Alt + Shift + W` | 关闭当前区块（标签并入相邻区块，会话不关） |
| 双击主机 | 连接 |
| 中键 / 双击标签 | 关闭会话 |

分屏也可以从状态栏的图标、区块标签栏右侧的按钮，或标签右键菜单「移到右侧 / 下方新分屏」发起。
区块还剩别的标签时，当前标签会被搬过去；只剩一个标签时新区块留空并提示选择连接。
分隔条可拖拽调整比例，双击回到对半。

标签分组：

- 把一个标签拖到另一个标签**正中间** → 自动成组（目标已有分组则并入）
- 拖到标签左右边缘 → 只调整顺序；拖到别的区块标签栏 → 搬到那块区块
- **双击组名** → 就地改名；单击组名或箭头 → 收起 / 展开
- 分组是运行期的临时归类，进程退出即消失；长期组织请用主机分组

终端内：

- 选中文本 → 右键复制；无选中 → 右键粘贴
- `Ctrl + Shift + C / V` 也可用（浏览器级剪贴板）

---

## 数据与安全

数据目录：`~/.terminal-fly`（可用环境变量 `TERMINAL_FLY_HOME` 覆盖）

| 文件 | 内容 |
| --- | --- |
| `config.json` | 偏好设置 |
| `hosts.json` | 主机列表 |
| `keys.json` | 密钥元数据（**不含私钥**） |
| `favorites.json` | 收藏目录与命令 |
| `history.json` | 命令历史 |
| `known_hosts.json` | 已信任的主机指纹 |
| `secrets.json` | 加密后的密码 / 私钥 / passphrase |
| `credential.salt` | 非 Windows 的 KDF 盐值（**需与 secrets.json 一起备份**） |
| `credential.key` | 非 Windows 实际生效的 AES 密钥，0600（**需与 secrets.json 一起备份**） |
| `sync_state.json` | GitHub 同步状态：最后成功时间、Gist ID、ETag、基准哈希、限流恢复时间、删除标记 |
| `sync_base.json` | 三方合并用的上一轮快照（含加密凭证密文） |

同步口令保存在 `secrets.json` 的 `sync/passphrase` 键，只在本机解密使用，不随 Gist 上传。

安全要点：

- 密码与私钥**只**存在于 `secrets.json`，且经 DPAPI（Windows）或 AES-256-GCM 加密；本地 WSL 主机不保存任何凭证
- 主机指纹变化会直接拒绝连接并提示，可在“设置 → 安全”里清除某台主机的指纹
- 非 Windows 首次成功解密凭证后会把生效密钥写入 `credential.key`，以后主机名、用户或启动方式变化都不会导致私钥读不出来
- 备份迁移时，`secrets.json` 必须与 `credential.salt`、`credential.key` 一起保存；跨机器迁移请重新填写密码
- 所有配置走 JSON 原子写，进程被杀不会留下半个文件
- GitHub 同步使用设备码授权与私有 Gist，默认只上传主机 / 分组 / 收藏 / 命令与密钥元数据；命令历史与已知主机指纹永不上传
- access token / refresh token 只存在本机凭证库；过期的 token 会在到期前自动轮换，401 时刷新重试。旧版本登录没有保存 refresh token，升级后若报 401 重新登录一次即可
- 同步只在启动时和本地同步数据改动时发生，不做空闲轮询；本地没变时用条件请求读 Gist（304 不计配额），触发 GitHub 限流后会在设置页显示恢复时间并在窗口内自动跳过请求
- 在「设置 → GitHub 同步 → 凭证同步」设置口令并打开开关后，主机密码 / 私钥 / passphrase 会经 PBKDF2-SHA256 + AES-256-GCM 加密后再上传；口令不上传，其他设备需输入同一口令才能解密。口令错误时远端密文原样保留
- 同步口令也存于本机加密凭证库；忘记口令无法恢复，只能关闭凭证同步并重新填写密码与私钥
- OAuth Client ID 属于公开值，可安全固定在客户端；Client Secret 不参与本项目的设备码流程。配置方法见 [`docs/github-oauth.md`](./docs/github-oauth.md)

> 非 Windows 平台若未设置 `TERMINAL_FLY_MASTER_KEY`，会退化为本机派生密钥，
> 能防随手翻看但挡不住拿到同机同用户的攻击者。生产环境请显式设置该变量。
> 老版本数据没有 `credential.key` 时，升级后第一次成功读取凭证会自动补齐；
> 如果盐值已丢失且没有密钥文件，程序会明确报错，不会用新盐把旧密文锁死。

---

## 常见问题

**连接失败，提示认证失败？**
检查用户名、密码/密钥是否正确；密钥认证时确认远端 `~/.ssh/authorized_keys` 里有对应公钥，且 `~/.ssh` 权限为 `700`、`authorized_keys` 为 `600`。

**提示主机指纹变化？**
通常是服务端重装了系统或换了密钥。确认无误后，到“设置 → 安全 → 已信任的主机”清除该主机指纹，重新连接即可。

**`rz` / `sz` 没反应？**
确认远端安装了 `lrzsz`（`which rz`）。如果远端是 busybox 环境，可能只支持 `rz` 不支持 `sz`。

**终端是空白的？**
极少见，通常与远端 shell 配置有关。试试在主机高级选项里把终端类型改成 `xterm` 或 `vt100`。

**连本地 WSL 提示「当前平台不支持 WSL」或找不到发行版？**
WSL 主机仅 Windows 可用，需 Windows 10 1809 及以上并已安装至少一个发行版（可运行 `wsl --list --quiet` 确认）。发行版被注销或同步到了没有同名发行版的机器时，在主机设置里重新选择即可；若已安装 WSL 但列表为空，点发行版下拉右侧的刷新按钮。

**能连 Linux，但 Windows Server 连不上？**
Windows 的 OpenSSH 默认 shell 是 `cmd.exe`，PTY 行为与 Linux 略有差异。如果遇到问题，可把终端类型改为 `xterm` 再试。

**同一台机器开多个标签，会不会重复认证？**
不会。同一主机的会话共享一条 SSH 连接，只是各自开一个 PTY。

**双击图标提示“已经在运行”？**
程序只允许一个实例：第二次启动会被拦下，并把已经在运行的窗口带到前台。没看到窗口就去右下角托盘区找；想彻底退出请用托盘菜单里的“退出”，直接关窗口只是收进托盘。

**为什么安装时会弹 UAC？**
Windows 安装包采用与 `db-fly` 相同的 per-machine 方式：请求管理员权限，安装到 `Program Files` 并写入 HKLM 卸载信息。安装目录只给当前用户授予修改权限，方便后续静默更新；安装完成启动的应用仍是普通用户权限。

**配置能同步到另一台电脑吗？**
可以。在「设置 → GitHub 同步」登录后会静默同步到自己的私有 Gist，状态栏显示最后一次同步成功时间；主机、分组、收藏、命令与密钥元数据会合并（删除操作也会同步到其他设备）。同步在启动时和本地数据改动时自动进行，没有空闲轮询；另一台设备的改动会在它下次同步时上传，本机下次启动或改动时拉回。若要连密码与私钥一起迁移，在设置页设置一个同步口令并打开「同步主机密码」「同步密钥」两个开关，再在另一台设备输入同一口令即可；凭证在上传前加密，命令历史始终不上传。没有登录 GitHub 时，仍然可以拷贝 `~/.terminal-fly`，但 `secrets.json` 绑定系统用户，换机后需要重新填写密码与 passphrase。Client ID 配置见 [`docs/github-oauth.md`](./docs/github-oauth.md)。

---

## 项目结构

<p align="center">
  <img src="docs/images/architecture.png" alt="terminal-fly 分层架构：前端 → 桥接 → 应用服务 → 领域模型 → 基础设施" width="100%" />
</p>

```
cmd/terminal-fly-gui/     Wails 入口（窗口、托盘、更新装配）
internal/domain/          实体与错误码
internal/app/             应用服务（用例编排）
internal/bridge/          前端 JSON 门面
internal/sshx/            SSH 拨号、PTY 会话、SFTP、密钥、scp 解析
internal/wslx/            Windows 本地 WSL：发行版探测、ConPTY 会话、tar 管道文件传输
internal/termio/          SSH 与 WSL 共用的终端输出合批
internal/platform/        配置仓储、JSON 原子写、凭证加密、单实例锁
internal/selfupdate/      GitHub Release 更新配置
frontend/                 Vue 3 + Pinia + xterm.js
build/                    构建脚本与 Windows / macOS 资源
docs/images/              README 配图（SVG 源文件在 src/）
```

常用命令：

```bash
go build ./...                      # 编译全部
go test ./internal/...              # 单元测试
go vet ./internal/...               # 静态检查
cd frontend && npm run typecheck    # 前端类型检查
```

架构与业务设计的完整说明见 [`project.md`](./project.md)；GitHub 登录 / 同步的 Client ID 配置见 [`docs/github-oauth.md`](./docs/github-oauth.md)。

### 发布

```bash
git tag v1.0.9
git push origin v1.0.9
```

GitHub Actions 会自动跑测试、构建 Windows exe 与安装包、构建 macOS dmg，生成 `checksums.txt` 并发布 Release；已安装的客户端会在下次检查时收到更新。

> 打错标签需要撤回时：`git push origin :v1.0.9` 删除远端标签，再本地 `git tag -d v1.0.9`。

---

## 参与贡献

欢迎 Issue 和 PR。提交前请确认：

- `go vet ./internal/...` 与 `go test ./internal/...` 通过
- 前端改动跑一遍 `npm run typecheck`
- 新增行为请补测试，尤其是 `internal/app` 与 `internal/sshx` 里的边界情况
- 提交信息说清楚“改了什么、为什么”

报 Bug 时附上系统版本、客户端版本，以及连接日志里的失败阶段，能省掉不少来回。

如果这个项目对你有用，点个 **Star** 是最实在的支持。

---

## 许可证

本项目基于 [MIT License](./LICENSE) 开源，Copyright (c) 2026 terminal-fly contributors。

简单说：

- 可以自由使用、修改、分发，包括商业用途
- 分发时需保留版权声明与许可证全文
- 软件按“现状”提供，不附带任何担保

第三方依赖各自的许可证见 `go.mod` 与 `frontend/package.json`。
