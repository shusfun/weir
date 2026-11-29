//go:build !windows

package gate

import (
	"os"
	"syscall"
)

// signalTerminate 先请求内核优雅退出，让 sing-box / xray 有机会发出 QUIC CONNECTION_CLOSE 与关闭监听，
// 避免直接 SIGKILL 导致 Hysteria2 / TUIC 客户端长时间卡死在旧会话超时上。
func signalTerminate(p *os.Process) bool {
	return p != nil && p.Signal(syscall.SIGTERM) == nil
}
