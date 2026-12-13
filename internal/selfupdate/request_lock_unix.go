//go:build !windows

package selfupdate

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"github.com/shusfun/weir/internal/lockfile"
)

func tryAcquireRequestLock(path string) (func(), error) {
	if path == "" {
		return func() {}, nil
	}
	lockDir := filepath.Dir(path)
	if _, err := os.Stat(lockDir); errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(lockDir, 0o750); err != nil {
			return nil, fmt.Errorf("prepare request lock dir: %w", err)
		}
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o660)
	if err != nil {
		if errors.Is(err, syscall.ELOOP) {
			return nil, errors.New("请求锁文件无效")
		}
		return nil, fmt.Errorf("open request lock %s: %w", path, err)
	}
	fi, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		_ = f.Close()
		return nil, errors.New("请求锁文件无效")
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return nil, fmt.Errorf("%w: %s", lockfile.ErrBusy, path)
		}
		return nil, fmt.Errorf("lock request %s: %w", path, err)
	}
	// 绕过进程 UMask（如 0027/0077），确保 root 与 weir-center 组双方都能读写请求锁文件。
	if fi.Mode().Perm() != 0o660 {
		_ = f.Chmod(0o660)
	}
	if err := f.Truncate(0); err != nil {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
		return nil, fmt.Errorf("truncate request lock %s: %w", path, err)
	}
	if _, err := f.Seek(0, 0); err != nil {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
		return nil, fmt.Errorf("seek request lock %s: %w", path, err)
	}
	_, _ = fmt.Fprintf(f, "%d\n", os.Getpid())
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}, nil
}
