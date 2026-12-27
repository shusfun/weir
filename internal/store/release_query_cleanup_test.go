package store

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/shusfun/weir/packages/contracts"
)

func seedWorkerTaskWithDeps(t *testing.T, s *Store, id, kind, status string, created int64) {
	t.Helper()
	ctx := context.Background()
	ph := func(start, n int) string { return sqlPlaceholders(s.Driver, start, n) }
	if _, err := s.DB.ExecContext(ctx,
		`INSERT INTO worker_tasks(id, kind, version, trace_id, idem, payload_hash, body, requirements, candidates, deadline, created_at, status, gate_id, attempt, lease_token, lease_until, result, error, legacy_id, candidate_at, progress, projection_after) VALUES(`+ph(1, 22)+`)`,
		id, kind, 1, "trace-"+id, "idem-"+id, "hash", "cipher-body", "{}", "[1]", created+60000, created, status, 1, 1, "", 0, "cipher-result", "", 0, 0, "", -1,
	); err != nil {
		t.Fatalf("insert task %s: %v", id, err)
	}
	if _, err := s.DB.ExecContext(ctx,
		`INSERT INTO worker_attempts(task_id, attempt, gate_id, started_at, finished_at, outcome, result_bytes) VALUES(`+ph(1, 7)+`)`,
		id, 1, 1, created, created+1000, status, int64(4096),
	); err != nil {
		t.Fatalf("insert attempt %s: %v", id, err)
	}
	if _, err := s.DB.ExecContext(ctx,
		`INSERT INTO worker_activity(id, task_id, gate_id, attempt, at, reason) VALUES(`+ph(1, 6)+`)`,
		"act-"+id, id, 1, 1, created, "finished",
	); err != nil {
		t.Fatalf("insert activity %s: %v", id, err)
	}
}

func countTableRows(t *testing.T, s *Store, table string) int {
	t.Helper()
	var n int
	if err := s.DB.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM `+table).Scan(&n); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

func TestReleaseQueryMigrationCleanup(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "cleanup.sqlite")
	cfg := Config{Driver: DriverSQLite, SQLitePath: dbPath}
	ctx := context.Background()

	s, err := Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now().UnixMilli()
	terminal := []string{"succeeded", "failed", "expired", "unknown", "cancelled"}
	for i := 0; i < 100; i++ {
		seedWorkerTaskWithDeps(t, s, fmt.Sprintf("rq-term-%03d", i), contracts.TaskReleaseQuery, terminal[i%len(terminal)], now-int64(i)*1000)
	}
	active := []string{"pending", "queued", "leased", "running", "cancelling"}
	for i, st := range active {
		seedWorkerTaskWithDeps(t, s, fmt.Sprintf("rq-active-%d", i), contracts.TaskReleaseQuery, st, now)
	}
	for i := 0; i < 5; i++ {
		st := terminal[i%len(terminal)]
		seedWorkerTaskWithDeps(t, s, fmt.Sprintf("ci-%d", i), contracts.TaskCoreInstall, st, now-int64(i)*1000)
	}

	// Simulate pre-2026122701 database state so reopening runs the upgrade migration.
	if _, err := s.DB.ExecContext(ctx, `DELETE FROM schema_migrations`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.ExecContext(ctx, `INSERT INTO schema_migrations(version, checksum, stage, status, updated_at) VALUES('2026122401', 'prev-checksum', 'complete', 'applied', 1)`); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	s2, err := Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()

	var ver, stage, status string
	if err := s2.DB.QueryRowContext(ctx, `SELECT version, stage, status FROM schema_migrations ORDER BY version DESC LIMIT 1`).Scan(&ver, &stage, &status); err != nil {
		t.Fatal(err)
	}
	if ver != schemaVersion || stage != "complete" || status != "applied" {
		t.Fatalf("schema_migrations=(%s,%s,%s), want (%s,complete,applied)", ver, stage, status, schemaVersion)
	}

	if got := countTableRows(t, s2, "worker_tasks"); got != 10 {
		t.Fatalf("worker_tasks=%d, want 10", got)
	}
	if got := countTableRows(t, s2, "worker_attempts"); got != 10 {
		t.Fatalf("worker_attempts=%d, want 10", got)
	}
	if got := countTableRows(t, s2, "worker_activity"); got != 10 {
		t.Fatalf("worker_activity=%d, want 10", got)
	}

	// Idempotency: re-running migration cleanup directly and reopening leaves state unchanged.
	var rqActive, coreInstall int
	if err := s2.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM worker_tasks WHERE kind = ? AND status IN ('pending','queued','leased','running','cancelling')`, contracts.TaskReleaseQuery).Scan(&rqActive); err != nil {
		t.Fatal(err)
	}
	if err := s2.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM worker_tasks WHERE kind = ?`, contracts.TaskCoreInstall).Scan(&coreInstall); err != nil {
		t.Fatal(err)
	}
	if rqActive != 5 || coreInstall != 5 {
		t.Fatalf("surviving rqActive=%d coreInstall=%d, want 5 and 5", rqActive, coreInstall)
	}
}

func TestReleaseQueryMigrationCleanupMultiBatch(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "cleanup-batch.sqlite")
	cfg := Config{Driver: DriverSQLite, SQLitePath: dbPath}
	ctx := context.Background()

	s, err := Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	now := time.Now().UnixMilli()
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	wtStmt, err := tx.PrepareContext(ctx, `INSERT INTO worker_tasks(id, kind, version, trace_id, idem, payload_hash, body, requirements, candidates, deadline, created_at, status, gate_id, attempt, lease_token, lease_until, result, error, legacy_id, candidate_at, progress, projection_after) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		_ = tx.Rollback()
		t.Fatal(err)
	}
	for i := 0; i < 1150; i++ {
		id := fmt.Sprintf("rq-b-%04d", i)
		if _, err := wtStmt.ExecContext(ctx, id, contracts.TaskReleaseQuery, 1, "tr", "idem-"+id, "h", "b", "{}", "[1]", now+60000, now, "succeeded", 1, 1, "", 0, "r", "", 0, 0, "", -1); err != nil {
			wtStmt.Close()
			_ = tx.Rollback()
			t.Fatal(err)
		}
	}
	for i := 0; i < 2; i++ {
		id := fmt.Sprintf("keep-%d", i)
		if _, err := wtStmt.ExecContext(ctx, id, contracts.TaskCoreInstall, 1, "tr", "idem-"+id, "h", "b", "{}", "[1]", now+60000, now, "succeeded", 1, 1, "", 0, "r", "", 0, 0, "", -1); err != nil {
			wtStmt.Close()
			_ = tx.Rollback()
			t.Fatal(err)
		}
	}
	wtStmt.Close()
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	if _, err := s.DB.ExecContext(ctx, `DELETE FROM schema_migrations`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.ExecContext(ctx, `INSERT INTO schema_migrations(version, checksum, stage, status, updated_at) VALUES('2026122401', 'prev', 'complete', 'applied', 1)`); err != nil {
		t.Fatal(err)
	}
	if err := s.migrate(ctx, dbPath); err != nil {
		t.Fatal(err)
	}
	if got := countTableRows(t, s, "worker_tasks"); got != 2 {
		t.Fatalf("after multi-batch migration worker_tasks=%d, want 2", got)
	}
	// Second migration call must be a no-op.
	if err := s.migrate(ctx, dbPath); err != nil {
		t.Fatal(err)
	}
	if got := countTableRows(t, s, "worker_tasks"); got != 2 {
		t.Fatalf("after second migration worker_tasks=%d, want 2", got)
	}
}
