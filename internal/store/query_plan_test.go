package store

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

type planCase struct {
	name          string
	table         string
	sqliteQuery   string
	postgresQuery string
	sqliteArgs    []any
	postgresArgs  []any
	// allowIndexScan permits "SCAN <table> USING (COVERING )?INDEX ..." for unfiltered ORDER BY ... LIMIT queries.
	allowIndexScan bool
}

func representativePlanCases(now time.Time) []planCase {
	tStart := now.Add(-1 * time.Hour).UTC()
	tEnd := now.UTC()
	tStartMS := tStart.UnixMilli()
	tEndMS := tEnd.UnixMilli()
	tCutoff := now.Add(-155 * time.Hour).UTC()
	tCutoffMS := tCutoff.UnixMilli()

	return []planCase{
		// rate_samples
		{
			name:          "rate_samples_user_window",
			table:         "rate_samples",
			sqliteQuery:   `SELECT id, user_id, node_id, chain_id, at, bytes, seconds FROM rate_samples WHERE user_id = ? AND at >= ? AND at < ?`,
			postgresQuery: `SELECT id, user_id, node_id, chain_id, at, bytes, seconds FROM rate_samples WHERE user_id = $1 AND at >= $2 AND at < $3`,
			sqliteArgs:    []any{1, tStart, tEnd},
			postgresArgs:  []any{1, tStart, tEnd},
		},
		{
			name:          "rate_samples_chain_window",
			table:         "rate_samples",
			sqliteQuery:   `SELECT node_id, at, bytes, seconds FROM rate_samples WHERE chain_id = ? AND at >= ? AND at < ? AND bytes >= ? AND seconds > 0`,
			postgresQuery: `SELECT node_id, at, bytes, seconds FROM rate_samples WHERE chain_id = $1 AND at >= $2 AND at < $3 AND bytes >= $4 AND seconds > 0`,
			sqliteArgs:    []any{0, tStart, tEnd, 1024},
			postgresArgs:  []any{0, tStart, tEnd, 1024},
		},
		{
			name:          "rate_samples_node_chain_or_window",
			table:         "rate_samples",
			sqliteQuery:   `SELECT id, node_id, chain_id, at, bytes, seconds FROM rate_samples WHERE (node_id IN (?, ?) OR chain_id IN (?, ?)) AND at >= ? AND at < ?`,
			postgresQuery: `SELECT id, node_id, chain_id, at, bytes, seconds FROM rate_samples WHERE (node_id IN ($1, $2) OR chain_id IN ($3, $4)) AND at >= $5 AND at < $6`,
			sqliteArgs:    []any{1, 2, 10, 11, tStart, tEnd},
			postgresArgs:  []any{1, 2, 10, 11, tStart, tEnd},
		},
		{
			name:          "rate_samples_node_direct_window",
			table:         "rate_samples",
			sqliteQuery:   `SELECT id, node_id, bytes, seconds FROM rate_samples WHERE node_id IN (?, ?) AND chain_id = 0 AND at >= ? AND at < ?`,
			postgresQuery: `SELECT id, node_id, bytes, seconds FROM rate_samples WHERE node_id IN ($1, $2) AND chain_id = 0 AND at >= $3 AND at < $4`,
			sqliteArgs:    []any{1, 2, tStart, tEnd},
			postgresArgs:  []any{1, 2, tStart, tEnd},
		},
		{
			name:          "rate_samples_prune_by_at",
			table:         "rate_samples",
			sqliteQuery:   `SELECT id FROM rate_samples WHERE at < ? ORDER BY at LIMIT 500`,
			postgresQuery: `SELECT id FROM rate_samples WHERE at < $1 ORDER BY at LIMIT 500`,
			sqliteArgs:    []any{tCutoff},
			postgresArgs:  []any{tCutoff},
		},
		// samples
		{
			name:          "samples_scope_window",
			table:         "samples",
			sqliteQuery:   `SELECT id, subject_id, at, traffic FROM samples WHERE scope = ? AND at >= ? AND at < ? AND id > ? ORDER BY id ASC LIMIT 500`,
			postgresQuery: `SELECT id, subject_id, at, traffic FROM samples WHERE scope = $1 AND at >= $2 AND at < $3 AND id > $4 ORDER BY id ASC LIMIT 500`,
			sqliteArgs:    []any{"gate", tStart, tEnd, 0},
			postgresArgs:  []any{"gate", tStart, tEnd, 0},
		},
		{
			name:          "samples_scope_subject_window",
			table:         "samples",
			sqliteQuery:   `SELECT id, at, traffic FROM samples WHERE scope = ? AND subject_id = ? AND at >= ? AND at < ? ORDER BY at ASC`,
			postgresQuery: `SELECT id, at, traffic FROM samples WHERE scope = $1 AND subject_id = $2 AND at >= $3 AND at < $4 ORDER BY at ASC`,
			sqliteArgs:    []any{"gate", 1, tStart, tEnd},
			postgresArgs:  []any{"gate", 1, tStart, tEnd},
		},
		{
			name:          "samples_prune_by_at",
			table:         "samples",
			sqliteQuery:   `SELECT id FROM samples WHERE at < ? ORDER BY at LIMIT 500`,
			postgresQuery: `SELECT id FROM samples WHERE at < $1 ORDER BY at LIMIT 500`,
			sqliteArgs:    []any{tCutoff},
			postgresArgs:  []any{tCutoff},
		},
		// audits
		{
			name:          "audits_target_created_at_desc",
			table:         "audits",
			sqliteQuery:   `SELECT id, action, target, result, detail, created_at FROM audits WHERE target = ? AND created_at >= ? ORDER BY created_at DESC LIMIT 20`,
			postgresQuery: `SELECT id, action, target, result, detail, created_at FROM audits WHERE target = $1 AND created_at >= $2 ORDER BY created_at DESC LIMIT 20`,
			sqliteArgs:    []any{"gate:1", tStart},
			postgresArgs:  []any{"gate:1", tStart},
		},
		{
			name:          "audits_target_action_in",
			table:         "audits",
			sqliteQuery:   `SELECT id, action, target, result, created_at FROM audits WHERE target = ? AND action IN (?, ?) ORDER BY id ASC LIMIT 100`,
			postgresQuery: `SELECT id, action, target, result, created_at FROM audits WHERE target = $1 AND action IN ($2, $3) ORDER BY id ASC LIMIT 100`,
			sqliteArgs:    []any{"ev:1", "defense.auto.apply", "defense.auto.revoke"},
			postgresArgs:  []any{"ev:1", "defense.auto.apply", "defense.auto.revoke"},
		},
		{
			name:          "audits_action_result_recent",
			table:         "audits",
			sqliteQuery:   `SELECT COUNT(*) FROM audits WHERE action = ? AND result = ? AND ip = ? AND created_at >= ?`,
			postgresQuery: `SELECT COUNT(*) FROM audits WHERE action = $1 AND result = $2 AND ip = $3 AND created_at >= $4`,
			sqliteArgs:    []any{"auth.login", "denied", "203.0.113.10", tStart},
			postgresArgs:  []any{"auth.login", "denied", "203.0.113.10", tStart},
		},
		{
			name:          "audits_action_result_exact",
			table:         "audits",
			sqliteQuery:   `SELECT id, detail FROM audits WHERE action = ? AND result = ?`,
			postgresQuery: `SELECT id, detail FROM audits WHERE action = $1 AND result = $2`,
			sqliteArgs:    []any{"account.grant.sync", "ok"},
			postgresArgs:  []any{"account.grant.sync", "ok"},
		},
		{
			name:          "audits_prune_by_created_at",
			table:         "audits",
			sqliteQuery:   `SELECT id FROM audits WHERE created_at < ? ORDER BY id ASC LIMIT 500`,
			postgresQuery: `SELECT id FROM audits WHERE created_at < $1 ORDER BY id ASC LIMIT 500`,
			sqliteArgs:    []any{tCutoff},
			postgresArgs:  []any{tCutoff},
		},
		// worker_activity
		{
			name:          "worker_activity_prune_cutoff",
			table:         "worker_activity",
			sqliteQuery:   `SELECT id FROM worker_activity WHERE at < ? ORDER BY at ASC, id ASC LIMIT 500`,
			postgresQuery: `SELECT id FROM worker_activity WHERE at < $1 ORDER BY at ASC, id ASC LIMIT 500`,
			sqliteArgs:    []any{tCutoffMS},
			postgresArgs:  []any{tCutoffMS},
		},
		{
			name:           "worker_activity_prune_offset",
			table:          "worker_activity",
			sqliteQuery:    `SELECT id FROM worker_activity ORDER BY at DESC, id DESC LIMIT 500 OFFSET 1000`,
			postgresQuery:  `SELECT id FROM worker_activity ORDER BY at DESC, id DESC LIMIT 500 OFFSET 1000`,
			allowIndexScan: true,
		},
		{
			name:          "worker_activity_by_task",
			table:         "worker_activity",
			sqliteQuery:   `SELECT id, task_id, at, reason FROM worker_activity WHERE task_id = ? ORDER BY at ASC, id ASC LIMIT 200`,
			postgresQuery: `SELECT id, task_id, at, reason FROM worker_activity WHERE task_id = $1 ORDER BY at ASC, id ASC LIMIT 200`,
			sqliteArgs:    []any{"task-1"},
			postgresArgs:  []any{"task-1"},
		},
		// worker_tasks
		{
			name:           "worker_tasks_list_recent",
			table:          "worker_tasks",
			sqliteQuery:    `SELECT id, kind, status, created_at FROM worker_tasks ORDER BY created_at DESC, id ASC LIMIT 50`,
			postgresQuery:  `SELECT id, kind, status, created_at FROM worker_tasks ORDER BY created_at DESC, id ASC LIMIT 50`,
			allowIndexScan: true,
		},
		{
			name:          "worker_tasks_prune_deadline",
			table:         "worker_tasks",
			sqliteQuery:   `SELECT id FROM worker_tasks WHERE status IN ('succeeded','failed','expired','unknown','cancelled') AND deadline < ? ORDER BY deadline ASC, id ASC LIMIT 500`,
			postgresQuery: `SELECT id FROM worker_tasks WHERE status IN ('succeeded','failed','expired','unknown','cancelled') AND deadline < $1 ORDER BY deadline ASC, id ASC LIMIT 500`,
			sqliteArgs:    []any{tCutoffMS},
			postgresArgs:  []any{tCutoffMS},
		},
		// resources
		{
			name:          "resources_kind_order_id_desc",
			table:         "resources",
			sqliteQuery:   `SELECT id, kind, key, owner_id, data, created_at FROM resources WHERE kind = ? ORDER BY id DESC LIMIT 100`,
			postgresQuery: `SELECT id, kind, key, owner_id, data, created_at FROM resources WHERE kind = $1 ORDER BY id DESC LIMIT 100`,
			sqliteArgs:    []any{"observation"},
			postgresArgs:  []any{"observation"},
		},
		{
			name:          "resources_kind_id_cursor",
			table:         "resources",
			sqliteQuery:   `SELECT id, kind, key, owner_id, data, created_at FROM resources WHERE kind = ? AND id > ? ORDER BY id ASC LIMIT 500`,
			postgresQuery: `SELECT id, kind, key, owner_id, data, created_at FROM resources WHERE kind = $1 AND id > $2 ORDER BY id ASC LIMIT 500`,
			sqliteArgs:    []any{"traffic-leak", 0},
			postgresArgs:  []any{"traffic-leak", 0},
		},
		{
			name:          "resources_kind_created_at_range",
			table:         "resources",
			sqliteQuery:   `SELECT id FROM resources WHERE kind = ? AND created_at < ? ORDER BY id ASC LIMIT 500`,
			postgresQuery: `SELECT id FROM resources WHERE kind = $1 AND created_at < $2 ORDER BY id ASC LIMIT 500`,
			sqliteArgs:    []any{"observation", tStart},
			postgresArgs:  []any{"observation", tStart},
		},
		{
			name:          "resources_kind_created_at_gte",
			table:         "resources",
			sqliteQuery:   `SELECT id, kind, key, created_at FROM resources WHERE kind = ? AND created_at >= ? ORDER BY id DESC LIMIT 500`,
			postgresQuery: `SELECT id, kind, key, created_at FROM resources WHERE kind = $1 AND created_at >= $2 ORDER BY id DESC LIMIT 500`,
			sqliteArgs:    []any{"observation-daily", tStart},
			postgresArgs:  []any{"observation-daily", tStart},
		},
		{
			name:          "resources_kind_owner_id",
			table:         "resources",
			sqliteQuery:   `SELECT id, key, data FROM resources WHERE kind = ? AND owner_id = ? ORDER BY id ASC`,
			postgresQuery: `SELECT id, key, data FROM resources WHERE kind = $1 AND owner_id = $2 ORDER BY id ASC`,
			sqliteArgs:    []any{"gate-uot", 1},
			postgresArgs:  []any{"gate-uot", 1},
		},
		// ensure unused vars are referenced cleanly
		{
			name:          "worker_tasks_pending_dispatch",
			table:         "worker_tasks",
			sqliteQuery:   `SELECT id FROM worker_tasks WHERE status = 'pending' AND deadline > ? ORDER BY created_at ASC, id ASC LIMIT 50`,
			postgresQuery: `SELECT id FROM worker_tasks WHERE status = 'pending' AND deadline > $1 ORDER BY created_at ASC, id ASC LIMIT 50`,
			sqliteArgs:    []any{tStartMS},
			postgresArgs:  []any{tEndMS},
		},
	}
}

