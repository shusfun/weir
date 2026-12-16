package gate

import (
	"os"
	"testing"
)

func TestConflictsPreciseSelfPortExemption(t *testing.T) {
	selfPID := os.Getpid()
	if selfPID <= 0 {
		t.Fatalf("unexpected self pid %d", selfPID)
	}
	ours := map[int]bool{9001: true}
	pids := map[int][]int{
		443:   {selfPID},       // edgefront 当前已持有的监听端口
		8443:  {selfPID},       // Helper 自身浏览器测试或管理端口（未豁免）
		24001: {9001},          // 本项目内核占用端口
		9443:  {selfPID, 7777}, // 与外部进程共享端口
		8080:  {8888},          // 其他外部进程占用端口
	}
	exempt := map[int]bool{443: true}

	if got := conflicts([]int{443, 24001}, pids, ours, exempt); got != 0 {
		t.Fatalf("exempt edgefront rebind port 443 and kernel port 24001 reported conflict: %d", got)
	}
	// 禁止整体豁免 selfPID：Helper 自身未在 exempt 中的端口 8443 必须被检出冲突。
	if got := conflicts([]int{443, 8443}, pids, ours, exempt); got != 8443 {
		t.Fatalf("non-exempt self port 8443 conflict = %d, want 8443", got)
	}
	// 没有传 exempt 时，即便是 edgefront 已有端口也不应无条件放行。
	if got := conflicts([]int{443}, pids, ours); got != 443 {
		t.Fatalf("unexempted self port 443 = %d, want 443", got)
	}
	// 同一端口被 selfPID 与另一外部 PID 共占时，仍应视为冲突。
	if got := conflictsForSelf([]int{9443}, pids, ours, selfPID, map[int]bool{9443: true}); got != 9443 {
		t.Fatalf("shared port with external process = %d, want 9443", got)
	}
	// 外部进程占用端口必须检出。
	if got := conflicts([]int{443, 8080}, pids, ours, exempt); got != 8080 {
		t.Fatalf("external port 8080 = %d, want 8080", got)
	}
}
