package sshx

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/pkg/sftp"

	"github.com/xywendz/terminal-fly/internal/domain"
)

// NewSFTP 在已有 SSH 连接上打开 SFTP 子系统。
func NewSFTP(c *Client) (*sftp.Client, error) {
	cl, err := sftp.NewClient(c.ssh)
	if err != nil {
		return nil, domain.NewError(domain.CodeNetwork, "打开 SFTP 子系统失败（服务端可能未启用 sftp）", err)
	}
	return cl, nil
}

// ProgressFunc 汇报传输进度；transferred 与 total 均为字节。
type ProgressFunc func(transferred, total int64)

// TransferOptions 描述一次传输。
type TransferOptions struct {
	Recursive bool
	Progress  ProgressFunc
	// Cancel 关闭时尽快中止传输（已传输的部分保留）。
	Cancel <-chan struct{}
}

// ErrCanceled 表示传输被用户取消。
var ErrCanceled = domain.NewError(domain.CodeCanceled, "传输已取消", nil)

// Upload 把本地文件/目录上传到远端。
func Upload(cl *sftp.Client, localPath, remotePath string, opts TransferOptions) error {
	info, err := os.Stat(localPath)
	if err != nil {
		return domain.NewError(domain.CodeNotFound, "本地路径不存在: "+localPath, err)
	}
	rep := newReporter(opts.Progress, opts.Cancel)

	if info.IsDir() {
		if !opts.Recursive {
			return domain.NewError(domain.CodeInvalid, "目标是目录，请勾选“包含子目录”", nil)
		}
		return uploadDir(cl, localPath, remotePath, rep)
	}
	rep.setTotal(info.Size())
	return uploadFile(cl, localPath, remotePath, rep, info.Size())
}

func uploadDir(cl *sftp.Client, localDir, remoteDir string, rep *reporter) error {
	var files []string
	var total int64
	err := filepath.WalkDir(localDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if rep.canceled() {
			return ErrCanceled
		}
		if d.IsDir() {
			return nil
		}
		info, statErr := d.Info()
		if statErr != nil {
			return statErr
		}
		files = append(files, p)
		total += info.Size()
		return nil
	})
	if err != nil {
		if errors.Is(err, ErrCanceled) {
			return ErrCanceled
		}
		return domain.NewError(domain.CodeInternal, "扫描本地目录失败", err)
	}
	rep.setTotal(total)

	if err := cl.MkdirAll(remoteDir); err != nil {
		return domain.NewError(domain.CodeNetwork, "创建远端目录失败: "+remoteDir, err)
	}

	for _, f := range files {
		if rep.canceled() {
			return ErrCanceled
		}
		rel, relErr := filepath.Rel(localDir, f)
		if relErr != nil {
			return domain.NewError(domain.CodeInternal, "计算相对路径失败", relErr)
		}
		target := path.Join(remoteDir, filepath.ToSlash(rel))
		if err := cl.MkdirAll(path.Dir(target)); err != nil {
			return domain.NewError(domain.CodeNetwork, "创建远端目录失败: "+path.Dir(target), err)
		}
		info, statErr := os.Stat(f)
		if statErr != nil {
			return domain.NewError(domain.CodeInternal, "读取本地文件失败: "+f, statErr)
		}
		if err := uploadFile(cl, f, target, rep, info.Size()); err != nil {
			return err
		}
	}
	return nil
}

func uploadFile(cl *sftp.Client, localPath, remotePath string, rep *reporter, size int64) error {
	src, err := os.Open(localPath)
	if err != nil {
		return domain.NewError(domain.CodeNotFound, "打开本地文件失败: "+localPath, err)
	}
	defer func() { _ = src.Close() }()

	if dir := path.Dir(remotePath); dir != "" && dir != "." {
		if err := cl.MkdirAll(dir); err != nil {
			return domain.NewError(domain.CodeNetwork, "创建远端目录失败: "+dir, err)
		}
	}
	dst, err := cl.Create(remotePath)
	if err != nil {
		return domain.NewError(domain.CodeNetwork, "创建远端文件失败: "+remotePath, err)
	}
	defer func() { _ = dst.Close() }()

	if _, err := io.Copy(dst, rep.reader(src)); err != nil {
		if errors.Is(err, ErrCanceled) {
			return ErrCanceled
		}
		return domain.NewError(domain.CodeNetwork, "写入远端文件失败", err)
	}
	rep.finish()
	return nil
}

