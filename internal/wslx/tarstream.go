package wslx

import (
	"archive/tar"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/xywendz/terminal-fly/internal/domain"
)

const (
	// tarFileMode / tarDirMode 是上传时写入 tar 头的权限位。
	// Windows 本地文件的权限位没有实际意义，统一给常规值，不猜测可执行位。
	tarFileMode = 0o644
	tarDirMode  = 0o755
)

// WriteTar 把本地文件或目录打包成 tar 写入 w。
//
// archiveBase 是包内顶层条目名；recursive 控制目录是否递归（目录 + 非递归直接报错，
// 与 SFTP 上传的提示保持一致）。
func WriteTar(w io.Writer, localPath, archiveBase string, recursive bool) error {
	info, err := os.Lstat(localPath)
	if err != nil {
		return domain.NewError(domain.CodeNotFound, "本地路径不存在: "+localPath, err)
	}
	if info.IsDir() && !recursive {
		return domain.NewError(domain.CodeInvalid, "目标是目录，请勾选“包含子目录”", nil)
	}
	tw := tar.NewWriter(w)
	if err := writeTarEntry(tw, localPath, archiveBase, info, recursive); err != nil {
		return err
	}
	if err := tw.Close(); err != nil {
		return domain.NewError(domain.CodeInternal, "打包本地文件失败", err)
	}
	return nil
}

func writeTarEntry(tw *tar.Writer, localPath, name string, info fs.FileInfo, recursive bool) error {
	switch {
	case info.IsDir():
		hdr := &tar.Header{
			Name:     strings.TrimSuffix(name, "/") + "/",
			Mode:     tarDirMode,
			ModTime:  info.ModTime(),
			Typeflag: tar.TypeDir,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return domain.NewError(domain.CodeInternal, "打包本地目录失败", err)
		}
		if !recursive {
			return nil
		}
		children, err := os.ReadDir(localPath)
		if err != nil {
			return domain.NewError(domain.CodeInternal, "读取本地目录失败: "+localPath, err)
		}
		sort.Slice(children, func(i, j int) bool { return children[i].Name() < children[j].Name() })
		for _, child := range children {
			childPath := filepath.Join(localPath, child.Name())
			childInfo, err := os.Lstat(childPath)
			if err != nil {
				return domain.NewError(domain.CodeInternal, "读取本地文件失败: "+childPath, err)
			}
			if err := writeTarEntry(tw, childPath, path.Join(name, child.Name()), childInfo, true); err != nil {
				return err
			}
		}
		return nil

	case info.Mode()&os.ModeSymlink != 0:
		link, err := os.Readlink(localPath)
		if err != nil {
			return domain.NewError(domain.CodeInternal, "读取本地符号链接失败: "+localPath, err)
		}
		hdr := &tar.Header{
			Name:     name,
			Mode:     0o777,
			ModTime:  info.ModTime(),
			Typeflag: tar.TypeSymlink,
			Linkname: filepath.ToSlash(link),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return domain.NewError(domain.CodeInternal, "打包本地符号链接失败", err)
		}
		return nil

	case info.Mode().IsRegular():
		hdr := &tar.Header{
			Name:     name,
			Mode:     tarFileMode,
			Size:     info.Size(),
			ModTime:  info.ModTime(),
			Typeflag: tar.TypeReg,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return domain.NewError(domain.CodeInternal, "打包本地文件失败: "+localPath, err)
		}
		f, err := os.Open(localPath)
		if err != nil {
			return domain.NewError(domain.CodeNotFound, "打开本地文件失败: "+localPath, err)
		}
		defer func() { _ = f.Close() }()
		if _, err := io.CopyN(tw, f, info.Size()); err != nil {
			return domain.NewError(domain.CodeInternal, "读取本地文件失败: "+localPath, err)
		}
		return nil

	default:
		// 设备、管道等特殊文件跳过，不中断整个上传。
		return nil
	}
}

// scanLocalSize 估算上传总字节数（仅常规文件），用于进度百分比。
func scanLocalSize(localPath string) int64 {
	info, err := os.Lstat(localPath)
	if err != nil {
		return 0
	}
	if info.Mode().IsRegular() {
		return info.Size()
	}
	if !info.IsDir() {
		return 0
	}
	var total int64
	_ = filepath.WalkDir(localPath, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.Type().IsRegular() {
			if fi, statErr := d.Info(); statErr == nil {
				total += fi.Size()
			}
		}
		return nil
	})
	return total
}

// UnpackTar 把 tar 流解包到 destDir。
//
// 拒绝绝对路径、.. 与盘符/反斜杠等越界条目；符号链接在无权限时（Windows 默认未开
// 开发者模式）跳过，不中断整个任务。
func UnpackTar(r io.Reader, destDir string) error {
	absDest, err := filepath.Abs(destDir)
	if err != nil {
		return domain.NewError(domain.CodeInternal, "解析本地目标目录失败: "+destDir, err)
	}
	if err := os.MkdirAll(absDest, 0o755); err != nil {
		return domain.NewError(domain.CodeInternal, "创建本地目录失败: "+destDir, err)
	}
	tr := tar.NewReader(r)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			// tar 流被截断/损坏：返回原始错误，由上层结合进程退出码给出更准确的提示。
			return err
		}
		target, ok := safeJoin(absDest, hdr.Name)
		if !ok {
			continue
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return domain.NewError(domain.CodeInternal, "创建本地目录失败: "+target, err)
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return domain.NewError(domain.CodeInternal, "创建本地目录失败: "+filepath.Dir(target), err)
			}
			f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
			if err != nil {
				return domain.NewError(domain.CodeInternal, "创建本地文件失败: "+target, err)
			}
			if _, err := io.Copy(f, tr); err != nil {
				_ = f.Close()
				return domain.NewError(domain.CodeInternal, "写入本地文件失败: "+target, err)
			}
			if err := f.Close(); err != nil {
				return domain.NewError(domain.CodeInternal, "写入本地文件失败: "+target, err)
			}
			// 权限位与时间戳在 Windows 上只能尽力而为，失败不影响内容。
			_ = os.Chmod(target, os.FileMode(hdr.Mode)&0o777)
			_ = os.Chtimes(target, hdr.ModTime, hdr.ModTime)
		case tar.TypeSymlink:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return domain.NewError(domain.CodeInternal, "创建本地目录失败: "+filepath.Dir(target), err)
			}
			_ = os.Remove(target)
			// 无权限创建符号链接时静默跳过：已下载的其余内容仍然有效。
			_ = os.Symlink(hdr.Linkname, target)
		}
	}
}

// safeJoin 把 tar 内的条目名拼到 destDir 下，拒绝越界条目。
func safeJoin(dest, name string) (string, bool) {
	if name == "" || strings.ContainsRune(name, 0) {
		return "", false
	}
	// 反斜杠与冒号只可能来自非 POSIX 归档，一律视为可疑条目。
	if strings.ContainsAny(name, "\\:") {
		return "", false
	}
	clean := path.Clean(name)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "/") || strings.HasPrefix(clean, "../") {
		return "", false
	}
	target := filepath.Join(dest, filepath.FromSlash(clean))
	rel, err := filepath.Rel(dest, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return target, true
}