func seedQueryPlanData(t testing.TB, s *Store, rowsPerTable int) time.Time {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Minute)

	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()

	ph := func(start, n int) string { return sqlPlaceholders(s.Driver, start, n) }

	// rate_samples: 20 distinct rows per minute => 50k rows span ~41.7 hours (1h window ~2.4% selectivity).
	rsStmt, err := tx.PrepareContext(ctx, `INSERT INTO rate_samples(user_id, node_id, chain_id, at, bytes, seconds, created_at) VALUES(`+ph(1, 7)+`)`)
	if err != nil {
		t.Fatal(err)
	}
	defer rsStmt.Close()
	for i := 0; i < rowsPerTable; i++ {
		bucket := i / 20
		slot := i % 20
		uid := (slot % 10) + 1
		cid := (bucket + slot/10) % 15
		nid := (bucket % 40) + 1
		at := now.Add(-time.Duration(bucket) * time.Minute)
		if _, err := rsStmt.ExecContext(ctx, uid, nid, cid, at, int64(1024+i), 10.0, at); err != nil {
			t.Fatal(err)
		}
	}

	// samples: 3 scopes x 10 subjects = 30 rows per minute => 50k rows span ~27.8 hours.
	spStmt, err := tx.PrepareContext(ctx, `INSERT INTO samples(scope, subject_id, at, traffic, observation_id, trace_id, created_at) VALUES(`+ph(1, 7)+`)`)
	if err != nil {
		t.Fatal(err)
	}
	defer spStmt.Close()
	scopes := []string{"gate", "user", "center"}
	for i := 0; i < rowsPerTable; i++ {
		scope := scopes[i%3]
		subID := (i / 3) % 10
		at := now.Add(-time.Duration(i/30) * time.Minute)
		if _, err := spStmt.ExecContext(ctx, scope, subID, at, int64(i), "", "", at); err != nil {
			t.Fatal(err)
		}
	}

	// audits
	auStmt, err := tx.PrepareContext(ctx, `INSERT INTO audits(actor, action, target, result, ip, detail, created_at) VALUES(`+ph(1, 7)+`)`)
	if err != nil {
		t.Fatal(err)
	}
	defer auStmt.Close()
	actions := []string{"auth.login", "config.revision", "account.grant.sync", "defense.auto.apply", "gate.update", "node.update"}
	results := []string{"ok", "denied", "failed"}
	for i := 0; i < rowsPerTable; i++ {
		act := actions[i%len(actions)]
		res := results[i%len(results)]
		tgt := fmt.Sprintf("gate:%d", (i%100)+1)
		if act == "defense.auto.apply" {
			tgt = fmt.Sprintf("ev:%d", (i%100)+1)
		}
		at := now.Add(-time.Duration(i%10000) * time.Minute)
		if _, err := auStmt.ExecContext(ctx, i%10, act, tgt, res, fmt.Sprintf("203.0.113.%d", i%50), "{}", at); err != nil {
			t.Fatal(err)
		}
	}

	// worker_tasks & worker_activity
	wtStmt, err := tx.PrepareContext(ctx, `INSERT INTO worker_tasks(id, kind, version, trace_id, idem, payload_hash, body, requirements, candidates, deadline, created_at, status, gate_id, attempt, lease_token, lease_until, result, error, legacy_id, candidate_at, progress, projection_after) VALUES(`+ph(1, 22)+`)`)
	if err != nil {
		t.Fatal(err)
	}
	defer wtStmt.Close()
	waStmt, err := tx.PrepareContext(ctx, `INSERT INTO worker_activity(id, task_id, gate_id, attempt, at, reason) VALUES(`+ph(1, 6)+`)`)
	if err != nil {
		t.Fatal(err)
	}
	defer waStmt.Close()
	statuses := []string{"succeeded", "failed", "expired", "unknown", "cancelled", "pending"}
	taskCount := rowsPerTable / 5
	if taskCount < 1000 {
		taskCount = rowsPerTable
	}
	for i := 0; i < taskCount; i++ {
		id := fmt.Sprintf("t-%06d", i)
		created := now.Add(-time.Duration(i%10000) * time.Minute).UnixMilli()
		deadline := created + 60000
		st := statuses[i%len(statuses)]
		if _, err := wtStmt.ExecContext(ctx, id, "source.probe", 1, "tr", "idem-"+id, "h", "b", "{}", "[1]", deadline, created, st, (i%10)+1, 1, "", 0, "", "", 0, 0, "", -1); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < rowsPerTable; i++ {
		tid := fmt.Sprintf("t-%06d", i%taskCount)
		at := now.Add(-time.Duration(i%10000) * time.Minute).UnixMilli()
		if _, err := waStmt.ExecContext(ctx, fmt.Sprintf("wa-%06d", i), tid, (i%10)+1, 1, at, "claimed"); err != nil {
			t.Fatal(err)
		}
	}

	// resources
	resStmt, err := tx.PrepareContext(ctx, `INSERT INTO resources(kind, key, owner_id, data, created_at) VALUES(`+ph(1, 5)+`)`)
	if err != nil {
		t.Fatal(err)
	}
	defer resStmt.Close()
	kinds := []string{"observation", "observation-daily", "traffic-leak", "gate-uot", "settings", "daily-usage", "domain-daily", "audit-note"}
	for i := 0; i < rowsPerTable; i++ {
		k := kinds[i%len(kinds)]
		at := now.Add(-time.Duration(i%10000) * time.Minute)
		if _, err := resStmt.ExecContext(ctx, k, fmt.Sprintf("k-%06d", i), (i%20)+1, "{}", at); err != nil {
			t.Fatal(err)
		}
	}

	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.ExecContext(ctx, `ANALYZE`); err != nil {
		t.Fatal(err)
	}
	return now
}

