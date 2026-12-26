//go:build !windows

package lockfile

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"
)

const (
	lockDirMode  os.FileMode = 0o750
	lockFileMode os.FileMode = 0o640
	runDir                   = "/run/weir"
)

// TryAcquire takes an exclusive non-blocking flock on path and records the
// holder PID in the lock file. Returning ErrBusy means another descriptor or
// process currently holds the lock.
func TryAcquire(path string) (func(), error) {
	return acquireLock(path, false)
}

// Acquire blocks until an exclusive flock on path can be acquired.
func Acquire(path string) (func(), error) {
	return acquireLock(path, true)
}

func acquireLock(path string, block bool) (func(), error) {
	if path == "" {
		return func() {}, nil
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, lockDirMode); err != nil {
		return nil, fmt.Errorf("create lock directory %s: %w", dir, err)
	}
	// Ensure the shared runtime lock directory keeps expected group permissions
	// even if created earlier under a permissive umask.
	if !block && filepath.Clean(dir) == filepath.Clean(runDir) {
		if err := os.Chmod(dir, lockDirMode); err != nil {
			return nil, fmt.Errorf("set lock directory mode %s: %w", dir, err)
		}
	}

	fd, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, lockFileMode)
	if err != nil {
		return nil, fmt.Errorf("open lock file %s: %w", path, err)
	}

	flockFlags := syscall.LOCK_EX
	if !block {
		flockFlags |= syscall.LOCK_NB
	}
	if err := retryFlock(int(fd.Fd()), flockFlags); err != nil {
		_ = fd.Close()
		if !block && isContendedError(err) {
			return nil, fmt.Errorf("%w: %s", ErrBusy, path)
		}
		return nil, fmt.Errorf("acquire lock %s: %w", path, err)
	}

	release := makeRelease(fd)
	if !block {
		if err := writeHolderPID(fd, path); err != nil {
			release()
			return nil, err
		}
	}
	return release, nil
}

func retryFlock(fd int, flags int) error {
	for {
		err := syscall.Flock(fd, flags)
		if !errors.Is(err, syscall.EINTR) {
			return err
		}
	}
}

func isContendedError(err error) bool {
	return errors.Is(err, syscall.EAGAIN) || errors.Is(err, syscall.EWOULDBLOCK)
}

func writeHolderPID(fd *os.File, path string) error {
	if err := fd.Truncate(0); err != nil {
		return fmt.Errorf("reset lock file %s: %w", path, err)
	}
	if _, err := fd.Seek(0, 0); err != nil {
		return fmt.Errorf("rewind lock file %s: %w", path, err)
	}
	_, _ = fmt.Fprintf(fd, "%d\n", os.Getpid())
	return nil
}

func makeRelease(fd *os.File) func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			_ = syscall.Flock(int(fd.Fd()), syscall.LOCK_UN)
			_ = fd.Close()
		})
	}
}
