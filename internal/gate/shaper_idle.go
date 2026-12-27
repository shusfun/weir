package gate

import "time"

// tcpInfoIdle 合并内核空闲计时与字节增量：首次采样以内核空闲与连接存活时长建基线，
// 后续若两次采样间累计字节有增长则立刻清零空闲计时；返回三者中的最短时长。
// 调用方持有准入池的锁。
func tcpInfoIdle(c *shaperConn, now time.Time, lastRecvMS, lastSentMS uint32, bytes uint64) time.Duration {
	kernelIdle := time.Duration(min(lastRecvMS, lastSentMS)) * time.Millisecond
	lifetime := max(time.Duration(0), now.Sub(c.admittedAt))
	if !c.bytesSampled {
		c.bytes, c.bytesSampled = bytes, true
		c.changedAt = now.Add(-min(kernelIdle, lifetime))
	} else if bytes != c.bytes {
		c.bytes, c.changedAt = bytes, now
	}
	return min(min(kernelIdle, lifetime), max(time.Duration(0), now.Sub(c.changedAt)))
}
