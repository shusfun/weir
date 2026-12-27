//go:build !linux

package gate

import "time"

// 非 Linux（本机开发与测试）读不到 TCP_INFO：一律报告未知，不驱逐任何连接，只排队。
type unknownTCPIdle struct{}

func newTCPIdleInspector() tcpIdleInspector { return unknownTCPIdle{} }

func (unknownTCPIdle) Idle(*shaperConn, time.Time) (time.Duration, bool) { return 0, false }
