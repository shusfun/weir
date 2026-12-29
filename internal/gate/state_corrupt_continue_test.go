package gate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/packages/contracts"
)

func TestC14CorruptStateContinuesAndRemembersQuarantine(t *testing.T) {
	dir := t.TempDir()
	statePath := filepath.Join(dir, "state.json")
	corruptContent := `{"epoch":"old-epoch","revoked":true,"totals":`
	if err := os.WriteFile(statePath, []byte(corruptContent), 0o600); err != nil {
		t.Fatal(err)
	}

	var logBuf bytes.Buffer
	origOut := log.Writer()
	origFlags := log.Flags()
	log.SetOutput(&logBuf)
	log.SetFlags(0)
	t.Cleanup(func() {
		log.SetOutput(origOut)
		log.SetFlags(origFlags)
	})

	// 首次启动：损坏文件被隔离，不报错、不拒启，返回新纪元状态。
	st1, err := loadState(statePath)
	if err != nil {
		t.Fatalf("first loadState with corrupt state.json must not fail, got err=%v", err)
	}
	if st1.Epoch == "" || st1.Epoch == "old-epoch" {
		t.Fatalf("expected fresh Epoch after corrupt recovery, got %q", st1.Epoch)
	}
	if st1.Config != nil || st1.Applied != 0 || st1.Revoked {
		t.Fatalf("expected clean state after corrupt recovery, got applied=%d revoked=%v config_nil=%v", st1.Applied, st1.Revoked, st1.Config == nil)
	}
	matches, globErr := filepath.Glob(statePath + ".corrupt-*")
	if globErr != nil {
		t.Fatal(globErr)
	}
	if len(matches) != 1 {
		t.Fatalf("expected 1 quarantined file, got %v", matches)
	}
	if !strings.Contains(logBuf.String(), "operation=gate.state.load outcome=corrupt") {
		t.Fatalf("expected corrupt load log on first startup, got %q", logBuf.String())
	}

	// 第二次启动：state.json 不存在但存在 .corrupt-*，仍应进入损坏恢复，不能当成首次安装静默处理。
	logBuf.Reset()
	st2, err := loadState(statePath)
	if err != nil {
		t.Fatalf("second loadState with prior quarantine must not fail, got err=%v", err)
	}
	if st2.Epoch == "" || st2.Epoch == st1.Epoch {
		t.Fatalf("expected a new Epoch on second recovery load, got st1=%q st2=%q", st1.Epoch, st2.Epoch)
	}
	if !strings.Contains(logBuf.String(), "operation=gate.state.load outcome=corrupt") {
		t.Fatalf("expected corrupt recovery log on second startup with existing quarantine, got %q", logBuf.String())
	}
}

func TestC14SecondStartWithQuarantineIsNotSilentFreshInstall(t *testing.T) {
	dir := t.TempDir()
	statePath := filepath.Join(dir, "state.json")
	if err := os.WriteFile(statePath+".corrupt-1798525000-deadbeef", []byte(`{bad`), 0o600); err != nil {
		t.Fatal(err)
	}

	var logBuf bytes.Buffer
	origOut := log.Writer()
	origFlags := log.Flags()
	log.SetOutput(&logBuf)
	log.SetFlags(0)
	t.Cleanup(func() {
		log.SetOutput(origOut)
		log.SetFlags(origFlags)
	})

	st, err := loadState(statePath)
	if err != nil {
		t.Fatalf("loadState with prior quarantine must not fail, got err=%v", err)
	}
	if st.Epoch == "" {
		t.Fatal("expected fresh Epoch on quarantine recovery")
	}
	if !strings.Contains(logBuf.String(), "operation=gate.state.load outcome=corrupt") {
		t.Fatalf("expected corrupt recovery log instead of silent fresh install, got %q", logBuf.String())
	}
}