func explainSQLite(t *testing.T, s *Store, query string, args []any) []string {
	t.Helper()
	rows, err := s.DB.QueryContext(context.Background(), "EXPLAIN QUERY PLAN "+query, args...)
	if err != nil {
		t.Fatalf("explain failed for %q: %v", query, err)
	}
	defer rows.Close()
	var lines []string
	for rows.Next() {
		var id, parent, notused int
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			t.Fatal(err)
		}
		lines = append(lines, detail)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return lines
}

func assertSQLiteUsesIndex(t *testing.T, tc planCase, plan []string) {
	t.Helper()
	fullScan := regexp.MustCompile(`\bSCAN ` + regexp.QuoteMeta(tc.table) + `\b`)
	usingIndex := regexp.MustCompile(`USING (COVERING )?INDEX`)
	usingPK := regexp.MustCompile(`USING INTEGER PRIMARY KEY`)
	sawAccess := false
	for _, line := range plan {
		if fullScan.MatchString(line) {
			if tc.allowIndexScan && usingIndex.MatchString(line) {
				sawAccess = true
				continue
			}
			t.Errorf("[%s] full table scan detected on %s: %s\nfull plan:\n  %s",
				tc.name, tc.table, line, strings.Join(plan, "\n  "))
			return
		}
		if strings.Contains(line, "SEARCH "+tc.table) && (usingIndex.MatchString(line) || usingPK.MatchString(line)) {
			sawAccess = true
		}
	}
	if !sawAccess {
		t.Errorf("[%s] expected index access on %s, got plan:\n  %s",
			tc.name, tc.table, strings.Join(plan, "\n  "))
	}
}

