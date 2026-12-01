package sshx

import (
	"regexp"
	"strings"

	"github.com/xywendz/terminal-fly/internal/domain"
)

// ScpSpec 是解析后的 scp 命令。
type ScpSpec struct {
	Recursive bool
	Sources   []string
	Dest      string
	// Upload 为 true 表示本地 → 远端，false 表示远端 → 本地。
	Upload bool
	// Remote 是被访问的远端规格（含用户名/端口信息）。
	Remote RemoteSpec
	// RemotePath 是远端路径（上传时为目录/文件名，下载时为源路径）。
	RemotePath string
	// LocalPath 是本地路径。
	LocalPath string
}

// RemoteSpec 是 user@host:port 形式的远端定位。
type RemoteSpec struct {
	User string
	Host string
	Port int
}

// remotePattern 匹配 user@host:path；host 部分不允许包含 / \ 或空格。
var remotePattern = regexp.MustCompile(`^(?:([^@/\\:\s]+)@)?([^/\\:\s]+):(.+)$`)

// SplitRemoteSpec 判断并拆分远端规格。Windows 盘符（C:\path）不会被误判。
func SplitRemoteSpec(s string) (RemoteSpec, string, bool) {
	m := remotePattern.FindStringSubmatch(s)
	if m == nil {
		return RemoteSpec{}, "", false
	}
	user, host, p := m[1], m[2], m[3]
	// 单字母 host 且后面是 Windows 路径分隔符时，视为本地盘符。
	if len(host) == 1 && (strings.HasPrefix(p, "\\") || strings.HasPrefix(p, "/")) {
		if isAlpha(host) {
			return RemoteSpec{}, "", false
		}
	}
	return RemoteSpec{User: user, Host: host}, p, true
}

func isAlpha(s string) bool {
	if len(s) != 1 {
		return false
	}
	c := s[0]
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// ParseScpCommand 解析一行 scp 命令。
//
// 支持的形态（与 OpenSSH scp 的常用子集一致）：
//
//	scp [-r] [-P 端口] 本地文件 user@host:/远端/路径
//	scp [-r] user@host:/远端/路径 本地目录
func ParseScpCommand(line string) (ScpSpec, error) {
	tokens, err := splitArgs(line)
	if err != nil {
		return ScpSpec{}, err
	}
	if len(tokens) == 0 {
		return ScpSpec{}, domain.NewError(domain.CodeInvalid, "命令为空", nil)
	}
	if !strings.EqualFold(tokens[0], "scp") {
		return ScpSpec{}, domain.NewError(domain.CodeInvalid, "命令必须以 scp 开头", nil)
	}
	tokens = tokens[1:]

	spec := ScpSpec{}
	port := 0
	var positional []string

	for i := 0; i < len(tokens); i++ {
		t := tokens[i]
		if !strings.HasPrefix(t, "-") || t == "-" {
			positional = append(positional, t)
			continue
		}
		switch {
		case strings.Contains(t, "r") || strings.Contains(t, "R"):
			spec.Recursive = true
		case strings.HasPrefix(t, "-P"):
			val := strings.TrimPrefix(t, "-P")
			if val == "" {
				i++
				if i >= len(tokens) {
					return ScpSpec{}, domain.NewError(domain.CodeInvalid, "-P 缺少端口号", nil)
				}
				val = tokens[i]
			}
			p, perr := atoiSafe(val)
			if perr != nil {
				return ScpSpec{}, domain.NewError(domain.CodeInvalid, "-P 端口号无效: "+val, perr)
			}
			port = p
		case strings.HasPrefix(t, "-i"):
			// 密钥由主机配置统一管理，这里只吞掉参数保持兼容。
			if strings.TrimPrefix(t, "-i") == "" {
				i++
			}
		case t == "-q", t == "-v", t == "-C", t == "-p", t == "-T", t == "-B":
			// 兼容标志，无实际影响。
		default:
			return ScpSpec{}, domain.Errorf(domain.CodeInvalid, "不支持的 scp 选项: %s", t)
		}
	}

	if len(positional) < 2 {
		return ScpSpec{}, domain.NewError(domain.CodeInvalid,
			"scp 至少需要一个源和一个目标，例如：scp ./a.txt user@host:/tmp/", nil)
	}
	spec.Dest = positional[len(positional)-1]
	spec.Sources = positional[:len(positional)-1]

	destRemote, destPath, destIsRemote := SplitRemoteSpec(spec.Dest)
	// 源必须同向：要么全部本地，要么全部远端（与 scp 语义一致）。
	var (
		remote        RemoteSpec
		remoteCount   int
		localSources  []string
		remoteSources []string
	)
	for _, s := range spec.Sources {
		if rs, p, ok := SplitRemoteSpec(s); ok {
			remoteCount++
			if remoteCount == 1 {
				remote = rs
			}
			remoteSources = append(remoteSources, p)
		} else {
			localSources = append(localSources, s)
		}
	}

	switch {
	case destIsRemote && remoteCount == 0:
		spec.Upload = true
		spec.Remote = destRemote
		spec.RemotePath = destPath
		spec.LocalPath = spec.Sources[0]
		if len(spec.Sources) > 1 {
			// 多源上传：远端必须是目录，由调用方展开。
			spec.LocalPath = ""
			spec.Sources = localSources
		}
	case !destIsRemote && remoteCount == len(spec.Sources):
		spec.Upload = false
		spec.Remote = remote
		if len(remoteSources) == 1 {
			spec.RemotePath = remoteSources[0]
		}
		spec.LocalPath = spec.Dest
		spec.Sources = remoteSources
	case destIsRemote && remoteCount > 0:
		return ScpSpec{}, domain.NewError(domain.CodeInvalid, "远端到远端复制不受支持", nil)
	default:
		return ScpSpec{}, domain.NewError(domain.CodeInvalid,
			"源与目标必须一个是本地、一个是远端（user@host:/path）", nil)
	}

	if port > 0 {
		spec.Remote.Port = port
	}
	if spec.Remote.Host == "" {
		return ScpSpec{}, domain.NewError(domain.CodeInvalid, "无法识别远端主机，请使用 user@host:/path 形式", nil)
	}
	return spec, nil
}

// splitArgs 按空格拆分命令行，支持单/双引号包裹含空格的路径。
func splitArgs(line string) ([]string, error) {
	var (
		out     []string
		current strings.Builder
		quote   rune
		has     bool
	)
	for _, r := range strings.TrimSpace(line) {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				current.WriteRune(r)
			}
		case r == '\'' || r == '"':
			quote = r
			has = true
		case r == ' ' || r == '\t':
			if has || current.Len() > 0 {
				out = append(out, current.String())
				current.Reset()
				has = false
			}
		default:
			current.WriteRune(r)
			has = true
		}
	}
	if quote != 0 {
		return nil, domain.NewError(domain.CodeInvalid, "命令中的引号未闭合", nil)
	}
	if has || current.Len() > 0 {
		out = append(out, current.String())
	}
	return out, nil
}

func atoiSafe(s string) (int, error) {
	if s == "" {
		return 0, domain.NewError(domain.CodeInvalid, "空数字", nil)
	}
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, domain.NewError(domain.CodeInvalid, "非数字: "+s, nil)
		}
		n = n*10 + int(r-'0')
		if n > 65535 {
			return 0, domain.NewError(domain.CodeInvalid, "端口超出范围", nil)
		}
	}
	return n, nil
}