// Download 把远端文件/目录下载到本地。
func Download(cl *sftp.Client, remotePath, localPath string, opts TransferOptions) error {
	info, err := cl.Stat(remotePath)
	if err != nil {
		return domain.NewError(domain.CodeNotFound, "远端路径不存在: "+remotePath, err)
	}
	rep := newReporter(opts.Progress, opts.Cancel)

	if info.IsDir() {
		if !opts.Recursive {
			return domain.NewError(domain.CodeInvalid, "远端是目录，请勾选“包含子目录”", nil)
		}
		return downloadDir(cl, remotePath, localPath, rep)
	}
	rep.setTotal(info.Size())
	if err := os.MkdirAll(filepath.Dir(localPath), 0o755); err != nil {
		return domain.NewError(domain.CodeInternal, "创建本地目录失败", err)
	}
	return downloadFile(cl, remotePath, localPath, rep)
}

func downloadDir(cl *sftp.Client, remoteDir, localDir string, rep *reporter) error {
	walker := cl.Walk(remoteDir)
	var total int64
	type item struct{ remote, local string; size int64 }
	var items []item
	for walker.Step() {
		if err := walker.Err(); err != nil {
			return domain.NewError(domain.CodeNetwork, "遍历远端目录失败", err)
		}
		if rep.canceled() {
			return ErrCanceled
		}
		p := walker.Path()
		st := walker.Stat()
		if st == nil || st.IsDir() {
			continue
		}
		rel := strings.TrimPrefix(strings.TrimPrefix(p, remoteDir), "/")
		items = append(items, item{
			remote: p,
			local:  filepath.Join(localDir, filepath.FromSlash(rel)),
			size:   st.Size(),
		})
		total += st.Size()
	}
	rep.setTotal(total)

	for _, it := range items {
		if rep.canceled() {
			return ErrCanceled
		}
		if err := os.MkdirAll(filepath.Dir(it.local), 0o755); err != nil {
			return domain.NewError(domain.CodeInternal, "创建本地目录失败", err)
		}
		if err := downloadFile(cl, it.remote, it.local, rep); err != nil {
			return err
		}
	}
	return nil
}

func downloadFile(cl *sftp.Client, remotePath, localPath string, rep *reporter) error {
	src, err := cl.Open(remotePath)
	if err != nil {
		return domain.NewError(domain.CodeNetwork, "打开远端文件失败: "+remotePath, err)
	}
	defer func() { _ = src.Close() }()

	dst, err := os.Create(localPath)
	if err != nil {
		return domain.NewError(domain.CodeInternal, "创建本地文件失败: "+localPath, err)
	}
	defer func() { _ = dst.Close() }()

	if _, err := io.Copy(dst, rep.reader(src)); err != nil {
		if errors.Is(err, ErrCanceled) {
			return ErrCanceled
		}
		return domain.NewError(domain.CodeNetwork, "读取远端文件失败", err)
	}
	rep.finish()
	return nil
}