func TestQueryPlansSQLite(t *testing.T) {
	s := openSQLiteForTest(t)
	now := seedQueryPlanData(t, s, 6000)

	for _, tc := range representativePlanCases(now) {
		t.Run(tc.name, func(t *testing.T) {
			plan := explainSQLite(t, s, tc.sqliteQuery, tc.sqliteArgs)
			t.Logf("[%s] plan:\n  %s", tc.name, strings.Join(plan, "\n  "))
			assertSQLiteUsesIndex(t, tc, plan)
		})
	}
}

func TestQueryPlansPostgres(t *testing.T) {
	if os.Getenv("WEIR_CENTER_STORE") != "postgres" {
		t.Skip("set WEIR_CENTER_STORE=postgres to verify PostgreSQL query plans")
	}
	// openPostgresForTest checks WEIR_INTEGRATION=1; when WEIR_CENTER_STORE=postgres is set explicitly,
	// ensure we reuse the project compose database directly.
	if os.Getenv("WEIR_INTEGRATION") != "1" {
		t.Setenv("WEIR_INTEGRATION", "1")
	}
	s := openPostgresForTest(t)
	now := seedQueryPlanData(t, s, 6000)

	for _, tc := range representativePlanCases(now) {
		t.Run(tc.name, func(t *testing.T) {
			var raw string
			err := s.DB.QueryRowContext(context.Background(), "EXPLAIN (FORMAT JSON) "+tc.postgresQuery, tc.postgresArgs...).Scan(&raw)
			if err != nil {
				t.Fatalf("explain failed: %v", err)
			}
			var doc []struct {
				Plan map[string]any `json:"Plan"`
			}
			if err := json.Unmarshal([]byte(raw), &doc); err != nil {
				t.Fatal(err)
			}
			if len(doc) == 0 {
				t.Fatalf("empty explain plan for %s", tc.name)
			}
			if node, rel := findPGSeqScan(doc[0].Plan, tc.table); node != "" {
				t.Errorf("[%s] PostgreSQL %s detected on %s\nplan: %s", tc.name, node, rel, raw)
			}
		})
	}
}

