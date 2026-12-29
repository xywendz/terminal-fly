//go:build !windows

package wslx

import (
	"time"

	"github.com/xywendz/terminal-fly/internal/domain"
)

// Session 在非 Windows 平台恒不可用，仅用于保持接口一致。
type Session struct{}

// NewSession 在非 Windows 平台返回 ErrUnsupported。
func NewSession(id string, opts SessionOptions) (*Session, error) { return nil, ErrUnsupported }

// Write 在非 Windows 平台返回 ErrUnsupported。
func (s *Session) Write(data []byte) error { return ErrUnsupported }

// Resize 在非 Windows 平台返回 ErrUnsupported。
func (s *Session) Resize(cols, rows int) error { return ErrUnsupported }

// Close 无操作。
func (s *Session) Close() error { return nil }

// Size 恒返回 0。
func (s *Session) Size() (int, int) { return 0, 0 }

// Probe 在非 Windows 平台恒不可用。
func Probe() Status {
	return Status{Available: false, Reason: "当前平台不支持 WSL", Distros: []Distro{}}
}

// DistroExists 在非 Windows 平台返回 ErrUnsupported。
func DistroExists(name string) (bool, error) { return false, ErrUnsupported }

// Test 在非 Windows 平台返回 ErrUnsupported。
func Test(distro, user, dir string, timeout time.Duration) error { return ErrUnsupported }

// Home 在非 Windows 平台返回 ErrUnsupported。
func Home(distro, user string) (string, error) { return "", ErrUnsupported }

// ListDir 在非 Windows 平台返回 ErrUnsupported。
func ListDir(distro, user, dir string) (string, []domain.RemoteEntry, error) {
	return "", nil, ErrUnsupported
}

// Mkdir 在非 Windows 平台返回 ErrUnsupported。
func Mkdir(distro, user, p string) error { return ErrUnsupported }

// Remove 在非 Windows 平台返回 ErrUnsupported。
func Remove(distro, user, p string) error { return ErrUnsupported }

// Upload 在非 Windows 平台返回 ErrUnsupported。
func Upload(distro, user, localPath, remotePath string, opts TransferOptions) error {
	return ErrUnsupported
}

// Download 在非 Windows 平台返回 ErrUnsupported。
func Download(distro, user, remotePath, localPath string, opts TransferOptions) error {
	return ErrUnsupported
}
