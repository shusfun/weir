package taskqueue_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"

	"github.com/shusfun/weir/internal/store"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/workertask"
	"github.com/shusfun/weir/internal/taskqueue"
	"github.com/shusfun/weir/packages/contracts"
)

func TestReadOnlyRetentionPrunesShortLivedCompletedTasks(t *testing.T) {
	q := queue(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Millisecond)
	twoHoursAgo := now.Add(-2 * time.Hour)
	thirtyMinAgo := now.Add(-30 * time.Minute)

	enqueue := func(kind, key, status string, createdAt, deadline time.Time, legacyID int) string {
		t.Helper()
		rq := taskqueue.Request{
			Kind:       kind,
			Key:        key,
			TraceID:    "012345678901234567890123456789ab",
			Candidates: []int{1},
			Deadline:   deadline,
			LegacyID:   legacyID,
		}
		switch kind {
		case contracts.TaskReleaseQuery:
			rq.Payload = json.RawMessage(`{"repository":"owner/repo","per_page":10,"page":1,"max_bytes":1048576}`)
		case contracts.TaskSubscriptionFetch:
			rq.Payload = json.RawMessage(`{"credentials":{"url":"https://example.org/sub"},"max_bytes":1024}`)
		case contracts.ActionSourceProbe:
			rq.Payload = json.RawMessage(`{"url":"https://github.com/example/repo","bytes":1024}`)
		case contracts.ActionLiveStart:
			rq.Requirements.TargetGateID = 1
			rq.Payload = json.RawMessage(`{"seconds":60}`)
		case contracts.TaskCoreInstall:
			rq.Requirements.TargetGateID = 1
			rq.Payload = json.RawMessage(`{"kernel":"xray","version":"25.1.1","arch":"amd64","artifact":{"schema":1,"kernel":"xray","version":"25.1.1","arch":"amd64","urls":["https://github.com/XTLS/Xray-core/releases/download/v25.1.1/Xray-linux-64.zip"],"sha256":"` + strings.Repeat("a", 64) + `","size":1024}}`)
		case contracts.TaskTraceRead:
			rq.Requirements.TargetGateID = 1
			rq.Payload = json.RawMessage(`{"trace_id":"012345678901234567890123456789ab","limit":10}`)
		default:
			t.Fatalf("unsupported kind in fixture: %s", kind)
		}
		rec, err := q.Enqueue(ctx, rq, "sealed", createdAt)
		if err != nil {
			t.Fatalf("enqueue %s (%s): %v", kind, key, err)
		}
		if status != "pending" {
			if err := q.Ent.WorkerTask.UpdateOneID(rec.Task.ID).SetStatus(status).Exec(ctx); err != nil {
				t.Fatalf("update status %s (%s): %v", kind, key, err)
			}
		}
		return rec.Task.ID
	}

	// Read-only / ephemeral completed tasks older than 1h (but younger than 14d): MUST be pruned.
	oldRelease := enqueue(contracts.TaskReleaseQuery, "ro-release-old", "succeeded", twoHoursAgo, twoHoursAgo.Add(2*time.Minute), 0)
	oldSubFetch := enqueue(contracts.TaskSubscriptionFetch, "ro-sub-old", "failed", twoHoursAgo, twoHoursAgo.Add(2*time.Minute), 0)
	oldSourceProbe := enqueue(contracts.ActionSourceProbe, "ro-probe-old", "expired", twoHoursAgo, twoHoursAgo.Add(2*time.Minute), 0)
	oldLiveDone := enqueue(contracts.ActionLiveStart, "ro-live-old", "succeeded", twoHoursAgo, twoHoursAgo.Add(time.Minute), 0)

	// Negative 1: completed read-only task younger than 1h MUST be kept.
	freshRelease := enqueue(contracts.TaskReleaseQuery, "ro-release-fresh", "succeeded", thirtyMinAgo, thirtyMinAgo.Add(2*time.Minute), 0)

	// Negative 2: active (pending / leased / cancelling) read-only tasks older than 1h MUST be kept.
	pendingRelease := enqueue(contracts.TaskReleaseQuery, "ro-release-pending", "pending", twoHoursAgo, twoHoursAgo.Add(2*time.Minute), 0)
	leasedRelease := enqueue(contracts.TaskReleaseQuery, "ro-release-leased", "leased", twoHoursAgo, twoHoursAgo.Add(2*time.Minute), 0)
	cancellingLive := enqueue(contracts.ActionLiveStart, "ro-live-cancelling", "cancelling", twoHoursAgo, twoHoursAgo.Add(time.Minute), 0)

	// Negative 3: completed live.start still awaiting legacy projection MUST be kept.
	liveAction, err := q.Ent.GateAction.Create().SetGateID(1).SetKind(contracts.ActionLiveStart).SetExpiresAt(now.Add(time.Hour)).Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	pendingProjLive := enqueue(contracts.ActionLiveStart, "ro-live-proj-pending", "succeeded", twoHoursAgo, twoHoursAgo.Add(time.Minute), liveAction.ID)

	// Negative 4: non-read-only task (core.install) older than 1h (younger than 14d) MUST be kept.
	oldCoreInstall := enqueue(contracts.TaskCoreInstall, "non-ro-core-install", "succeeded", twoHoursAgo, twoHoursAgo.Add(2*time.Minute), 0)

	// Negative 5: trace.read older than 1h MUST be kept (diagnostics reads it back via LatestSucceeded).
	oldTraceRead := enqueue(contracts.TaskTraceRead, "non-ro-trace-read", "succeeded", twoHoursAgo, twoHoursAgo.Add(2*time.Minute), 0)

	if err := q.PruneObservations(ctx, now, 14*24*time.Hour, 100); err != nil {
		t.Fatalf("PruneObservations: %v", err)
	}

	mustBeGone := map[string]string{
		"old release.query":      oldRelease,
		"old subscription.fetch": oldSubFetch,
		"old source.probe":       oldSourceProbe,
		"old live.start":         oldLiveDone,
	}
	for label, id := range mustBeGone {
		if _, err := q.Get(ctx, id); err == nil {
			t.Errorf("expected %s (%s) to be pruned by short retention, but still exists", label, id)
		}
	}

	mustExist := map[string]string{
		"fresh release.query (30m)":       freshRelease,
		"pending release.query":           pendingRelease,
		"leased release.query":            leasedRelease,
		"cancelling live.start":           cancellingLive,
		"projection-pending live.start":   pendingProjLive,
		"completed core.install (2h old)": oldCoreInstall,
		"completed trace.read (2h old)":   oldTraceRead,
	}
	for label, id := range mustExist {
		if _, err := q.Get(ctx, id); err != nil {
			t.Errorf("expected %s (%s) to be retained, got err=%v", label, id, err)
		}
	}
}

