//go:build !unix && !windows

package kernels

import "os"

func replaceCacheFile(oldPath, newPath string) error { return os.Rename(oldPath, newPath) }

type fileFingerprint struct {
	Size        int64
	Mode        os.FileMode
	ModTimeNano int64
}

func isRegularFile(info os.FileInfo) bool { return info != nil && info.Mode().IsRegular() }

func makeFileFingerprint(info os.FileInfo) fileFingerprint {
	if info == nil {
		return fileFingerprint{}
	}
	return fileFingerprint{Size: info.Size(), Mode: info.Mode(), ModTimeNano: info.ModTime().UnixNano()}
}
