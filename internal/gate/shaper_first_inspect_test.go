package gate

import (
	"testing"
	"time"
)

// TestTCPInfoIdleEvictsOnFirstInspectionWithNonZeroBytes 复现真实内核 E2E 暴露的缺陷：
// 建连后发过数据（bytes > 0）再长时间空闲，首次检查 tcpInfoIdle 时不能因 bytes != 0 重置空闲计时。
func TestTCPInfoIdleEvictsOnFirstInspectionWithNonZeroBytes(t *testing.T) {
	t0 := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	c := &shaperConn{admittedAt: t0, changedAt: t0}

	// 1. 空闲 35 秒后首次采样，累计字节 512（握手+首包），内核两方向均已空闲 35 秒。
	t1 := t0.Add(35 * time.Second)
	idle := tcpInfoIdle(c, t1, 35000, 35000, 512)
	if idle < 30*time.Second {
		t.Fatalf("first inspection with non-zero bytes returned idle=%v, want >=30s", idle)
	}

	// 2. 第二次采样时字节增长（活跃流式连接），即使内核计时读数偏大也必须立刻重置为 0。
	t2 := t1.Add(2 * time.Second)
	idle2 := tcpInfoIdle(c, t2, 37000, 37000, 1024)
	if idle2 != 0 {
		t.Fatalf("growing bytes between inspections returned idle=%v, want 0", idle2)
	}

	// 3. 刚建连 2 秒就算内核计时异常偏大，也不能超过连接自身存活时长。
	fresh := &shaperConn{admittedAt: t0, changedAt: t0}
	idleFresh := tcpInfoIdle(fresh, t0.Add(2*time.Second), 60000, 60000, 128)
	if idleFresh > 2*time.Second {
		t.Fatalf("fresh connection idle=%v exceeded lifetime 2s", idleFresh)
	}
}
