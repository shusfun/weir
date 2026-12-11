//go:build linux

package kernels

import (
	"os"
	"syscall"
)

type fileFingerprint struct {
	Dev         uint64
	Ino         uint64
	Size        int64
	Mode        os.FileMode
	ModTimeNano int64
	CtimSec     int64
	CtimNsec    int64
}

func isRegularFile(info os.FileInfo) bool { return info != nil && info.Mode().IsRegular() }

func replaceCacheFile(oldPath, newPath string) error { return os.Rename(oldPath, newPath) }

func makeFileFingerprint(info os.FileInfo) fileFingerprint {
	if info == nil {
		return fileFingerprint{}
	}
	fp := fileFingerprint{Size: info.Size(), Mode: info.Mode(), ModTimeNano: info.ModTime().UnixNano()}
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		fp.Dev = uint64(st.Dev)
		fp.Ino = uint64(st.Ino)
		fp.CtimSec = st.Ctim.Sec
		fp.CtimNsec = st.Ctim.Nsec
	}
	return fp
}
