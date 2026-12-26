//go:build windows

package kernels

import (
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

func openCacheFile(path string) (*os.File, os.FileInfo, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, nil, err
	}
	if !isRegularFile(info) {
		return nil, nil, fmt.Errorf("%s 非常规文件", path)
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, nil, err
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, nil, err
	}
	f := os.NewFile(uintptr(h), path)
	opened, err := f.Stat()
	if err != nil || !os.SameFile(opened, info) || makeFileFingerprint(opened) != makeFileFingerprint(info) {
		_ = f.Close()
		return nil, nil, fmt.Errorf("%s 在打开时发生变化", path)
	}
	return f, opened, nil
}
