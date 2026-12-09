# GitHub OAuth Client ID 配置说明

本文说明 terminal-fly 的 GitHub 登录 / 数据同步所使用的 Client ID 能否写进项目、如何固定，以及注册 OAuth App 时的注意事项。

## 结论：可以固定，但只能固定 Client ID

**可以**：GitHub OAuth App 的 Client ID 是公开标识符，OAuth 2.0 设计上就允许它出现在桌面客户端、CLI 工具甚至公开源码里。把它固定在项目中后，最终用户不需要配置任何环境变量。

**不可以**：Client Secret 绝不能写进源码、构建脚本、截图或提交记录。本项目使用 GitHub Device Flow（设备码流程），按 GitHub 官方文档该流程**不需要** `client_secret`，因此当前实现完全没有用到 Secret。

> 安全边界：别人拿到 Client ID 后，可以用你的应用名发起设备码授权请求，但无法绕过用户在 `github.com/login/device` 上的确认，也拿不到已登录用户的 token。风险主要是“冒用应用名”而非“直接窃取凭证”。

## 创建 OAuth App

1. 打开 GitHub → 右上角头像 → **Settings** → **Developer settings** → **OAuth apps** → **New OAuth App**。
2. 按下面填写：

   | 字段 | 建议值 | 说明 |
   | --- | --- | --- |
   | Application name | `terminal-fly` 或你的分叉名 | 用户授权页会看到这个名字，请取可识别的名称 |
   | Homepage URL | `https://github.com/xywendz/terminal-fly` | 填项目主页；分叉请填自己的仓库地址 |
   | Application description | 可选 | 用户授权页可见 |
   | Authorization callback URL | `http://localhost` | Device Flow 不使用回调，但 GitHub 要求必填 |

3. **必须勾选 `Enable Device Flow`**。未勾选时 GitHub 会返回 `device_flow_disabled`，登录无法开始。
4. 如果 **`Expire user access tokens`** 可选，勾选与否都可以：当前实现已保存 token 端点返回的 `refresh_token` 与 `expires_in`，会在到期前 2 分钟主动轮换；401 时也会刷新并重试一次。
   > GitHub 已宣布：从 **2027-01-05** 起，新注册的 GitHub.com OAuth App / GitHub App 将只支持会过期的用户 access token（通常 8 小时，refresh token 六个月未使用失效）。本项目已支持该模式，无需为此重新注册应用。
5. 点击 **Register application**，复制页面上的 **Client ID**（不是 Client Secret）。

官方参考：

