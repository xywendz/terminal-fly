# terminal-fly

一个轻量的 SSH 桌面客户端：主机与密钥管理、命令历史与收藏夹、SCP/SFTP 传输，
以及终端内直接可用的 `rz` / `sz`。

基于 **Go + Wails v3 + Vue 3 + xterm.js**，Windows 下单文件 exe 约 16 MB，
支持从 GitHub Release 自动更新。

---

## 特性

- **主机管理** —— 分组、标签、搜索、标识色、备注；双击即连；`ProxyCommand` 支持
- **密码与密钥** —— 密码/私钥/passphrase 走系统级加密（Windows DPAPI / 其它平台
  AES-256-GCM）；内置密钥生成（ED25519 / RSA / ECDSA）、导入、导出、指纹查看
- **主机指纹校验** —— 默认 TOFU：首次信任并记录，之后指纹变化直接拒绝连接
- **命令历史** —— 终端里执行过的命令自动入库，可按命令或主机搜索、一键重放/收藏
- **命令收藏夹** —— 多级目录分类，点击可"插入不执行"或"直接执行"，记录使用次数
- **文件传输** —— 可视化远端目录浏览 + 上传/下载，进度与速度实时可见，可单独取消
- **scp 命令** —— 支持 `scp -r -P 2222 ./dist user@host:/var/www` 风格命令
- **lrzsz** —— 在终端里直接 `rz` / `sz`，无需另装工具
- **多标签终端** —— 同一主机的多个会话共享一条 SSH 连接，省去重复认证
- **自动更新** —— 启动检查 + 每 6 小时轮询 + 手动检查，SHA256 校验后自动替换

---

## 快速开始

### 安装

从 [Releases](../../releases) 下载：

| 文件 | 用途 |
| --- | --- |
| `terminal-fly-setup-windows-amd64.exe` | 安装包（推荐，创建快捷方式与卸载项） |
| `terminal-fly-gui-windows-amd64.zip` | 免安装，解压即用（也是自动更新使用的包） |

首次启动会自动检查更新。

### 从源码构建

前置：Go 1.26+、Node.js 20+、Wails v3 CLI、NSIS（可选，仅安装包需要）。

```powershell
go install github.com/wailsapp/wails/v3/cmd/wails3@v3.0.0

git clone <repo> terminal-fly
cd terminal-fly
cd frontend; npm install; cd ..

pwsh -File build/gui.ps1
```

产物在 `dist/`：`terminal-fly-gui.exe`、`terminal-fly-setup-windows-amd64.exe`。

> Wails v3 在 Windows 上后端是纯 Go，`CGO_ENABLED=0` 即可构建，**不需要 MinGW**。

### 开发模式

```bash
# 终端 A：前端热更新
cd frontend && npm run dev

# 终端 B：后端（wails3 会把 dev server 挂到窗口里）
wails3 dev
```

---

## 使用说明

### 添加主机

点击侧边栏右上角 `+`（或 `Ctrl + T`）。填写地址、端口、用户名后选择认证方式：

- **密码** —— 密码加密保存在本地凭证库，不写入 `hosts.json`
- **密钥** —— 从密钥管理里选一个；若私钥带 passphrase 可一并保存
- **交互式** —— keyboard-interactive，常见于 OTP / 双因素场景
- **SSH Agent** —— 使用本机 agent（Windows 暂不支持，会提示改用密钥）

点"测试连接"可以在保存前验证配置。

### 密钥管理

侧边栏底部钥匙图标进入。支持：

- **生成** —— ED25519（推荐）/ RSA 2048 / RSA 4096 / ECDSA P-256，可设 passphrase
- **导入** —— 粘贴或从文件读取 OpenSSH / PEM 私钥
- **导出** —— 复制公钥到剪贴板；查看私钥明文需二次确认
- **删除** —— 仍被主机引用的密钥不允许删除

把公钥追加到远端 `~/.ssh/authorized_keys` 也可以用：

```
ssh-copy-id -i <公钥文件> user@host
```

### 命令历史

终端里敲回车时自动记录（可在设置中关闭）。历史面板支持搜索、插入、执行、
收藏、删除、清空。

> 说明：历史来自本地输入缓冲。用上方向键召回或 Tab 补全的那一行无法可靠还原，
> 因此不会记录——宁缺毋滥。

