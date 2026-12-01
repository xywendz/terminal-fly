package selfupdate

import "github.com/wailsapp/wails/v3/pkg/updater"

// builtinWindowCSS 在内置更新窗口模板之后追加，用于压缩"检查中/已是最新/出错"
// 这几种紧凑状态的留白，并让较长的错误信息可以滚动而不被裁掉。
const builtinWindowCSS = `
:root {
  --bg: #f6f7f9;
  --surface: #ffffff;
  --surface-2: #eef1f5;
  --border: #dfe3ea;
  --accent: #0d9488;
  --accent-dim: rgba(13, 148, 136, .14);
  --radius: 10px;
  --radius-sm: 6px;
}
@media (prefers-color-scheme: dark) {
  :root {
    --bg: #171a1d;
    --surface: #20252a;
    --surface-2: #2a3037;
    --border: #363d46;
    --accent: #2dd4bf;
    --accent-dim: rgba(45, 212, 191, .16);
  }
}
body { font-size: 12.5px; }
.u { position: relative; padding: 14px 16px; gap: 10px; }
.u__icon { width: 38px; height: 38px; border-radius: 10px; font-size: 21px; }
.u__title { font-size: 15px; }
.u__subtitle { font-size: 11.5px; }
.u__notes { padding: 10px 12px; font-size: 12px; }
.u__error {
  max-height: 88px;
  overflow-y: auto;
  overflow-wrap: anywhere;
  line-height: 1.5;
  padding: 8px 10px;
  font-size: 11.5px;
}
.u[data-state="checking"],
.u[data-state="up-to-date"],
.u[data-state="error"] { padding: 10px 12px; gap: 7px; }
.u[data-state="error"] { padding-bottom: 50px; }
.u[data-state="error"] .u__footer {
  position: absolute;
  left: 0; right: 0; bottom: 0;
  padding: 6px 12px 8px;
  border-top: 1px solid var(--border);
  background: var(--bg);
  justify-content: flex-end;
  gap: 6px;
}
`

func builtinWindow() *updater.BuiltinWindow {
	return &updater.BuiltinWindow{
		CSS: builtinWindowCSS,
		Options: updater.WindowOptions{
			Title: "terminal-fly 软件更新",
		},
	}
}
