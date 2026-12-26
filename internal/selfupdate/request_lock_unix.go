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

const requestLockMode os.FileMode = 0o660

func tryAcquireRequestLock(path string) (func(), error) {
	if len(path) == 0 {
		return func() {}, nil
	}
	dir := filepath.Dir(path)
	if err := ensureRequestLockDir(dir); err != nil {
		return nil, err
	}
	file, err := openRegularLockFile(path)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = file.Close()
		if errors.Is(err, syscall.EAGAIN) || errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, fmt.Errorf("%w: %s", lockfile.ErrBusy, path)
		}
		return nil, fmt.Errorf("lock request %s: %w", path, err)
	}
	// Bypass process umask (e.g. 0027/0077) so both root and weir-center can access the lock.
	if info, err := file.Stat(); err == nil && info.Mode().Perm() != requestLockMode {
		_ = file.Chmod(requestLockMode)
	}
	release := func() {
		_ = syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
		_ = file.Close()
	}
	if err := file.Truncate(0); err != nil {
		release()
		return nil, fmt.Errorf("truncate request lock %s: %w", path, err)
	}
	if _, err := file.Seek(0, 0); err != nil {
		release()
		return nil, fmt.Errorf("seek request lock %s: %w", path, err)
	}
	_, _ = fmt.Fprintf(file, "%d\n", os.Getpid())
	return release, nil
}

func ensureRequestLockDir(dir string) error {
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("prepare request lock dir: %w", err)
	}
	return nil
}

func openRegularLockFile(path string) (*os.File, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, requestLockMode)
	if err != nil {
		if errors.Is(err, syscall.ELOOP) {
			return nil, errors.New("请求锁文件无效")
		}
		return nil, fmt.Errorf("open request lock %s: %w", path, err)
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	if !info.Mode().IsRegular() {
		_ = file.Close()
		return nil, errors.New("请求锁文件无效")
	}
	return file, nil
}