func TestReadOnlyRetentionRespectsPruneBatch(t *testing.T) {
	q := queue(t)
	q.PruneBatch = 2
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Millisecond)
	old := now.Add(-2 * time.Hour)

	for i := 0; i < 5; i++ {
		rq := taskqueue.Request{
			Kind:       contracts.TaskReleaseQuery,
			Key:        "batch-ro-" + string(rune('a'+i)),
			TraceID:    "012345678901234567890123456789ab",
			Candidates: []int{1},
			Deadline:   old.Add(time.Minute),
			Payload:    json.RawMessage(`{"repository":"owner/repo","per_page":10,"page":1,"max_bytes":1048576}`),
		}
		rec, err := q.Enqueue(ctx, rq, "sealed", old)
		if err != nil {
			t.Fatal(err)
		}
		if err := q.Ent.WorkerTask.UpdateOneID(rec.Task.ID).SetStatus("succeeded").Exec(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if err := q.PruneObservations(ctx, now, 14*24*time.Hour, 100); err != nil {
		t.Fatal(err)
	}
	count, err := q.Ent.WorkerTask.Query().Where(workertask.Kind(contracts.TaskReleaseQuery)).Count(ctx)
	if err != nil || count != 3 {
		t.Fatalf("PruneBatch not respected for read-only cleanup: count=%d err=%v, want 3", count, err)
	}
}

// measuringDriver wraps an Ent dialect.Driver to count exact rows/bytes scanned
// and capture executed SELECT statements on worker_tasks.
type measuringDriver struct {
	dialect.Driver
	mu      sync.Mutex
	queries []string
	bytes   int64
}

func (d *measuringDriver) reset() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.queries = nil
	d.bytes = 0
}

