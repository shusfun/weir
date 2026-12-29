package center

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/packages/dsh"
)

// TestCloseInflightDSHBlocksInDraftPlan 确定性复现：
// 进行中的 dsh 分析通过 MCP 提交 proxy.group_update 草稿并阻塞在草稿规划的节点目录查询时调用 s.Close()；
// 修复前 s.Close() 会在 waitBG(5s) 超时后关闭并置空 s.Store，放开钩子后触发空指针 panic；
// 修复后 s.Close() 必须等待进行中的工作结束才关闭存储，被中断的调用返回错误且不 panic。
func TestCloseInflightDSHBlocksInDraftPlan(t *testing.T) {
	parallelTest(t)
	s, _, g, uid, groupID, nid1 := setupAIRouteOpsTest(t, "suspicious")

	var findings atomic.Value
	findings.Store([]aiRouteFinding{{
		Kind:    aiFindingSplitExit,
		UserID:  uid,
		GroupID: groupID,
		GateID:  int(g.id),
		Detail:  "AI 组存在两个出口",
	}})
	stubAIRouteFindings(t, s, func(context.Context) ([]aiRouteFinding, error) {
		return findings.Load().([]aiRouteFinding), nil
	})

	var inSubmitDraft atomic.Bool
	var blockedOnce atomic.Bool
	entered := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseHook := func() {
		releaseOnce.Do(func() { close(release) })
	}
	t.Cleanup(releaseHook)

	var ctxErrAtRelease atomic.Value
	s.Store.Ent.Resource.Intercept(ent.InterceptFunc(func(next ent.Querier) ent.Querier {
		return ent.QuerierFunc(func(ctx context.Context, q ent.Query) (ent.Value, error) {
			if inSubmitDraft.Load() && !blockedOnce.Swap(true) {
				close(entered)
				<-release
				if err := ctx.Err(); err != nil {
					ctxErrAtRelease.Store(err)
				}
			}
			return next.Query(ctx, q)
		})
	}))

	mcp := s.mcpHandler(&mcpServer{})
	callDone := make(chan struct{})
	var callText string
	var callFailed atomic.Bool
	var callDoneOrder atomic.Int32
	var seq atomic.Int32

	s.dsh.jobRunner = func(ctx context.Context, req dsh.JobRequest) (dsh.JobResult, error) {
		defer close(callDone)
		u := s.Store.Ent.User.GetX(ctx, uid)
		rev := mustLoadPolicy(t, u).Revision
		inSubmitDraft.Store(true)
		body, failed := toolText(t, mcp, req.ToolToken, "submit_draft", map[string]any{
			"explain": "收敛 AI 组为单一固定节点",
			"steps": []any{map[string]any{
				"action": "proxy.group_update",
				"args": map[string]any{
					"user_id":  uid,
					"group_id": groupID,
					"revision": rev,
					"name":     "AI",
					"kind":     "fallback",
					"members":  "node:" + itoa(nid1),
				},
			}},
		})
		inSubmitDraft.Store(false)
		callText = body
		callFailed.Store(failed)
		callDoneOrder.Store(seq.Add(1))
		return dsh.JobResult{Result: dsh.Result{Completed: !failed, Final: body}}, nil
	}

	s.patrolAIRoutes(t.Context())

	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("draft planning did not reach blocked Resource query hook")
	}

	closeDone := make(chan struct{})
	var closeDoneOrder atomic.Int32
	go func() {
		s.Close()
		closeDoneOrder.Store(seq.Add(1))
		close(closeDone)
	}()

	// 旧实现 waitBG(5s) 超时后会强行关闭并置空 s.Store，从而在放开钩子前就返回 closeDone。
	closedEarly := false
	select {
	case <-closeDone:
		closedEarly = true
	case <-time.After(5500 * time.Millisecond):
	}

	releaseHook()

	select {
	case <-callDone:
	case <-time.After(10 * time.Second):
		t.Fatal("in-flight dsh MCP call did not finish after hook release")
	}
	select {
	case <-closeDone:
	case <-time.After(10 * time.Second):
		t.Fatal("Server.Close did not finish after in-flight call returned")
	}

	if closedEarly {
		t.Fatalf("Server.Close returned before in-flight MCP draft plan finished (closeOrder=%d callOrder=%d)", closeDoneOrder.Load(), callDoneOrder.Load())
	}
	if callDoneOrder.Load() >= closeDoneOrder.Load() {
		t.Fatalf("Server.Close finished before in-flight MCP draft plan returned (callOrder=%d closeOrder=%d)", callDoneOrder.Load(), closeDoneOrder.Load())
	}
	if !callFailed.Load() {
		t.Fatalf("expected interrupted submit_draft call to return error, got success: %s", callText)
	}
	if err, _ := ctxErrAtRelease.Load().(error); !errors.Is(err, context.Canceled) {
		if !strings.Contains(callText, context.Canceled.Error()) {
			t.Fatalf("expected canceled context during shutdown, ctxErr=%v body=%s", err, callText)
		}
	}
}