### 收藏夹

按目录组织常用命令。同一目录内名称唯一，删除目录时其中的命令会回到"未分类"
而不会被删除。

点击行为可在设置里切换：

- **插入到终端**（默认）—— 适合需要改参数的命令
- **直接执行** —— 适合 `df -h`、`uptime` 这类固定命令

### 文件传输

侧边栏底部"传输"进入。左侧浏览远端目录（双击进入、勾选后可批量下载/删除），
右侧是 `scp` 命令输入框与任务列表。

```
scp -r ./dist root@192.168.1.10:/var/www      # 上传
scp root@192.168.1.10:/var/log/app.log ./logs # 下载
```

`Ctrl + Enter` 执行。命令里的 `user@host` 会自动匹配已保存的主机配置。

### lrzsz

在终端里直接运行：

```bash
sz /var/log/syslog      # 从远端下载（落盘到设置里的下载目录）
rz                      # 上传到远端（弹系统文件选择框）
```

远端需要装有 `lrzsz`。若没配置下载目录，`sz` 会弹出目录选择框。

### 快捷键

| 快捷键 | 动作 |
| --- | --- |
| `Ctrl + K` | 快速连接面板 |
| `Ctrl + T` | 新建主机 |
| `Ctrl + W` | 关闭当前会话 |
| `Ctrl + ,` | 设置 |
| 双击主机 | 连接 |
| 中键 / 双击标签 | 关闭会话 |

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

安全要点：

- 密码与私钥**只**存在于 `secrets.json`，且经 DPAPI（Windows）或 AES-256-GCM 加密
- 主机指纹变化会直接拒绝连接并提示，可在"设置 → 安全"里清除某台主机的指纹
- 备份迁移时，`secrets.json` 只能被同一系统用户解密；跨机器迁移请重新填写密码

> 非 Windows 平台若未设置 `TERMINAL_FLY_MASTER_KEY`，会退化为本机派生密钥，
> 能防随手翻看但挡不住拿到同机同用户的攻击者。生产环境请显式设置该变量。

---

## 常见问题

**连接失败，提示认证失败？**
检查用户名、密码/密钥是否正确；密钥认证时确认远端 `~/.ssh/authorized_keys`
里有对应公钥，且 `~/.ssh` 权限为 `700`、`authorized_keys` 为 `600`。

**提示主机指纹变化？**
通常是服务端重装了系统或换了密钥。确认无误后，到"设置 → 安全 → 已信任的主机"
清除该主机指纹，重新连接即可。

**`rz` / `sz` 没反应？**
确认远端安装了 `lrzsz`（`which rz`）。如果远端是 busybox 环境，可能只支持
`rz` 不支持 `sz`。

**终端是空白的？**
极少见，通常与远端 shell 配置有关。试试在主机高级选项里把终端类型改成
`xterm` 或 `vt100`。

**能连 Linux，但 Windows Server 连不上？**
Windows 的 OpenSSH 默认 shell 是 `cmd.exe`，PTY 行为与 Linux 略有差异。
如果遇到问题，可把终端类型改为 `xterm` 再试。

---

## 开发

```
cmd/terminal-fly-gui/     Wails 入口（窗口、托盘、更新装配）
internal/domain/          实体与错误码
internal/app/             应用服务（用例编排）
internal/bridge/          前端 JSON 门面
internal/sshx/            SSH 拨号、PTY 会话、SFTP、密钥、scp 解析
internal/platform/        配置仓储、JSON 原子写、凭证加密
internal/selfupdate/      GitHub Release 更新配置
frontend/                 Vue 3 + Pinia + xterm.js
build/                    构建脚本与 Windows 资源
```

常用命令：

```bash
go build ./...                      # 编译全部
go test ./internal/...              # 单元测试
go vet ./internal/...               # 静态检查
cd frontend && npm run typecheck    # 前端类型检查
```

架构与业务设计的完整说明见 [`project.md`](./project.md)。

### 发布

```bash
git tag v1.0.0
git push origin v1.0.0
```

GitHub Actions 会自动构建 Windows exe 与安装包，生成 `checksums.txt` 并发布
Release；已安装的客户端会在下次检查时收到更新。

---

## 许可证

MIT

## 开发
-- 删除远程tag
git push origin :v1.0.3