// ListRemote 列出远端目录内容，目录排在前面。
func ListRemote(cl *sftp.Client, dir string) ([]domain.RemoteEntry, error) {
	if dir == "" {
		wd, err := cl.Getwd()
		if err != nil {
			return nil, domain.NewError(domain.CodeNetwork, "获取远端工作目录失败", err)
		}
		dir = wd
	}
	entries, err := cl.ReadDir(dir)
	if err != nil {
		return nil, domain.NewError(domain.CodeNotFound, "读取远端目录失败: "+dir, err)
	}
	out := make([]domain.RemoteEntry, 0, len(entries))
	for _, e := range entries {
		if e.Name() == "." || e.Name() == ".." {
			continue
		}
		out = append(out, domain.RemoteEntry{
			Name:    e.Name(),
			Path:    path.Join(dir, e.Name()),
			IsDir:   e.IsDir(),
			Size:    e.Size(),
			Mode:    e.Mode().String(),
			ModTime: e.ModTime(),
		})
	}
	// 目录优先，其次按名称排序。
	sortRemoteEntries(out)
	return out, nil
}

func sortRemoteEntries(items []domain.RemoteEntry) {
	// 简单的插入排序即可：目录数量通常很小，且已按名称有序。
	for i := 1; i < len(items); i++ {
		cur := items[i]
		j := i - 1
		for j >= 0 && remoteLess(cur, items[j]) {
			items[j+1] = items[j]
			j--
		}
		items[j+1] = cur
	}
}

func remoteLess(a, b domain.RemoteEntry) bool {
	if a.IsDir != b.IsDir {
		return a.IsDir
	}
	return strings.ToLower(a.Name) < strings.ToLower(b.Name)
}

// HomeDir 返回远端登录用户的 home 目录。
func HomeDir(cl *sftp.Client) (string, error) {
	wd, err := cl.Getwd()
	if err != nil {
		return "", domain.NewError(domain.CodeNetwork, "获取远端 home 目录失败", err)
	}
	return wd, nil
}

// MkdirRemote 创建远端目录。
func MkdirRemote(cl *sftp.Client, dir string) error {
	if err := cl.MkdirAll(dir); err != nil {
		return domain.NewError(domain.CodeNetwork, "创建远端目录失败: "+dir, err)
	}
	return nil
}

// RemoveRemote 删除远端文件或空目录。
func RemoveRemote(cl *sftp.Client, p string) error {
	info, err := cl.Stat(p)
	if err != nil {
		return domain.NewError(domain.CodeNotFound, "远端路径不存在: "+p, err)
	}
	if info.IsDir() {
		if err := cl.RemoveDirectory(p); err != nil {
			return domain.NewError(domain.CodeNetwork, "删除远端目录失败（需为空目录）", err)
		}
		return nil
	}
	if err := cl.Remove(p); err != nil {
		return domain.NewError(domain.CodeNetwork, "删除远端文件失败", err)
	}
	return nil
}

// reporter 负责节流进度回调并响应取消信号。
type reporter struct {
	report func(int64, int64)
	cancel <-chan struct{}

	total int64
	done  int64
	last  time.Time
}

func newReporter(report ProgressFunc, cancel <-chan struct{}) *reporter {
	return &reporter{report: report, cancel: cancel}
}

func (r *reporter) setTotal(total int64) {
	r.total = total
	r.notify(true)
}

func (r *reporter) canceled() bool {
	if r.cancel == nil {
		return false
	}
	select {
	case <-r.cancel:
		return true
	default:
		return false
	}
}

func (r *reporter) add(n int64) {
	r.done += n
	r.notify(false)
}

func (r *reporter) notify(force bool) {
	if r.report == nil {
		return
	}
	now := time.Now()
	if !force && now.Sub(r.last) < 120*time.Millisecond {
		return
	}
	r.last = now
	r.report(r.done, r.total)
}

func (r *reporter) finish() {
	if r.report != nil {
		r.report(r.total, r.total)
	}
}

// reader 包装源读取器，把读取量换算成进度，并在取消时返回 ErrCanceled。
func (r *reporter) reader(src io.Reader) io.Reader {
	return &progressReader{src: src, rep: r}
}

type progressReader struct {
	src io.Reader
	rep *reporter
}

func (p *progressReader) Read(b []byte) (int, error) {
	if p.rep.canceled() {
		return 0, ErrCanceled
	}
	n, err := p.src.Read(b)
	if n > 0 {
		p.rep.add(int64(n))
	}
	return n, err
}
