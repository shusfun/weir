package center

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/audit"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/user"
	"github.com/shusfun/weir/packages/contracts"
)

func TestGateStateCorruptDoesNotBlockGateOrNode(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	g := pairFakeGate(t, admin)
	ctx := context.Background()
	now := time.Now()
	if err := s.Store.Ent.Gate.UpdateOneID(int(g.id)).
		SetLastSeenAt(now).
		SetConfigRevision(3).
		SetAppliedRevision(3).
		Exec(ctx); err != nil {
		t.Fatal(err)
	}

	code, body := g.call("POST", "/api/v1/agent/state", contracts.GateState{
		StateCorrupt: true,
		Error:        "已隔离为 state.json.corrupt-123，并以新计量纪元继续运行",
	})
	if code != 200 {
		t.Fatalf("agentState status=%d body=%s", code, body)
	}

	got, err := s.Store.Ent.Gate.Get(ctx, int(g.id))
	if err != nil {
		t.Fatal(err)
	}
	if got.LastError != "" {
		t.Fatalf("state corrupt must not pollute LastError, got %q", got.LastError)
	}
	stOnline := gateObjectStateAt(got, now)
	if stOnline.Status != "ok" || stOnline.Label != "在线" {
		t.Fatalf("online corrupt gate must stay ok/在线, got %+v", stOnline)
	}
	assertObjectStateWarning(t, stOnline, "gate_state_corrupt", "状态损坏")

	nodeState := computeNodeObjectState(&ent.Node{Enabled: true, Protocol: "vless", Name: "n1"}, got, "ready", "", nodeObservation{}, false, nil, now, false)
	if nodeState.GateBlock != "" {
		t.Fatalf("node on online corrupt gate must not have gate_block, got %+v", nodeState)
	}
	if len(nodeState.Warnings) != 0 {
		t.Fatalf("node state must not inherit gate warnings, got %+v", nodeState.Warnings)
	}

	relayState := computeNodeObjectState(&ent.Node{Enabled: true, Role: "relay", Protocol: "vless", Name: "r1"}, got, "ready", "", nodeObservation{}, false, nil, now, false)
	if relayState.Status != "ok" || relayState.Label != "就绪" {
		t.Fatalf("relay node on online corrupt gate must be ok/就绪, got %+v", relayState)
	}
	if len(relayState.Warnings) != 0 {
		t.Fatalf("relay node state must not inherit gate warnings, got %+v", relayState.Warnings)
	}

	old := now.Add(-10 * time.Minute)
	got.LastSeenAt = &old
	stOffline := gateObjectStateAt(got, now)
	if stOffline.Status != "stale" || stOffline.Label != "离线" {
		t.Fatalf("offline corrupt gate must stay stale/离线, got %+v", stOffline)
	}
	assertObjectStateWarning(t, stOffline, "gate_state_corrupt", "状态损坏")
}