func (d *measuringDriver) stats() (int64, []string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]string, len(d.queries))
	copy(out, d.queries)
	return d.bytes, out
}

func (d *measuringDriver) Query(ctx context.Context, query string, args, v any) error {
	if rows, ok := v.(*entsql.Rows); ok {
		err := d.Driver.Query(ctx, query, args, rows)
		if err == nil && strings.Contains(query, "worker_tasks") {
			d.mu.Lock()
			d.queries = append(d.queries, query)
			d.mu.Unlock()
			rows.ColumnScanner = &countingRows{ColumnScanner: rows.ColumnScanner, drv: d}
		}
		return err
	}
	return d.Driver.Query(ctx, query, args, v)
}

func (d *measuringDriver) Tx(ctx context.Context) (dialect.Tx, error) {
	tx, err := d.Driver.Tx(ctx)
	if err != nil {
		return nil, err
	}
	return &measuringTx{Tx: tx, drv: d}, nil
}

type measuringTx struct {
	dialect.Tx
	drv *measuringDriver
}

func (t *measuringTx) Query(ctx context.Context, query string, args, v any) error {
	if rows, ok := v.(*entsql.Rows); ok {
		err := t.Tx.Query(ctx, query, args, rows)
		if err == nil && strings.Contains(query, "worker_tasks") {
			t.drv.mu.Lock()
			t.drv.queries = append(t.drv.queries, query)
			t.drv.mu.Unlock()
			rows.ColumnScanner = &countingRows{ColumnScanner: rows.ColumnScanner, drv: t.drv}
		}
		return err
	}
	return t.Tx.Query(ctx, query, args, v)
}

type countingRows struct {
	entsql.ColumnScanner
	drv *measuringDriver
}

func (r *countingRows) Scan(dest ...any) error {
	err := r.ColumnScanner.Scan(dest...)
	if err != nil {
		return err
	}
	var n int64
	for _, v := range dest {
		switch x := v.(type) {
		case *sql.NullString:
			if x.Valid {
				n += int64(len(x.String))
			}
		case *string:
			n += int64(len(*x))
		case *[]byte:
			n += int64(len(*x))
		case *sql.NullInt64:
			n += 8
		case *int64, *int32, *int, *bool:
			n += 8
		}
	}
	r.drv.mu.Lock()
	r.drv.bytes += n
	r.drv.mu.Unlock()
	return nil
}

