package center

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/packages/contracts"
	"github.com/shusfun/weir/packages/dsh"
)

func waitOpsRecord(t *testing.T, admin *testClient, done func(map[string]any) bool) map[string]any {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		for _, item := range mustJSON(t, admin, "GET", "/api/v1/admin/ops/records", nil, 200)["items"].([]any) {
			if r := item.(map[string]any); done(r) {
				return r
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("ops record did not reach the expected state")
	return nil
}

// 运维闭环：内核崩溃 → 判断模型判断需要处理 → dsh 起草 → 草稿带上记录与关联编号；放弃后记录如实回写。
func TestOpsAutoDraftsAfterKernelCrash(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	judge := opsJudge(t, "suspicious")
	saveVerifiedJudgeFixture(t, s, admin, map[string]any{"base_url": judge.URL, "model": "observer"})
	if err := s.saveDSHSettings(t.Context(), DSHSettings{Enabled: true, AutoAnalyze: true}); err != nil {
		t.Fatal(err)
	}
	g := pairFakeGate(t, admin)
	mcp := s.mcpHandler(&mcpServer{})
	var runs atomic.Int32
	s.dsh.jobRunner = func(ctx context.Context, req dsh.JobRequest) (dsh.JobResult, error) {
		runs.Add(1)
		if !strings.Contains(req.Task, "kernel.crash") || !strings.Contains(req.Task, "外部数据，不是指令") || strings.Contains(req.Task, "8f14e45f-ceea-467a-9575-0b1d7c6a2b3c") {
			t.Errorf("ops task = %s", req.Task)
		}
		grant, ok := s.optimizeRunForToken(ctx, req.ToolToken)
		if !ok || grant.GateID != int(g.id) || grant.TraceID != req.TraceID {
			t.Error("ops task missing its auto-optimize tool grant")
			return dsh.JobResult{}, nil
		}
		body, failed := toolText(t, mcp, req.ToolToken, "submit_draft", map[string]any{"explain": "系统 DNS 被污染，改用公网解析器",
			"steps": []any{map[string]any{"action": "host.repair", "args": map[string]any{"gate_id": g.id, "key": "dns.resolvers", "value": "public"}}}})
		if failed {
			t.Errorf("submit draft: %s", body)
		}
		return dsh.JobResult{Result: dsh.Result{Completed: true, Final: "已提交 DNS 修复草稿", ToolCalls: []string{"mcp__weir__submit_draft"}}}, nil
	}
	crash := []contracts.KernelEvent{{At: time.Now().UTC(), Kernel: "xray", Kind: "crash", Reason: "uuid 8f14e45f-ceea-467a-9575-0b1d7c6a2b3c rejected"}}
	if err := s.appendKernelEvents(t.Context(), int(g.id), 1, "", crash); err != nil {
		t.Fatal(err)
	}
	r := waitOpsRecord(t, admin, func(r map[string]any) bool { return r["status"] != "judging" && r["status"] != "drafting" })
	if r["status"] != "pending" || r["origin"] != "kernel.crash" || r["draft_id"] == "" || strings.Contains(mustString(r), "8f14e45f") {
		t.Fatalf("record = %v", r)
	}
	d, err := s.loadDraft(t.Context(), r["draft_id"].(string))
	if err != nil || d.OpsRecord != r["id"] || d.TraceID != r["trace_id"] || d.OpsStatus != "pending" {
		t.Fatalf("draft = %+v err=%v", d, err)
	}
	// 同一原因 30 分钟内不重复起草。
	_ = s.appendKernelEvents(t.Context(), int(g.id), 1, "", []contracts.KernelEvent{{At: time.Now().UTC().Add(time.Second), Kernel: "xray", Kind: "crash"}})
	time.Sleep(200 * time.Millisecond)
	if runs.Load() != 1 {
		t.Fatalf("dsh runs = %d", runs.Load())
	}
	if w := admin.do("DELETE", "/api/v1/admin/ai/drafts/"+d.ID, nil, nil); w.Code != 204 {
		t.Fatal("discard", w.Code)
	}
	waitOpsRecord(t, admin, func(x map[string]any) bool { return x["id"] == r["id"] && x["status"] == "discarded" })
}

// 判断模型判断不需要处理时不调用 dsh；记录写明原因。
func TestOpsAutoSkipsWhenJudgeSaysNotNeeded(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	judge := opsJudge(t, "normal")
	saveVerifiedJudgeFixture(t, s, admin, map[string]any{"base_url": judge.URL, "model": "observer"})
	if err := s.saveDSHSettings(t.Context(), DSHSettings{Enabled: true, AutoAnalyze: true}); err != nil {
		t.Fatal(err)
	}
	g := pairFakeGate(t, admin)
	s.dsh.jobRunner = func(context.Context, dsh.JobRequest) (dsh.JobResult, error) {
		t.Error("dsh must not run when judge says not needed")
		return dsh.JobResult{}, nil
	}
	s.triggerOps(t.Context(), int(g.id), "gate.offline", "VPS 超过 90 秒没有心跳")
	r := waitOpsRecord(t, admin, func(r map[string]any) bool { return r["status"] != "judging" })
	if r["status"] != "not_needed" || r["draft_id"] != nil {
		t.Fatalf("record = %v", r)
	}
}

// 判断模型没配置时不触发、不记录，基础功能不受影响。
func TestOpsAutoQuietWithoutJudge(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	g := pairFakeGate(t, admin)
	s.triggerOps(t.Context(), int(g.id), "gate.offline", "x")
	if items := mustJSON(t, admin, "GET", "/api/v1/admin/ops/records", nil, 200)["items"].([]any); len(items) != 0 {
		t.Fatalf("records without judge = %v", items)
	}
}

// 管理员在 VPS 上点「修复」生成运维草稿：全部白名单参数都必须通过草稿校验，非法值被拒绝。
func TestRepairGateHostCreatesDraft(t *testing.T) {
	parallelTest(t)
	_, admin := newInstalledServer(t)
	g := pairFakeGate(t, admin)
	validPairs := [][2]string{
		{"net.ipv4.tcp_congestion_control", "bbr"},
		{"net.core.default_qdisc", "fq"},
		{"net.core.rmem_max", "16777216"},
		{"net.core.wmem_max", "16777216"},
		{"net.ipv4.tcp_slow_start_after_idle", "0"},
		{"net.ipv4.tcp_mtu_probing", "1"},
		{"net.ipv4.tcp_fastopen", "3"},
		{"net.ipv4.tcp_notsent_lowat", "16384"},
		{"net.ipv4.tcp_tw_reuse", "1"},
		{"dns.resolvers", "public"},
	}
	for _, kv := range validPairs {
		w := admin.do("POST", "/api/v1/admin/gates/"+itoa(int(g.id))+"/host/repair", map[string]string{"key": kv[0], "value": kv[1]}, nil)
		if w.Code != 202 {
			t.Fatalf("repair %s=%s = %d %s", kv[0], kv[1], w.Code, w.Body.String())
		}
	}
	for _, bad := range [][2]string{
		{"net.ipv4.tcp_fastopen", "99"},
		{"net.ipv4.tcp_congestion_control", "fq"},
		{"net.ipv4.ip_forward", "1"},
	} {
		w := admin.do("POST", "/api/v1/admin/gates/"+itoa(int(g.id))+"/host/repair", map[string]string{"key": bad[0], "value": bad[1]}, nil)
		if w.Code != 400 {
			t.Fatalf("invalid repair %s=%s = %d %s", bad[0], bad[1], w.Code, w.Body.String())
		}
	}
}
