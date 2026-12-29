package center

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/shusfun/weir/internal/kernels"
)

// ImportKernel 把本机文件导入内核缓存（无法访问 GitHub 的机器离线导入用）。
// 写入缓存前强制校验 Linux ELF 格式与目标架构，避免错平台文件落盘后到执行阶段才失败。
func ImportKernel(path string, cfg Config, kernel, version, arch, file string) (string, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	if err := kernels.ValidateLinuxBinary(data, arch); err != nil {
		return "", err
	}
	dir := cfg.DataDir
	if dir == "" {
		dir = filepath.Join(filepath.Dir(path), "data")
	}
	return kernels.Cache{Dir: filepath.Join(dir, "kernels")}.Put(kernel, strings.TrimPrefix(version, "v"), arch, data)
}
