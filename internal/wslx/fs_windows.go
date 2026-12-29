//go:build windows

package wslx

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/xywendz/terminal-fly/internal/domain"
)

// Home 返回发行版指定用户的家目录（经 `--cd ~ --exec pwd`）。
func Home(distro, user string) (string, error) {
	res, err := runWSL(context.Background(), opTimeout, distro, user, "~", "pwd")
	if err != nil {
		return "", err
	}
	if res.code != 0 {
		return "", domain.NewError(domain.CodeNotFound, "获取 WSL 家目录失败："+failureMessage(res), nil)
	}
	home := firstLine(decodeWSLText(res.stdout))
	if !strings.HasPrefix(home, "/") {
		return "", domain.NewError(domain.CodeNetwork, "获取 WSL 家目录失败：输出异常", nil)
	}
	return home, nil
}

// ListDir 列出目录内容；dir 为空时从家目录开始。
//
// 优先用 GNU find 的 -printf 输出 NUL 分隔的元数据（名称可含空格/换行）；
// busybox 等不支持 -printf 的环境降级为 `ls -1Ap`（只有名称与目录标记）。
func ListDir(distro, user, dir string) (string, []domain.RemoteEntry, error) {
	if strings.TrimSpace(dir) == "" {
		home, err := Home(distro, user)
		if err != nil {
			return "", nil, err
		}
		dir = home
	}
	clean, err := ValidateRemotePath(dir)
	if err != nil {
		return "", nil, err
	}

	res, err := runWSL(context.Background(), opTimeout, distro, user, clean,
		"find", clean, "-mindepth", "1", "-maxdepth", "1", "-printf", `%y\0%m\0%s\0%T@\0%f\0`)
	if err != nil {
		return "", nil, err
	}
	if res.code == 0 {
		if entries, ok := parseFindOutput(res.stdout, clean); ok {
			sortEntries(entries)
			return clean, entries, nil
		}
	}

	lsRes, lsErr := runWSL(context.Background(), opTimeout, distro, user, clean, "ls", "-1Ap", clean)
	if lsErr != nil {
		return "", nil, lsErr
	}
	if lsRes.code != 0 {
		return "", nil, domain.NewError(domain.CodeNotFound, "读取目录失败："+failureMessage(lsRes), nil)
	}
	entries := parseLsOutput(lsRes.stdout, clean)
	sortEntries(entries)
	return clean, entries, nil
}

// Mkdir 创建目录（mkdir -p 语义）。
func Mkdir(distro, user, p string) error {
	clean, err := ValidateRemotePath(p)
	if err != nil {
		return err
	}
	res, err := runWSL(context.Background(), opTimeout, distro, user, "/", "mkdir", "-p", clean)
	if err != nil {
		return err
	}
	if res.code != 0 {
		return domain.NewError(domain.CodeNetwork, "创建目录失败："+failureMessage(res), nil)
	}
	return nil
}

// Remove 删除文件或空目录（与 SFTP 语义一致：目录必须为空）。
//
// 先 rmdir 再 rm -f：rmdir 只接受空目录，rm -f 只接受文件，两者都失败说明
// 目标是非空目录或无权限，把错误原样上报。
func Remove(distro, user, p string) error {
	clean, err := ValidateRemotePath(p)
	if err != nil {
		return err
	}
	if clean == "/" {
		return domain.NewError(domain.CodeInvalid, "不能删除根目录", nil)
	}
	res, err := runWSL(context.Background(), opTimeout, distro, user, "/", "rmdir", clean)
	if err != nil {
		return err
	}
	if res.code == 0 {
		return nil
	}
	rmRes, err := runWSL(context.Background(), opTimeout, distro, user, "/", "rm", "-f", clean)
	if err != nil {
		return err
	}
	if rmRes.code == 0 {
		return nil
	}
	msg := failureMessage(rmRes)
	if strings.Contains(msg, "退出码") {
		msg = failureMessage(res)
	}
	return domain.NewError(domain.CodeNetwork, "删除失败："+msg, nil)
}

// Test 验证发行版、用户与起始目录是否可用（`--cd <dir> --exec true`）。
func Test(distro, user, dir string, timeout time.Duration) error {
	if timeout <= 0 {
		timeout = testTimeout
	}
	res, err := runWSL(context.Background(), timeout, distro, user, dir, "true")
	if err != nil {
		return err
	}
	if res.code != 0 {
		return domain.NewError(domain.CodeInvalid, "WSL 启动失败："+failureMessage(res), nil)
	}
	return nil
}

