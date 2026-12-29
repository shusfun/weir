package center

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
)

type notifyLogHandler struct {
	mu      sync.Mutex
	buf     bytes.Buffer
	inner   slog.Handler
	match   string
	matched chan struct{}
	once    sync.Once
}

func newNotifyLogHandler(match string) *notifyLogHandler {
	h := &notifyLogHandler{
		match:   match,
		matched: make(chan struct{}),
	}
	h.inner = slog.NewTextHandler(&h.buf, &slog.HandlerOptions{Level: slog.LevelDebug})
	return h
}

func (h *notifyLogHandler) Enabled(ctx context.Context, lvl slog.Level) bool {
	return h.inner.Enabled(ctx, lvl)
}

func (h *notifyLogHandler) Handle(ctx context.Context, r slog.Record) error {
	h.mu.Lock()
	err := h.inner.Handle(ctx, r)
	text := h.buf.String()
	h.mu.Unlock()
	if h.match != "" && strings.Contains(text, h.match) {
		h.once.Do(func() { close(h.matched) })
	}
	return err
}

func (h *notifyLogHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &wrapNotifyHandler{parent: h, inner: h.inner.WithAttrs(attrs)}
}

func (h *notifyLogHandler) WithGroup(name string) slog.Handler {
	return &wrapNotifyHandler{parent: h, inner: h.inner.WithGroup(name)}
}

func (h *notifyLogHandler) String() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.buf.String()
}

type wrapNotifyHandler struct {
	parent *notifyLogHandler
	inner  slog.Handler
}

func (w *wrapNotifyHandler) Enabled(ctx context.Context, lvl slog.Level) bool {
	return w.inner.Enabled(ctx, lvl)
}

func (w *wrapNotifyHandler) Handle(ctx context.Context, r slog.Record) error {
	w.parent.mu.Lock()
	err := w.inner.Handle(ctx, r)
	text := w.parent.buf.String()
	w.parent.mu.Unlock()
	if w.parent.match != "" && strings.Contains(text, w.parent.match) {
		w.parent.once.Do(func() { close(w.parent.matched) })
	}
	return err
}

func (w *wrapNotifyHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &wrapNotifyHandler{parent: w.parent, inner: w.inner.WithAttrs(attrs)}
}

func (w *wrapNotifyHandler) WithGroup(name string) slog.Handler {
	return &wrapNotifyHandler{parent: w.parent, inner: w.inner.WithGroup(name)}
}

func TestCloseInflightDSHUnresponsiveWorkLogsErrorAndWaits(t *testing.T) {
	s, _, _, uid, groupID, nid1 := setupAIRouteOpsTest(t, "suspicious")
	s.hooks.shutdownWaitTimeout = 80 * time.Millisecond

	origLogger := slog.Default()
	logH := newNotifyLogHandler("mcp.tool:submit_draft")
	slog.SetDefault(slog.New(logH))
	t.Cleanup(func() { slog.SetDefault(origLogger) })

	entered := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseHook := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseHook)
	var blockedOnce atomic.Bool
	var inCall atomic.Bool

	s.Store.Ent.Resource.Intercept(ent.InterceptFunc(func(next ent.Querier) ent.Querier {
		return ent.QuerierFunc(func(ctx context.Context, q ent.Query) (ent.Value, error) {
			if inCall.Load() && !blockedOnce.Swap(true) {
				close(entered)
				<-release
			}
			return next.Query(ctx, q)
		})
	}))

	u := s.Store.Ent.User.GetX(t.Context(), uid)
	rev := mustLoadPolicy(t, u).Revision
	rawArgs, _ := json.Marshal(map[string]any{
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

	callDone := make(chan struct{})
	var callText string
	var callFailed bool
	var seq atomic.Int32
	var callOrder, closeOrder atomic.Int32

	go func() {
		defer close(callDone)
		inCall.Store(true)
		callText, callFailed = s.callTool(t.Context(), DraftOriginOpsAnalysis, "submit_draft", rawArgs)
		inCall.Store(false)
		callOrder.Store(seq.Add(1))
	}()

	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("callTool submit_draft did not reach draft planning Resource query")
	}

	closeDone := make(chan struct{})
	go func() {
		s.Close()
		closeOrder.Store(seq.Add(1))
		close(closeDone)
	}()

	select {
	case <-logH.matched:
	case <-time.After(5 * time.Second):
		t.Fatalf("expected slog.Error naming mcp.tool:submit_draft after shutdown timeout, logs=%s", logH.String())
	}

	if logs := logH.String(); !strings.Contains(logs, "level=ERROR") || !strings.Contains(logs, "mcp.tool:submit_draft") {
		t.Fatalf("expected ERROR log with active stage mcp.tool:submit_draft, got: %s", logs)
	}

	select {
	case <-closeDone:
		t.Fatal("Server.Close returned while mcp.tool:submit_draft was still blocked")
	default:
	}
	if _, ready := s.storeSnapshot(); !ready {
		t.Fatal("store was marked closed while mcp.tool:submit_draft was still running")
	}

	releaseHook()

	select {
	case <-callDone:
	case <-time.After(10 * time.Second):
		t.Fatal("callTool did not exit after hook release")
	}
	select {
	case <-closeDone:
	case <-time.After(10 * time.Second):
		t.Fatal("Server.Close did not exit after callTool returned")
	}

	if !callFailed {
		t.Fatalf("expected canceled submit_draft call to return error, got success: %s", callText)
	}
	if callOrder.Load() >= closeOrder.Load() {
		t.Fatalf("Server.Close returned before callTool finished (callOrder=%d closeOrder=%d)", callOrder.Load(), closeOrder.Load())
	}
	if _, ready := s.storeSnapshot(); ready {
		t.Fatal("expected storeSnapshot ready=false after Server.Close completed")
	}
}

