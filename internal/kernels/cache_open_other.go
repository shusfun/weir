//go:build !windows

package kernels

import (
	"fmt"
	"os"
	"path/filepath"
)

func openCacheFile(path string) (*os.File, os.FileInfo, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, nil, err
	}
	if !isRegularFile(info) {
		return nil, nil, fmt.Errorf("%s 非常规文件", path)
	}
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return nil, nil, err
	}
	defer root.Close()
	f, err := root.Open(filepath.Base(path))
	if err != nil {
		return nil, nil, err
	}
	opened, err := f.Stat()
	if err != nil || !os.SameFile(opened, info) || makeFileFingerprint(opened) != makeFileFingerprint(info) {
		_ = f.Close()
		return nil, nil, fmt.Errorf("%s 在打开时发生变化", path)
	}
	return f, opened, nil
}
