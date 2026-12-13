//go:build windows

package selfupdate

import (
	"errors"
	"os"

	"github.com/shusfun/weir/internal/lockfile"
)

func tryAcquireRequestLock(path string) (func(), error) {
	if st, err := os.Lstat(path); err == nil && !st.Mode().IsRegular() {
		return nil, errors.New("请求锁文件无效")
	}
	return lockfile.TryAcquire(path)
}
