//go:build windows

package wslx

import (
	"context"
	"sort"
	"strings"

	"golang.org/x/sys/windows/registry"

	"github.com/xywendz/terminal-fly/internal/domain"
)

const lxssKeyPath = `Software\Microsoft\Windows\CurrentVersion\Lxss`

// Probe 枚举本机已安装的 WSL 发行版并判断 WSL 是否可用。
//
// 以 `wsl.exe --list --quiet` 为主数据源（官方接口，反映 WSL 实际认可的发行版），
// 注册表只用来补齐版本号与默认标记，读取失败可无感降级。
func Probe() Status {
	exe, err := wslExe()
	if err != nil {
		return Status{Available: false, Reason: domain.MessageOf(err), Distros: []Distro{}}
	}
	res, err := runExe(context.Background(), probeTimeout, exe, "--list", "--quiet")
	if err != nil {
		return Status{Available: false, Reason: "WSL 不可用：" + domain.MessageOf(err), Distros: []Distro{}}
	}
	if res.code != 0 {
		reason := "WSL 不可用：" + failureMessage(res)
		if len(res.stderr) == 0 && len(res.stdout) == 0 {
			reason = "未安装任何 WSL 发行版，请先执行 wsl --install"
		}
		return Status{Available: false, Reason: reason, Distros: []Distro{}}
	}
	names := parseDistroNames(res.stdout)
	if len(names) == 0 {
		return Status{Available: false, Reason: "未安装任何 WSL 发行版，请先执行 wsl --install", Distros: []Distro{}}
	}
	meta := readDistroMeta()
	distros := make([]Distro, 0, len(names))
	for _, n := range names {
		d := Distro{Name: n}
		if m, ok := meta[strings.ToLower(n)]; ok {
			d.Version = m.version
			d.IsDefault = m.isDefault
		}
		distros = append(distros, d)
	}
	sort.SliceStable(distros, func(i, j int) bool {
		if distros[i].IsDefault != distros[j].IsDefault {
			return distros[i].IsDefault
		}
		return strings.ToLower(distros[i].Name) < strings.ToLower(distros[j].Name)
	})
	return Status{Available: true, Distros: distros}
}

type distroMeta struct {
	version   int
	isDefault bool
}

// readDistroMeta 从注册表补齐版本号与默认标记；任何失败都返回已读到的部分。
func readDistroMeta() map[string]distroMeta {
	out := map[string]distroMeta{}
	root, err := registry.OpenKey(registry.CURRENT_USER, lxssKeyPath, registry.READ)
	if err != nil {
		return out
	}
	defer func() { _ = root.Close() }()

	defaultGUID := ""
	if v, _, err := root.GetStringValue("DefaultDistribution"); err == nil {
		defaultGUID = v
	}
	subNames, err := root.ReadSubKeyNames(-1)
	if err != nil {
		return out
	}
	for _, sub := range subNames {
		k, err := registry.OpenKey(root, sub, registry.READ)
		if err != nil {
			continue
		}
		name, _, nerr := k.GetStringValue("DistributionName")
		ver, _, verr := k.GetIntegerValue("Version")
		_ = k.Close()
		if nerr != nil || strings.TrimSpace(name) == "" {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(name))
		m := out[key]
		if verr == nil {
			m.version = int(ver)
		}
		if defaultGUID != "" && strings.EqualFold(sub, defaultGUID) {
			m.isDefault = true
		}
		out[key] = m
	}
	return out
}

// DistroExists 检查发行版是否已注册；WSL 不可用时返回带原因的错误。
func DistroExists(name string) (bool, error) {
	name = strings.TrimSpace(name)
	if err := ValidateDistro(name); err != nil {
		return false, err
	}
	st := Probe()
	if !st.Available {
		return false, domain.NewError(domain.CodeNotFound, st.Reason, nil)
	}
	for _, d := range st.Distros {
		if strings.EqualFold(d.Name, name) {
			return true, nil
		}
	}
	return false, nil
}