func TestWorkerTaskQueriesAvoidLargeColumns(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "measure.db")
	st, err := store.Open(t.Context(), store.Config{Driver: store.DriverSQLite, SQLitePath: dbPath})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })

	drv := &measuringDriver{Driver: entsql.OpenDB(dialect.SQLite, st.DB)}
	client := ent.NewClient(ent.Driver(drv))
	q := &taskqueue.Queue{Ent: client, Dialect: dialect.SQLite, Lock: st.Lock}

	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Millisecond)
	bigBody := strings.Repeat("B", 64<<10)    // 64 KiB ciphertext body
	bigResult := strings.Repeat("R", 128<<10) // 128 KiB result
	bigProg := `{"stage":"downloading","done":1,"total":10}`

	var pendingIDs []string
	for i := 0; i < 10; i++ {
		rq := request(contracts.ActionCoreRestart, "pending-other-"+string(rune('a'+i)), now)
		rq.Candidates = []int{99}
		rq.Requirements.TargetGateID = 99
		rec, err := q.Enqueue(ctx, rq, bigBody, now.Add(time.Duration(i)*time.Millisecond))
		if err != nil {
			t.Fatal(err)
		}
		if err := q.Ent.WorkerTask.UpdateOneID(rec.Task.ID).
			SetResult(bigResult).SetProgress(bigProg).Exec(ctx); err != nil {
			t.Fatal(err)
		}
		pendingIDs = append(pendingIDs, rec.Task.ID)
	}

	// Also seed one legacy task for Legacy/Renew/Finish/Cancel checks.
	legacyReq := request(contracts.ActionCoreRestart, "legacy-task", now)
	legacyReq.Candidates = []int{1}
	legacyReq.Requirements.TargetGateID = 1
	legacyReq.LegacyID = 42
	legacyRec, err := q.Enqueue(ctx, legacyReq, bigBody, now.Add(20*time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	if err := q.Ent.WorkerTask.UpdateOneID(legacyRec.Task.ID).
		SetStatus("leased").SetGateID(1).SetAttempt(1).SetLeaseToken(strings.Repeat("t", 48)).
		SetLeaseUntil(now.Add(time.Minute).UnixMilli()).SetResult(bigResult).SetProgress(bigProg).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if err := q.Ent.WorkerAttempt.Create().SetID(legacyRec.Task.ID).SetAttempt(1).SetGateID(1).
		SetStartedAt(now.UnixMilli()).SetOutcome("leased").Exec(ctx); err != nil {
		t.Fatal(err)
	}

	// Also seed one expired pending task for SweepTransitions.
	expiredReq := request(contracts.ActionCoreRestart, "expired-sweep", now.Add(-10*time.Minute))
	expiredReq.Candidates = []int{1}
	expiredReq.Requirements.TargetGateID = 1
	expiredReq.Deadline = now.Add(-time.Minute)
	expiredRec, err := q.Enqueue(ctx, expiredReq, bigBody, now.Add(-10*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if err := q.Ent.WorkerTask.UpdateOneID(expiredRec.Task.ID).
		SetResult(bigResult).SetProgress(bigProg).Exec(ctx); err != nil {
		t.Fatal(err)
	}

	measure := func(name string, fn func() error, forbid []string) {
		t.Helper()
		drv.reset()
		if err := fn(); err != nil {
			t.Fatalf("%s failed: %v", name, err)
		}
		gotBytes, qs := drv.stats()
		t.Logf("[MEASURE] %-20s bytes=%d queries=%d", name, gotBytes, len(qs))
		for _, sqlText := range qs {
			selectPart := sqlText
			if idx := strings.Index(strings.ToUpper(sqlText), "FROM "); idx >= 0 {
				selectPart = sqlText[:idx]
			}
			for _, col := range forbid {
				if strings.Contains(selectPart, "`"+col+"`") || strings.Contains(selectPart, `"`+col+`"`) {
					t.Errorf("%s selected forbidden large column %q: %s", name, col, selectPart)
				}
			}
		}
	}

	measure("Claim(no-match)", func() error {
		_, err := q.Claim(ctx, 2, capabilities(contracts.ActionCoreRestart), contracts.WorkerResources{Concurrency: 1}, now.Add(time.Second))
		return err
	}, []string{"body", "result", "error", "progress", "lease_token"})

	// Baseline comparison using full-row query (pre-fix Claim / Legacy / Renew / Cancel / Finish / AcknowledgeCancel)
	// and 17-column summary query (pre-fix SweepTransitions) against the exact same rows.
	measureBaseline := func(name string, fn func() error) {
		t.Helper()
		drv.reset()
		if err := fn(); err != nil {
			t.Fatalf("baseline %s failed: %v", name, err)
		}
		gotBytes, qs := drv.stats()
		t.Logf("[BASELINE] %-20s bytes=%d queries=%d", name, gotBytes, len(qs))
	}
	measureBaseline("Claim-10-pending", func() error {
		_, err := q.Ent.WorkerTask.Query().Where(workertask.Status("pending"), workertask.DeadlineGT(now.UnixMilli())).All(ctx)
		return err
	})
	measureBaseline("FullRow-1-row", func() error {
		_, err := q.Ent.WorkerTask.Get(ctx, legacyRec.Task.ID)
		return err
	})
	measureBaseline("Sweep-summary-1-row", func() error {
		_, err := q.Ent.WorkerTask.Query().Select(
			workertask.FieldID, workertask.FieldKind, workertask.FieldVersion, workertask.FieldTraceID, workertask.FieldIdem,
			workertask.FieldRequirements, workertask.FieldCandidates, workertask.FieldDeadline, workertask.FieldCreatedAt,
			workertask.FieldStatus, workertask.FieldGateID, workertask.FieldAttempt, workertask.FieldLeaseUntil,
			workertask.FieldError, workertask.FieldLegacyID, workertask.FieldCandidateAt, workertask.FieldProgress,
		).Where(workertask.ID(expiredRec.Task.ID)).All(ctx)
		return err
	})

	measure("List(20)", func() error {
		_, err := q.List(ctx, 20)
		return err
	}, []string{"body", "result", "lease_token"})

	measure("SweepTransitions", func() error {
		_, err := q.SweepTransitions(ctx, now)
		return err
	}, []string{"body", "result", "error", "progress", "lease_token"})

	measure("Legacy(42)", func() error {
		_, err := q.Legacy(ctx, 42)
		return err
	}, []string{"body", "result", "error", "progress"})

	measure("Renew", func() error {
		_, err := q.Renew(ctx, legacyRec.Task.ID, 1, contracts.TaskUpdate{Attempt: 1, LeaseToken: strings.Repeat("t", 48)}, now)
		return err
	}, []string{"body", "result", "error", "progress", "lease_token"})

	measure("Cancel(already-done)", func() error {
		_ = q.Cancel(ctx, expiredRec.Task.ID)
		return nil
	}, []string{"body", "result", "error", "progress", "lease_token"})

	measure("Finish", func() error {
		return q.Finish(ctx, legacyRec.Task.ID, 1, contracts.TaskUpdate{
			Attempt:    1,
			LeaseToken: strings.Repeat("t", 48),
			Result:     json.RawMessage(`{"ok":true}`),
		}, now)
	}, []string{"body", "result", "progress"})

	// Re-arm a cancelling task for AcknowledgeCancel.
	cancelReq := request(contracts.ActionCoreRestart, "cancel-ack", now)
	cancelReq.Candidates = []int{1}
	cancelReq.Requirements.TargetGateID = 1
	cancelRec, err := q.Enqueue(ctx, cancelReq, bigBody, now.Add(30*time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	if err := q.Ent.WorkerTask.UpdateOneID(cancelRec.Task.ID).
		SetStatus("cancelling").SetGateID(1).SetAttempt(1).SetLeaseToken(strings.Repeat("c", 48)).
		SetLeaseUntil(now.Add(time.Minute).UnixMilli()).SetResult(bigResult).SetProgress(bigProg).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	if err := q.Ent.WorkerAttempt.Create().SetID(cancelRec.Task.ID).SetAttempt(1).SetGateID(1).
		SetStartedAt(now.UnixMilli()).SetOutcome("leased").Exec(ctx); err != nil {
		t.Fatal(err)
	}
	measure("AcknowledgeCancel", func() error {
		return q.AcknowledgeCancel(ctx, cancelRec.Task.ID, 1, contracts.TaskUpdate{Attempt: 1, LeaseToken: strings.Repeat("c", 48)}, now)
	}, []string{"body", "result", "error", "progress"})

	measure("PruneObservations", func() error {
		return q.PruneObservations(ctx, now.Add(20*24*time.Hour), 14*24*time.Hour, 100)
	}, []string{"body", "result", "error", "progress"})

	// Also verify PruneObservations executes no SELECT on worker_tasks (deletes go via IN subquery).
	drv.reset()
	if err := q.PruneObservations(ctx, now.Add(20*24*time.Hour), 14*24*time.Hour, 100); err != nil {
		t.Fatal(err)
	}
	pruneBytes, pruneQs := drv.stats()
	t.Logf("[MEASURE] PruneObservations(2nd) bytes=%d queries=%d", pruneBytes, len(pruneQs))
	if pruneBytes != 0 || len(pruneQs) != 0 {
		t.Errorf("PruneObservations should not stream worker_tasks rows, got bytes=%d queries=%v", pruneBytes, pruneQs)
	}

	_ = pendingIDs
}