func assertObjectStateWarning(t *testing.T, st objectState, wantCode, wantLabel string) {
	t.Helper()
	b, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	var raw struct {
		Warnings []struct {
			Code   string `json:"code"`
			Label  string `json:"label"`
			Reason string `json:"reason"`
		} `json:"warnings"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	if len(raw.Warnings) == 0 {
		t.Fatalf("expected warnings containing %q, got JSON: %s", wantCode, string(b))
	}
	for _, w := range raw.Warnings {
		if w.Code == wantCode && w.Label == wantLabel && w.Reason != "" {
			return
		}
	}
	t.Fatalf("warning %q/%q not found in %s", wantCode, wantLabel, string(b))
}

func TestGateStateCorruptAckClearsFieldsAndAudits(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	seedSessionUser(t, s, "corrupt-ack-member@example.test", "Passw0rd-ack1", user.RoleUser, nil, "")
	member := login(t, s, "corrupt-ack-member@example.test", "Passw0rd-ack1")
	g := pairFakeGate(t, admin)
	ctx := context.Background()
	now := time.Now()
	if err := s.Store.Ent.Gate.UpdateOneID(int(g.id)).
		SetLastSeenAt(now).
		SetConfigRevision(2).
		SetAppliedRevision(2).
		Exec(ctx); err != nil {
		t.Fatal(err)
	}

	code, body := g.call("POST", "/api/v1/agent/state", contracts.GateState{
		StateCorrupt: true,
		Error:        "corrupt test",
	})
	if code != 200 {
		t.Fatalf("agentState status=%d body=%s", code, body)
	}

	// Non-admin must be rejected with 403.
	memberResp := member.do("POST", "/api/v1/admin/gates/"+itoa(int(g.id))+"/state-corrupt/ack", nil, nil)
	if memberResp.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for member ack, got %d body=%s", memberResp.Code, memberResp.Body.String())
	}

	ackResp := admin.do("POST", "/api/v1/admin/gates/"+itoa(int(g.id))+"/state-corrupt/ack", nil, nil)
	if ackResp.Code != http.StatusOK {
		t.Fatalf("admin ack status=%d body=%s", ackResp.Code, ackResp.Body.String())
	}
	var ackBody map[string]any
	if err := json.Unmarshal(ackResp.Body.Bytes(), &ackBody); err != nil {
		t.Fatalf("decode ack body: %v", err)
	}
	if ackBody["state_corrupt_reason"] != "" {
		t.Fatalf("expected ack response state_corrupt_reason empty, got %#v", ackBody["state_corrupt_reason"])
	}
	if _, hasAt := ackBody["state_corrupt_at"]; hasAt {
		t.Fatalf("expected ack response to omit state_corrupt_at, got %#v", ackBody["state_corrupt_at"])
	}

	got, err := s.Store.Ent.Gate.Get(ctx, int(g.id))
	if err != nil {
		t.Fatal(err)
	}
	st := gateObjectStateAt(got, now)
	b, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	if string(raw["warnings"]) != "[]" {
		t.Fatalf("expected empty warnings array [] after ack, got %s", string(b))
	}

	exists, err := s.Store.Ent.Audit.Query().
		Where(audit.ActionEQ("gate.state_corrupt.ack"), audit.TargetEQ(itoa(int(g.id)))).
		Exist(ctx)
	if err != nil || !exists {
		t.Fatalf("expected gate.state_corrupt.ack audit row, exists=%v err=%v", exists, err)
	}
}

func TestGateViewZeroRevisionsIsApplied(t *testing.T) {
	parallelTest(t)
	s, _ := newInstalledServer(t)
	view := s.gateView(&ent.Gate{
		ID:              1,
		Name:            "zero-rev",
		Status:          gate.StatusActive,
		ConfigRevision:  0,
		AppliedRevision: 0,
		FailedRevision:  0,
	})
	if view["state"] != "applied" {
		t.Fatalf("expected state=applied when ConfigRevision=0 and FailedRevision=0, got %v", view["state"])
	}
}

func TestFillGateListeningPortsMarksUnavailableOnError(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	g := pairFakeGate(t, admin)
	ctx := context.Background()
	gateEnt, err := s.Store.Ent.Gate.Get(ctx, int(g.id))
	if err != nil {
		t.Fatal(err)
	}
	s.Store.Ent.Node.Intercept(ent.InterceptFunc(func(next ent.Querier) ent.Querier {
		return ent.QuerierFunc(func(ctx context.Context, q ent.Query) (ent.Value, error) {
			return nil, errors.New("port owners db boom")
		})
	}))
	view := gin.H{}
	s.fillGateListeningPorts(ctx, view, gateEnt)
	if view["listening_ports_unavailable"] != true {
		t.Fatalf("expected listening_ports_unavailable=true on owner read error, got %#v", view)
	}
	if _, hasPorts := view["listening_ports"]; hasPorts {
		t.Fatalf("expected listening_ports omitted when unavailable, got %#v", view["listening_ports"])
	}
}