func findPGSeqScan(node map[string]any, targetTable string) (string, string) {
	if nt, _ := node["Node Type"].(string); nt == "Seq Scan" {
		if rel, _ := node["Relation Name"].(string); rel == targetTable {
			return nt, rel
		}
	}
	if plans, ok := node["Plans"].([]any); ok {
		for _, p := range plans {
			if child, ok := p.(map[string]any); ok {
				if nt, rel := findPGSeqScan(child, targetTable); nt != "" {
					return nt, rel
				}
			}
		}
	}
	return "", ""
}

func BenchmarkRepresentativeQueries(b *testing.B) {
	dir := b.TempDir()
	ctx := context.Background()
	s, err := Open(ctx, Config{Driver: DriverSQLite, SQLitePath: dir + "/bench.sqlite"})
	if err != nil {
		b.Fatal(err)
	}
	defer s.Close()
	now := seedQueryPlanData(b, s, 50000)

	cases := representativePlanCases(now)
	targets := map[string]bool{
		"rate_samples_user_window":          true,
		"rate_samples_chain_window":         true,
		"rate_samples_node_chain_or_window": true,
		"samples_scope_window":              true,
		"audits_target_created_at_desc":     true,
		"audits_action_result_recent":       true,
		"worker_activity_prune_cutoff":      true,
		"worker_tasks_prune_deadline":       true,
		"resources_kind_order_id_desc":      true,
		"resources_kind_created_at_range":   true,
	}
	b.ResetTimer()
	for _, tc := range cases {
		if !targets[tc.name] {
			continue
		}
		b.Run(tc.name, func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				rows, err := s.DB.QueryContext(ctx, tc.sqliteQuery, tc.sqliteArgs...)
				if err != nil {
					b.Fatal(err)
				}
				for rows.Next() {
				}
				if err := rows.Err(); err != nil {
					rows.Close()
					b.Fatal(err)
				}
				rows.Close()
			}
		})
	}
}