- [Creating an OAuth app](https://docs.github.com/en/apps/oauth-apps/building-oauth-apps/creating-an-oauth-app)
- [Authorizing OAuth apps — Device flow](https://docs.github.com/en/apps/oauth-apps/building-oauth-apps/authorizing-oauth-apps#device-flow)

## 固定到项目中（推荐）

打开 `internal/platform/github/oauth.go`，把 `BundledClientID` 改成你的 Client ID：

```go
const (
    // BundledClientID 是随二进制分发的 OAuth App Client ID。
    // Client ID 按 OAuth 设计属于公开值，可以直接固定在源码里；
    // Client Secret 绝不能写入仓库。
    BundledClientID = "Ov23liXXXXXXXXXXXX" // 替换成你的 Client ID
)
```

然后正常构建即可，最终用户无需设置任何环境变量：

```powershell
pwsh -File build/gui.ps1
```

或者在 macOS 上：

```bash
bash build/gui.sh
```

`ClientID` 变量默认取 `BundledClientID`；构建脚本仍可通过 `-ldflags -X` 覆盖它，因此分叉维护者可以不改源码，只用自己的 ID 构建。

## 覆盖优先级

从高到低：

1. `OAuthClient.ClientID`：代码内部显式指定（主要用于测试）。
2. 运行时环境变量 `TERMINAL_FLY_GITHUB_CLIENT_ID`：便于临时验证或企业分发覆盖。
3. 构建时 `-ldflags` 注入的 `github.com/xywendz/terminal-fly/internal/platform/github.ClientID`：构建脚本在检测到 `TERMINAL_FLY_GITHUB_CLIENT_ID` 时自动注入。
4. `BundledClientID`：源码中的默认值。

常见的两种工作方式：

```powershell
# 方式 A：源码固定，构建命令保持简单（推荐给官方构建）
# 先编辑 BundledClientID，然后：
pwsh -File build/gui.ps1
```

```powershell
# 方式 B：不改源码，构建时注入
$env:TERMINAL_FLY_GITHUB_CLIENT_ID = "Ov23liXXXXXXXXXXXX"
pwsh -File build/gui.ps1
```

## 验证

```bash
go test ./internal/platform/github/...
go build ./...
```

启动应用后：

1. 打开 **设置 → GitHub 同步**，点击登录。
2. 界面显示 `github.com/login/device` 与验证码，浏览器打开该地址并输入验证码。
3. 授权页显示你在 OAuth App 中填写的 Application name，并请求 `gist` 权限。
4. 授权成功后，设置页显示 GitHub 登录名与最后一次同步成功时间。

## 权限与数据范围

- 本项目只申请 `gist` scope，用于读写一个私有 Gist（`terminal-fly-sync.json`）。
- 注意：`gist` scope 覆盖账号下**所有** Gist，不只是同步用的那一个；授权页会明确展示该权限。
- 同步载荷只包含主机、分组、收藏、命令与密钥**元数据**；密码、私钥、命令历史不同步。
- access token、refresh token 与到期时间经系统凭证库加密保存（键 `oauth/github/access_token`、`oauth/github/refresh_token`、`oauth/github/access_token_expires_at`），均不写入 Gist；Gist ID、最后成功时间与 ETag 保存在本地 `sync_state.json`。
- token 轮换规则：到期前 2 分钟自动刷新；GitHub 返回 401（Bad credentials）时刷新并重试一次。刷新会使旧 refresh token 立即失效，因此新值会覆盖旧值。refresh token 失效或不存在时会清理本机授权，界面回到未登录状态并提示重新登录。

> 升级提示：旧版本登录时没有保存 refresh token。若升级后同步报 401，只需在设置页重新登录一次，后续即可自动续期。

## 并发写入说明

GitHub 的 Gist PATCH 接口**不支持** `If-Match` 等条件请求头；携带时会返回 HTTP 400：

```text
Conditional request headers are not allowed in unsafe requests unless supported by the endpoint
```

当前实现改为：写入前重新读取 Gist 并校验 ETag，若发现远端已变化则重新合并后再写；PATCH 请求本身不带条件头。校验与写入之间仍有极小竞态窗口，但不会再被 GitHub 拒绝。

## 故障排查

| 现象 | 原因 / 处理 |
| --- | --- |
| `未配置 GitHub OAuth Client ID` | `BundledClientID` 仍为空；按上文填入，或设置 `TERMINAL_FLY_GITHUB_CLIENT_ID` |
| `device_flow_disabled` | OAuth App 没有勾选 **Enable Device Flow** |
| `Conditional request headers are not allowed in unsafe requests` | 旧版本客户端在 Gist PATCH 上发送了 `If-Match`；升级到当前版本即可 |
| `expired_token` | 设备码超过 15 分钟；重新点击登录获取新码 |
| `access_denied` | 用户在浏览器点取消；重新登录即可 |
| `slow_down` | 轮询过快；应用会自动按 GitHub 返回的 interval 退避 |
| 登录成功但同步报 401 | 新版本会自动刷新 token 并重试；若本机没有 refresh token（旧版本登录）或它已过期，会提示重新登录，照做即可 |
| `bad_refresh_token` / 反复提示"GitHub 授权已过期" | refresh token 六个月未使用已失效，重新走一次设备码登录 |
| 浏览器已完成授权但应用仍停在验证码界面 | 已修复：后端在无进行中授权但已有 token 时幂等返回成功，前端订阅状态事件并会在重开设置页时恢复轮询；升级到当前版本即可 |

## 分叉与二次分发

- 推荐在源码里保留空的 `BundledClientID`，由维护者用自己的 OAuth App 通过环境变量构建，避免多个分叉共用同一个应用名。
- 如果固定了 Client ID，请同时把 Application name / Homepage URL 改成你自己的，避免用户混淆。
- 如果怀疑 Client ID 被滥用，无法“轮换”同一个 ID；请新建 OAuth App 得到新 ID，更新 `BundledClientID` 后发布新版本。
- 若误提交了 Client Secret，立即在 GitHub OAuth App 页面重置 Secret，并清理提交历史。
