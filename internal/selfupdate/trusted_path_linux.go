//go:build linux

package selfupdate

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

// Every ancestor is part of the approval boundary: an unprivileged owner of
// a parent could replace an otherwise root-owned runtime directory.
func trustedDirectoryPath(dir string) error {
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir {
		return errors.New("deployment path must be absolute and clean")
	}
	leaf := true
	for {
		info, err := os.Lstat(dir)
		if err != nil {
			return err
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		// A root-owned sticky ancestor (such as /tmp) protects root-owned
		// descendants against rename; the approved leaf itself stays immutable.
		writable := info.Mode().Perm()&0022 != 0
		if !ok || stat.Uid != 0 || !info.IsDir() || writable && (leaf || info.Mode()&os.ModeSticky == 0) {
			return errors.New("untrusted deployment path")
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return nil
		}
		dir = parent
		leaf = false
	}
}

func TrustedDirectory(dir string) error { return trustedDirectoryPath(dir) }

func TrustedFile(path string) error {
	if err := trustedDirectoryPath(filepath.Dir(path)); err != nil {
		return err
	}
	i, err := os.Lstat(path)
	if err != nil {
		return err
	}
	st, ok := i.Sys().(*syscall.Stat_t)
	if !ok || st.Uid != 0 || !i.Mode().IsRegular() || i.Mode().Perm()&0022 != 0 {
		return errors.New("untrusted file")
	}
	return nil
}
