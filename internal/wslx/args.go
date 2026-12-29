package wslx

import (
	"strings"

	"github.com/xywendz/terminal-fly/internal/domain"
)

// buildLaunchArgs 返回传给 wsl.exe 的参数（不含可执行文件本身）：
//
//	-d <distro> [-u <user>] --cd <dir>
//
// 不带命令时 wsl.exe 启动发行版默认 shell（尊重用户在 /etc/passwd 里的登录 shell）。
func buildLaunchArgs(distro, user, dir string) ([]string, error) {
	if err := ValidateLaunch(distro, user, dir); err != nil {
		return nil, err
	}
	args := []string{"-d", strings.TrimSpace(distro)}
	if u := strings.TrimSpace(user); u != "" {
		args = append(args, "-u", u)
	}
	args = append(args, "--cd", NormalizeDir(dir))
	return args, nil
}

// buildExecArgs 返回以 --exec 执行指定命令的参数（不经过默认 shell）。
func buildExecArgs(distro, user, dir string, command ...string) ([]string, error) {
	args, err := buildLaunchArgs(distro, user, dir)
	if err != nil {
		return nil, err
	}
	if len(command) == 0 {
		return nil, domain.NewError(domain.CodeInvalid, "缺少要执行的命令", nil)
	}
	args = append(args, "--exec")
	args = append(args, command...)
	return args, nil
}

// buildCommandLine 把可执行文件与参数拼成 CreateProcess 可用的命令行。
// 每个参数都按 CommandLineToArgvW 的规则做引号转义。
func buildCommandLine(exe string, args []string) string {
	parts := make([]string, 0, len(args)+1)
	parts = append(parts, quoteWinArg(exe))
	for _, a := range args {
		parts = append(parts, quoteWinArg(a))
	}
	return strings.Join(parts, " ")
}

// quoteWinArg 给单个参数加引号：
//   - 空串 → `""`；
//   - 不含空白与引号 → 原样返回；
//   - 否则整体加双引号：引号前的反斜杠按 2n+1 加倍并转义引号，结尾反斜杠加倍。
func quoteWinArg(s string) string {
	if s == "" {
		return `""`
	}
	if !strings.ContainsAny(s, " \t\n\v\"") {
		return s
	}
	var b strings.Builder
	b.WriteByte('"')
	backslashes := 0
	for _, r := range s {
		switch r {
		case '\\':
			backslashes++
		case '"':
			b.WriteString(strings.Repeat(`\`, 2*backslashes+1))
			b.WriteByte('"')
			backslashes = 0
		default:
			if backslashes > 0 {
				b.WriteString(strings.Repeat(`\`, backslashes))
				backslashes = 0
			}
			b.WriteRune(r)
		}
	}
	if backslashes > 0 {
		b.WriteString(strings.Repeat(`\`, 2*backslashes))
	}
	b.WriteByte('"')
	return b.String()
}
