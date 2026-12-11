//go:build windows

package kernels

import (
	"os"
	"path/filepath"
)

func replaceCacheFile(oldPath, newPath string) error {
	// Root.Rename uses Windows POSIX rename semantics when available, so a
	// serving reader can retain the old file while the new one is published.
	root, err := os.OpenRoot(filepath.Dir(newPath))
	if err != nil {
		return err
	}
	defer root.Close()
	return root.Rename(filepath.Base(oldPath), filepath.Base(newPath))
}
