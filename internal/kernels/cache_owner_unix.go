//go:build unix

package kernels

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

type cacheOwner struct {
	base     string
	uid, gid int
}

func cacheOwnerFor(dir string) (cacheOwner, error) {
	if os.Geteuid() != 0 {
		return cacheOwner{}, nil
	}
	for path := filepath.Clean(dir); ; path = filepath.Dir(path) {
		info, err := os.Stat(path)
		if err == nil {
			if !info.IsDir() {
				return cacheOwner{}, fmt.Errorf("cache directory %s is not a directory", path)
			}
			stat := info.Sys().(*syscall.Stat_t)
			if stat.Uid != 0 {
				return cacheOwner{base: path, uid: int(stat.Uid), gid: int(stat.Gid)}, nil
			}
			// An older root import may already have created the cache root.
			if path != filepath.Clean(dir) {
				return cacheOwner{}, nil
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return cacheOwner{}, err
		}
		if filepath.Dir(path) == path {
			return cacheOwner{}, nil
		}
	}
}

func (owner cacheOwner) mkdirAll(path string, mode os.FileMode) error {
	if owner.base == "" {
		return os.MkdirAll(path, mode)
	}
	if filepath.Clean(path) == owner.base {
		return nil
	}
	if filepath.Dir(path) == path {
		return fmt.Errorf("cache directory %s is outside %s", path, owner.base)
	}
	if err := owner.mkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.Mkdir(path, mode); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("cache directory %s is not a directory", path)
	}
	if stat := info.Sys().(*syscall.Stat_t); int(stat.Uid) == owner.uid && int(stat.Gid) == owner.gid {
		return nil
	}
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	opened, err := dir.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(info, opened) {
		return fmt.Errorf("cache directory %s changed while opening", path)
	}
	if err := dir.Chmod(opened.Mode().Perm() | 0o700); err != nil {
		return err
	}
	return owner.apply(dir)
}

func (owner cacheOwner) prepareLock(path string) error {
	if owner.base == "" {
		return nil
	}
	dir := filepath.Dir(path)
	if err := owner.mkdirAll(dir, 0o750); err != nil {
		return err
	}
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("cache lock %s is not a regular file", path)
		}
		if stat := info.Sys().(*syscall.Stat_t); int(stat.Uid) == owner.uid && int(stat.Gid) == owner.gid {
			return nil
		}
		file, _, err := openCacheFile(path)
		if err != nil {
			return err
		}
		defer file.Close()
		if err := file.Chmod(0o640); err != nil {
			return err
		}
		return owner.apply(file)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	// Set ownership before making the lock visible. A racing service process
	// can publish the same name first, so never replace an existing lock inode.
	temp, err := writeCacheTemp(dir, ".lock-*.new", nil, 0o640, owner)
	if err != nil {
		return err
	}
	defer os.Remove(temp)
	if err := os.Link(temp, path); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	return nil
}

func (owner cacheOwner) apply(file *os.File) error {
	if owner.base == "" {
		return nil
	}
	return file.Chown(owner.uid, owner.gid)
}