func TestCloseInflightDSHReleaseBudgetAfterStoreClosed(t *testing.T) {
	s, _ := newInstalledServer(t)
	origLogger := slog.Default()
	logH := newNotifyLogHandler("ai budget release skipped: store closed")
	slog.SetDefault(slog.New(logH))
	t.Cleanup(func() { slog.SetDefault(origLogger) })

	policy := defaultAICostPolicy()
	policy.DailyAutoRunsLimit = 10
	policy.AutoRunCooldownSeconds = 0
	if err := s.saveAICostPolicy(t.Context(), policy); err != nil {
		t.Fatalf("saveAICostPolicy: %v", err)
	}
	releaseBudget, _, err := s.checkAndReserveAIRun(context.WithValue(t.Context(), automaticDraftKey{}, true), true, "edge-optimize")
	if err != nil {
		t.Fatalf("checkAndReserveAIRun: %v", err)
	}

	s.Close()
	releaseBudget()

	if logs := logH.String(); !strings.Contains(logs, "ai budget release skipped: store closed") || !strings.Contains(logs, errStoreClosed.Error()) {
		t.Fatalf("expected store-closed warning from releaseBudget, got logs=%s", logs)
	}
}

func TestCloseInflightDSHDirectMCPCallCanceledAndWaited(t *testing.T) {
	parallelTest(t)
	s, _, _, uid, groupID, nid1 := setupAIRouteOpsTest(t, "suspicious")
	m, err := s.ensureMCP()
	if err != nil {
		t.Fatal(err)
	}
	h := s.mcpHandler(m)

	entered := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseHook := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseHook)
	var blockedOnce atomic.Bool
	var inCall atomic.Bool
	ctxCanceled := make(chan error, 1)

	s.Store.Ent.Resource.Intercept(ent.InterceptFunc(func(next ent.Querier) ent.Querier {
		return ent.QuerierFunc(func(ctx context.Context, q ent.Query) (ent.Value, error) {
			if inCall.Load() && !blockedOnce.Swap(true) {
				close(entered)
				<-ctx.Done()
				ctxCanceled <- ctx.Err()
				<-release
			}
			return next.Query(ctx, q)
		})
	}))

	u := s.Store.Ent.User.GetX(t.Context(), uid)
	rev := mustLoadPolicy(t, u).Revision
	callDone := make(chan struct{})
	var callText string
	var callFailed bool
	var seq atomic.Int32
	var callOrder, closeOrder atomic.Int32

	go func() {
		defer close(callDone)
		inCall.Store(true)
		callText, callFailed = toolText(t, h, m.observationToken, "submit_draft", map[string]any{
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
		inCall.Store(false)
		callOrder.Store(seq.Add(1))
	}()

	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("direct MCP submit_draft did not reach draft planning Resource query")
	}

	closeDone := make(chan struct{})
	go func() {
		s.Close()
		closeOrder.Store(seq.Add(1))
		close(closeDone)
	}()

	select {
	case err := <-ctxCanceled:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Server.Close did not cancel direct MCP tool call context")
	}

	select {
	case <-closeDone:
		t.Fatal("Server.Close returned while direct MCP tool call was still in flight")
	default:
	}

	releaseHook()

	select {
	case <-callDone:
	case <-time.After(10 * time.Second):
		t.Fatal("direct MCP tool call did not finish after release")
	}
	select {
	case <-closeDone:
	case <-time.After(10 * time.Second):
		t.Fatal("Server.Close did not finish after direct MCP tool call returned")
	}

	if !callFailed {
		t.Fatalf("expected canceled direct MCP call to fail, got success: %s", callText)
	}
	if callOrder.Load() >= closeOrder.Load() {
		t.Fatalf("Server.Close returned before direct MCP call finished (callOrder=%d closeOrder=%d)", callOrder.Load(), closeOrder.Load())
	}

	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	req.Header.Set("Authorization", "Bearer "+m.observationToken)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 for MCP request after Close, got %d %s", w.Code, w.Body.String())
	}
}