// Upload 把本地文件/目录经 tar 管道写入 WSL。
//
// remotePath 是目标完整路径（文件或目录）；目录是否递归由 opts.Recursive 控制。
// 先解包到目标所在目录（包内顶层名是本地 basename），目标名不同再 mv 改名。
func Upload(distro, user, localPath, remotePath string, opts TransferOptions) error {
	target, err := ValidateRemotePath(remotePath)
	if err != nil {
		return err
	}
	if target == "/" {
		return domain.NewError(domain.CodeInvalid, "目标路径不能是根目录", nil)
	}
	info, err := os.Lstat(localPath)
	if err != nil {
		return domain.NewError(domain.CodeNotFound, "本地路径不存在: "+localPath, err)
	}
	if info.IsDir() && !opts.Recursive {
		return domain.NewError(domain.CodeInvalid, "目标是目录，请勾选“包含子目录”", nil)
	}

	localBase := filepath.Base(localPath)
	remoteDir := path.Dir(target)
	remoteBase := path.Base(target)

	exe, err := wslExe()
	if err != nil {
		return err
	}
	args, err := buildExecArgs(distro, user, "/", "tar", "-xf", "-", "-C", remoteDir)
	if err != nil {
		return err
	}
	// tar -C 要求目录已存在：先建目录再流式解包。
	if err := Mkdir(distro, user, remoteDir); err != nil {
		return err
	}

	total := scanLocalSize(localPath)
	if err := streamToWSL(exe, args, opts, total, func(w io.Writer) error {
		return WriteTar(w, localPath, localBase, true)
	}); err != nil {
		return err
	}

	if remoteBase != localBase {
		return renameRemote(distro, user, path.Join(remoteDir, localBase), target)
	}
	return nil
}

// Download 把 WSL 中的文件/目录经 tar 管道下载到本地。
//
// 先列父目录确认目标类型与大小：目录在非递归模式下报错（与 SFTP 一致）。
// 解包到本地目标所在目录，文件名不同再改名。
func Download(distro, user, remotePath, localPath string, opts TransferOptions) error {
	target, err := ValidateRemotePath(remotePath)
	if err != nil {
		return err
	}
	parent, base := path.Dir(target), path.Base(target)
	if target == "/" {
		parent, base = "/", "."
	}

	_, entries, err := ListDir(distro, user, parent)
	if err != nil {
		return err
	}
	var entry *domain.RemoteEntry
	for i := range entries {
		if entries[i].Name == base {
			entry = &entries[i]
			break
		}
	}
	if entry == nil && base != "." {
		return domain.NewError(domain.CodeNotFound, "远端路径不存在: "+target, nil)
	}
	isDir := entry != nil && entry.IsDir
	if isDir && !opts.Recursive {
		return domain.NewError(domain.CodeInvalid, "远端是目录，请勾选“包含子目录”", nil)
	}
	var total int64
	if entry != nil && !isDir {
		total = entry.Size
	}

	exe, err := wslExe()
	if err != nil {
		return err
	}
	args, err := buildExecArgs(distro, user, "/", "tar", "-cf", "-", "-C", parent, base)
	if err != nil {
		return err
	}

	return streamFromWSL(exe, args, opts, total, func(r io.Reader) error {
		destDir := filepath.Dir(localPath)
		if err := UnpackTar(r, destDir); err != nil {
			return err
		}
		localBase := filepath.Base(localPath)
		if base == "." || base == localBase {
			return nil
		}
		extracted := filepath.Join(destDir, filepath.FromSlash(base))
		_ = os.Remove(localPath)
		if err := os.Rename(extracted, localPath); err != nil {
			return domain.NewError(domain.CodeInternal, "重命名下载文件失败: "+localPath, err)
		}
		return nil
	})
}

// renameRemote 在发行版内改名（mv -f）。
func renameRemote(distro, user, src, dst string) error {
	res, err := runWSL(context.Background(), opTimeout, distro, user, "/", "mv", "-f", src, dst)
	if err != nil {
		return err
	}
	if res.code != 0 {
		return domain.NewError(domain.CodeNetwork, "重命名目标失败："+failureMessage(res), nil)
	}
	return nil
}

// pipeWriter 记录底层管道的写入错误，用于区分「本地打包失败」与「管道被对端关闭」。
type pipeWriter struct {
	w   io.Writer
	mu  sync.Mutex
	err error
}