func TestC14CorruptRecoveryRevokedBlocksApplyAndPersists(t *testing.T) {
	var applyCalls, pollCalls, stateCalls atomic.Int32
	_, hc := startMockHelper(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/status":
			_ = json.NewEncoder(w).Encode(HelperStatus{Installed: map[string][]string{}, Running: map[string]int{}, Certs: map[string]string{}})
		case "/apply":
			applyCalls.Add(1)
			_ = json.NewEncoder(w).Encode(ApplyResult{OK: true, Mode: contracts.ApplyUnchanged, PID: map[string]int{}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))

	var sawStateCorrupt atomic.Bool
	a := newLoopTestAgent(t, hc, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/agent/state":
			stateCalls.Add(1)
			var st contracts.GateState
			_ = json.NewDecoder(r.Body).Decode(&st)
			if st.StateCorrupt && strings.HasPrefix(st.Error, contracts.GateStateCorruptPrefix) {
				sawStateCorrupt.Store(true)
			}
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":{"code":"gate_revoked","message":"revoked"}}`))
		case "/api/v1/agent/poll":
			pollCalls.Add(1)
			_ = json.NewEncoder(w).Encode(contracts.AgentPollReply{
				Protocol:          contracts.AgentProtocol,
				MeterProtocol:     2,
				HeartbeatProtocol: contracts.HeartbeatProtocol,
				Config:            &contracts.GateConfig{Revision: 1},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	statePath := a.statePath()
	if err := os.WriteFile(statePath, []byte(`{"epoch":"old","revoked":true,"config":`), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := loadState(statePath)
	if err != nil {
		t.Fatal(err)
	}
	a.st = st

	if _, err := a.applyConfig(t.Context(), contracts.GateConfig{Revision: 1}, nil); !errors.Is(err, errStateCorruptAwaitingCenter) {
		t.Fatalf("expected applyConfig blocked while awaiting center ack, got %v", err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	a.workerLoop(ctx)

	if !sawStateCorrupt.Load() || stateCalls.Load() != 1 {
		t.Fatalf("expected StateCorrupt report to center, saw=%v calls=%d", sawStateCorrupt.Load(), stateCalls.Load())
	}
	if pollCalls.Load() != 0 || applyCalls.Load() != 0 {
		t.Fatalf("revoked corrupt recovery must not poll or apply config: poll=%d apply=%d", pollCalls.Load(), applyCalls.Load())
	}
	persisted, err := loadState(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if !persisted.Revoked {
		t.Fatalf("expected Revoked=true persisted after center revocation, got %+v", persisted)
	}
}

func TestC14CorruptRecoveryReportAckPersistsEpochAndStopsRetrigger(t *testing.T) {
	_, hc := startMockHelper(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	var stateCalls atomic.Int32
	a := newLoopTestAgent(t, hc, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/agent/state":
			var st contracts.GateState
			if err := json.NewDecoder(r.Body).Decode(&st); err == nil && st.StateCorrupt {
				stateCalls.Add(1)
			}
			_ = json.NewEncoder(w).Encode(map[string]bool{"ok": true})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	statePath := a.statePath()
	if err := os.WriteFile(statePath, []byte(`{"bad":`), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := loadState(statePath)
	if err != nil || !st.corruptRecovery {
		t.Fatalf("expected corrupt recovery state, st=%+v err=%v", st, err)
	}
	a.st = st

	// 模拟首次上报前已落盘了一份没有 CorruptReportedEpoch 的 state.json：重启后仍必须进入恢复。
	if err := a.st.save(statePath); err != nil {
		t.Fatal(err)
	}
	reloadedBeforeAck, err := loadState(statePath)
	if err != nil || !reloadedBeforeAck.corruptRecovery {
		t.Fatalf("expected unreported quarantine to still trigger recovery after bare save, st=%+v err=%v", reloadedBeforeAck, err)
	}
	a.st = reloadedBeforeAck

	if !a.ensureCorruptReported(t.Context()) {
		t.Fatal("expected ensureCorruptReported to succeed")
	}
	if stateCalls.Load() != 1 {
		t.Fatalf("expected 1 StateCorrupt report, got %d", stateCalls.Load())
	}

	// 中心确认后，隔离文件保留留档，但重启加载新 state.json 不再触发恢复。
	matches, err := filepath.Glob(statePath + ".corrupt-*")
	if err != nil || len(matches) != 1 {
		t.Fatalf("expected quarantine file retained for archive, matches=%v err=%v", matches, err)
	}
	reloadedAfterAck, err := loadState(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if reloadedAfterAck.corruptRecovery {
		t.Fatalf("expected recovery cleared after ack persisted, got %+v", reloadedAfterAck)
	}
	if reloadedAfterAck.CorruptReportedEpoch != a.st.Epoch {
		t.Fatalf("expected CorruptReportedEpoch=%q, got %q", a.st.Epoch, reloadedAfterAck.CorruptReportedEpoch)
	}
}

func TestC14PairReplaceClearsQuarantinedStateFiles(t *testing.T) {
	root := t.TempDir()
	p := Paths{Config: filepath.Join(root, "agent.json"), Data: root}
	if err := saveConfig(p.Config, Config{Center: "https://old.example.test", GateID: 10, PrivateKey: "old"}, ""); err != nil {
		t.Fatal(err)
	}
	statePath := filepath.Join(root, "state.json")
	qFile := statePath + ".corrupt-1798525000-cafebabe"
	if err := os.WriteFile(qFile, []byte(`{"bad":`), 0o600); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(contracts.PairResult{GateID: 11})
	}))
	defer srv.Close()

	if err := Pair(t.Context(), p, srv.URL, "invite-token", "VPS", "", true); err != nil {
		t.Fatalf("Pair replace failed: %v", err)
	}
	matches, err := filepath.Glob(statePath + ".corrupt-*")
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 0 {
		t.Fatalf("expected quarantined files removed by Pair replace, got %v", matches)
	}
	st, err := loadState(statePath)
	if err != nil || st.corruptRecovery {
		t.Fatalf("expected clean state after Pair replace, st=%+v err=%v", st, err)
	}
}

func TestC14PriorQuarantineWithValidStateKeepsConfigAndReason(t *testing.T) {
	dir := t.TempDir()
	statePath := filepath.Join(dir, "state.json")
	valid := State{
		Epoch:   "keep-epoch",
		Applied: 5,
		Config:  &contracts.GateConfig{Revision: 5},
	}
	if err := valid.save(statePath); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statePath+".corrupt-1798525000-abcdef01", []byte(`{bad`), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := loadState(statePath)
	if err != nil {
		t.Fatalf("loadState failed: %v", err)
	}
	if !st.corruptRecovery {
		t.Fatal("expected corruptRecovery=true when prior quarantine is unreported")
	}
	if st.Config == nil || st.Config.Revision != 5 || st.Epoch != "keep-epoch" {
		t.Fatalf("expected existing valid config and epoch preserved, got epoch=%q config=%+v", st.Epoch, st.Config)
	}
	if !strings.Contains(st.corruptReason, "继续运行，待中心确认") || strings.Contains(st.corruptReason, "新计量纪元") {
		t.Fatalf("unexpected corrupt reason wording: %q", st.corruptReason)
	}
}
