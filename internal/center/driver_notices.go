package center

import (
	"context"

	"github.com/shusfun/weir/internal/kernelconf"
)

// incompatible 检查与另一个内核正在用的版本是否有驱动声明的不兼容。
func (s *Server) incompatible(ctx context.Context, drv kernelconf.Driver, kernel, version string) (string, error) {
	d, err := s.drivers(ctx)
	if err != nil {
		return "", err
	}
	other := "sing-box"
	if kernel == "sing-box" {
		other = "xray"
	}
	ov := s.explicitDefault(ctx, other)
	if ov == "" {
		ov = s.newestAnyArch(ctx, other)
	}
	if ov == "" {
		return "", nil
	}
	for _, p := range []string{"vless", "vmess", "trojan"} {
		if why := drv.Incompatible(other, ov, p, "reality"); why != "" {
			return why, nil
		}
	}
	if od, _, err := d.Select(other, ov); err == nil {
		for _, p := range []string{"vless", "vmess", "trojan"} {
			if why := od.Incompatible(kernel, version, p, "reality"); why != "" {
				return why, nil
			}
		}
	}
	return "", nil
}