func (p *pipeWriter) Write(b []byte) (int, error) {
	n, err := p.w.Write(b)
	if err != nil {
		p.mu.Lock()
		if p.err == nil {
			p.err = err
		}
		p.mu.Unlock()
	}
	return n, err
}

func (p *pipeWriter) writeErr() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.err
}

// streamToWSL 启动 wsl.exe，把 writeTo 产生的数据经 stdin 送入进程。
// 取消时终止进程并返回 ErrCanceled。
func streamToWSL(exe string, args []string, opts TransferOptions, total int64, writeTo func(io.Writer) error) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cmd := exec.CommandContext(ctx, exe, args...)
	hideWindow(cmd)
	var errBuf bytes.Buffer
	cmd.Stderr = &errBuf
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return domain.NewError(domain.CodeInternal, "获取 wsl.exe 输入管道失败", err)
	}

	var canceled atomic.Bool
	stopWatch := make(chan struct{})
	if opts.Cancel != nil {
		go func() {
			select {
			case <-opts.Cancel:
				canceled.Store(true)
				cancel()
			case <-stopWatch:
			}
		}()
	}
	defer close(stopWatch)

	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		return domain.NewError(domain.CodeInternal, "启动 wsl.exe 失败: "+err.Error(), err)
	}

	rep := newProgressReporter(opts.Progress, total)
	pw := &pipeWriter{w: stdin}
	writeErrCh := make(chan error, 1)
	go func() {
		err := writeTo(&countingWriter{w: pw, rep: rep})
		_ = stdin.Close()
		writeErrCh <- err
	}()

	waitErr := cmd.Wait()
	writeErr := <-writeErrCh

	if canceled.Load() {
		return ErrCanceled
	}
	// 生产者本地失败（还没写到管道就出错）比 tar 的二次报错更有价值。
	if writeErr != nil && pw.writeErr() == nil {
		return writeErr
	}
	if waitErr != nil {
		code := 0
		var ee *exec.ExitError
		if errors.As(waitErr, &ee) {
			code = ee.ExitCode()
		}
		return domain.NewError(domain.CodeNetwork,
			"写入 WSL 失败："+failureMessage(runResult{stderr: errBuf.Bytes(), code: code}), nil)
	}
	if writeErr != nil {
		return domain.NewError(domain.CodeInternal, "写入 WSL 失败: "+writeErr.Error(), writeErr)
	}
	rep.finish()
	return nil
}

// streamFromWSL 启动 wsl.exe，把 stdout 交给 consume 处理。
// 取消时终止进程并返回 ErrCanceled。
func streamFromWSL(exe string, args []string, opts TransferOptions, total int64, consume func(io.Reader) error) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cmd := exec.CommandContext(ctx, exe, args...)
	hideWindow(cmd)
	var errBuf bytes.Buffer
	cmd.Stderr = &errBuf
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return domain.NewError(domain.CodeInternal, "获取 wsl.exe 输出管道失败", err)
	}

	var canceled atomic.Bool
	stopWatch := make(chan struct{})
	if opts.Cancel != nil {
		go func() {
			select {
			case <-opts.Cancel:
				canceled.Store(true)
				cancel()
			case <-stopWatch:
			}
		}()
	}
	defer close(stopWatch)

	if err := cmd.Start(); err != nil {
		return domain.NewError(domain.CodeInternal, "启动 wsl.exe 失败: "+err.Error(), err)
	}

	rep := newProgressReporter(opts.Progress, total)
	consumeErr := consume(&countingReader{r: stdout, rep: rep})
	if consumeErr != nil {
		// 解包中途失败：终止进程，避免 tar 继续往已关闭的管道写。
		cancel()
	}
	waitErr := cmd.Wait()

	if canceled.Load() {
		return ErrCanceled
	}
	// 本地落盘失败（磁盘满、无权限）优先返回，不被 tar 的 broken pipe 掩盖。
	var de *domain.Error
	if consumeErr != nil && errors.As(consumeErr, &de) && de.Code == domain.CodeInternal {
		return consumeErr
	}
	if waitErr != nil {
		code := 0
		var ee *exec.ExitError
		if errors.As(waitErr, &ee) {
			code = ee.ExitCode()
		} else {
			return domain.NewError(domain.CodeInternal, "读取 WSL 输出失败: "+waitErr.Error(), waitErr)
		}
		return domain.NewError(domain.CodeNetwork,
			"从 WSL 读取失败："+failureMessage(runResult{stderr: errBuf.Bytes(), code: code}), nil)
	}
	if consumeErr != nil {
		return consumeErr
	}
	rep.finish()
	return nil
}
