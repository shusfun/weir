//go:build linux

package gate

import (
	"time"

	"golang.org/x/sys/unix"
)

// linuxTCPIdle 读客户端一侧回环连接的 TCP_INFO：两个方向最近一次收发数据距今的毫秒数取小者，
// 再用累计字节（Bytes_sent + Bytes_received）的增量复核——字节有变化就从这次采样重新计空闲，
// 防止内核计时器与实际转发不一致时误杀正在传输的连接。
type linuxTCPIdle struct {
	read func(c *shaperConn) (*unix.TCPInfo, error)
}

func newTCPIdleInspector() tcpIdleInspector { return linuxTCPIdle{read: readTCPInfo} }

func readTCPInfo(c *shaperConn) (*unix.TCPInfo, error) {
	raw, err := c.client.SyscallConn()
	if err != nil {
		return nil, err
	}
	var info *unix.TCPInfo
	var sockErr error
	if err = raw.Control(func(fd uintptr) {
		info, sockErr = unix.GetsockoptTCPInfo(int(fd), unix.IPPROTO_TCP, unix.TCP_INFO)
	}); err != nil {
		return nil, err
	}
	return info, sockErr
}

func (l linuxTCPIdle) Idle(c *shaperConn, now time.Time) (time.Duration, bool) {
	info, err := l.read(c)
	if err != nil || info == nil {
		return 0, false
	}
	return tcpInfoIdle(c, now, info.Last_data_recv, info.Last_data_sent, info.Bytes_sent+info.Bytes_received), true
}
