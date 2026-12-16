package store

import (
	"fmt"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/edgecandidate"
	"github.com/shusfun/weir/internal/store/ent/edgepool"
	"github.com/shusfun/weir/internal/store/ent/edgeprobesample"
	"github.com/shusfun/weir/internal/store/ent/resource"
)

func TestUpgradeFromV0147ToV0148AndRestartPreservesMinUsers(t *testing.T) {
	for name, open := range backends(t) {
		t.Run(name, func(t *testing.T) {
			s := open(t)
			if s.Driver == DriverPostgres {
				lock := s.Lock.(pgLocker)
				lock.db.SetMaxOpenConns(1)
			}
			ctx := t.Context()

			// 降级回 v0.1.47 表结构：edge_pools 含 shadow_min_users（无 min_users / min_goodput_bps），无 edge_probe_samples，无 v0.1.48 新列。
			if s.Driver == DriverPostgres {
				stmts := []string{
					`DROP TABLE IF EXISTS edge_probe_samples`,
					`ALTER TABLE edge_obs_rollups DROP COLUMN IF EXISTS low_goodput_conns`,
					`ALTER TABLE edge_scores DROP COLUMN IF EXISTS k_anon_ready, DROP COLUMN IF EXISTS traffic_conns, DROP COLUMN IF EXISTS low_goodput_ratio, DROP COLUMN IF EXISTS local_probe_ok_rate, DROP COLUMN IF EXISTS local_probe_goodput_bps, DROP COLUMN IF EXISTS origin_check_ok`,
					`ALTER TABLE edge_pools DROP COLUMN IF EXISTS min_users, DROP COLUMN IF EXISTS min_goodput_bps, ADD COLUMN shadow_min_users bigint NOT NULL DEFAULT 3`,
				}
				for _, q := range stmts {
					if _, err := s.DB.ExecContext(ctx, q); err != nil {
						t.Fatalf("downgrade pg exec %q: %v", q, err)
					}
				}
			} else {
				stmts := []string{
					`DROP TABLE IF EXISTS edge_probe_samples`,
					`ALTER TABLE edge_obs_rollups DROP COLUMN low_goodput_conns`,
					`ALTER TABLE edge_scores DROP COLUMN k_anon_ready`,
					`ALTER TABLE edge_scores DROP COLUMN traffic_conns`,
					`ALTER TABLE edge_scores DROP COLUMN low_goodput_ratio`,
					`ALTER TABLE edge_scores DROP COLUMN local_probe_ok_rate`,
					`ALTER TABLE edge_scores DROP COLUMN local_probe_goodput_bps`,
					`ALTER TABLE edge_scores DROP COLUMN origin_check_ok`,
					`DROP TABLE edge_pools`,
					`CREATE TABLE edge_pools (id integer NOT NULL PRIMARY KEY AUTOINCREMENT, name text NOT NULL, revision integer NOT NULL DEFAULT 1, position integer NOT NULL DEFAULT 0, top_k integer NOT NULL DEFAULT 3, explore_ratio_pct integer NOT NULL DEFAULT 10, shadow_min_users integer NOT NULL DEFAULT 3, auto_promote bool NOT NULL DEFAULT true, auto_quarantine bool NOT NULL DEFAULT true, created_at datetime NOT NULL, updated_at datetime NOT NULL)`,
					`CREATE UNIQUE INDEX edge_pools_name_key ON edge_pools (name)`,
				}
				for _, q := range stmts {
					if _, err := s.DB.ExecContext(ctx, q); err != nil {
						t.Fatalf("downgrade sqlite exec %q: %v", q, err)
					}
				}
			}

			now := time.Now().UTC()
			for _, tc := range []struct {
				name           string
				shadowMinUsers int
			}{
				{"solo-pool", 1},
				{"team-pool", 5},
				{"dirty-zero", 0},
				{"dirty-over", 999},
			} {
				q := `INSERT INTO edge_pools (name, revision, position, top_k, explore_ratio_pct, shadow_min_users, auto_promote, auto_quarantine, created_at, updated_at) VALUES (` + sqlPlaceholders(s.Driver, 1, 10) + `)`
				if _, err := s.DB.ExecContext(ctx, q, tc.name, 2, 0, 3, 10, tc.shadowMinUsers, true, true, now, now); err != nil {
					t.Fatalf("seed v0.1.47 edge_pool %q: %v", tc.name, err)
				}
			}

			// 写入遗留 scout probe secret（两种命名风格）与无关资源，验证只清理残留 secret。
			s.Ent.Resource.Create().SetKind("scout-probe-secret").SetKey("1").SetOwnerID(1).SetData(map[string]any{"secret": "s1"}).SaveX(ctx)
			s.Ent.Resource.Create().SetKind("scout_probe_secret").SetKey("2").SetOwnerID(2).SetData(map[string]any{"secret": "s2"}).SaveX(ctx)
			s.Ent.Resource.Create().SetKind("settings").SetKey("keep-me").SetData(map[string]any{"ok": true}).SaveX(ctx)

			if _, err := s.DB.ExecContext(ctx, `UPDATE schema_migrations SET version='2026121601',checksum='v0147-checksum',stage='complete',status='applied'`); err != nil {
				t.Fatal(err)
			}

			// 第一次启动迁移：v0.1.47 -> v0.1.48。
			if err := s.migrate(ctx, ""); err != nil {
				t.Fatalf("v0.1.47 -> v0.1.48 migrate: %v", err)
			}

			hasLegacyCol, err := columnExists(ctx, s.DB, s.Driver, "edge_pools", "shadow_min_users")
			if err != nil {
				t.Fatal(err)
			}
			if hasLegacyCol {
				t.Fatal("edge_pools.shadow_min_users still exists after v0.1.48 upgrade")
			}

			wantMinUsers := map[string]int{
				"solo-pool":  1,
				"team-pool":  5,
				"dirty-zero": 3,
				"dirty-over": 3,
			}
			for poolName, want := range wantMinUsers {
				got, err := s.Ent.EdgePool.Query().Where(edgepool.NameEQ(poolName)).Only(ctx)
				if err != nil {
					t.Fatalf("query upgraded pool %q: %v", poolName, err)
				}
				if got.MinUsers != want || got.MinGoodputBps != 0 {
					t.Fatalf("pool %q after upgrade: min_users=%d (want %d), min_goodput_bps=%d", poolName, got.MinUsers, want, got.MinGoodputBps)
				}
			}

			for _, legacyKind := range []string{"scout-probe-secret", "scout_probe_secret"} {
				cnt, err := s.Ent.Resource.Query().Where(resource.KindEQ(legacyKind)).Count(ctx)
				if err != nil || cnt != 0 {
					t.Fatalf("legacy resource kind %q still present: count=%d err=%v", legacyKind, cnt, err)
				}
			}
			if exists, err := s.Ent.Resource.Query().Where(resource.KindEQ("settings"), resource.KeyEQ("keep-me")).Exist(ctx); err != nil || !exists {
				t.Fatalf("unrelated settings resource lost: exists=%v err=%v", exists, err)
			}

			// 验证新表与新列可正常写入读取。
			sample, err := s.Ent.EdgeProbeSample.Create().
				SetNodeID(1).
				SetCandidateCode("abcd1234").
				SetVantage(edgeprobesample.VantageLocalScout).
				SetExecutorGateID(7).
				SetExecutorBucketID("cn:ct:gd").
				SetStage("tls").
				SetHTTPStatus(200).
				SetBytes(65536).
				SetDurationMs(120).
				SetOk(true).
				SetAt(now).
				Save(ctx)
			if err != nil || sample.Vantage != edgeprobesample.VantageLocalScout {
				t.Fatalf("create EdgeProbeSample failed: sample=%+v err=%v", sample, err)
			}
			rollup, err := s.Ent.EdgeObsRollup.Create().
				SetNodeID(1).
				SetCandidateCode("abcd1234").
				SetBucketID("cn:ct:gd").
				SetHourAt(now.Truncate(time.Hour)).
				SetTrafficConns(5).
				SetLowGoodputConns(2).
				Save(ctx)
			if err != nil || rollup.LowGoodputConns != 2 {
				t.Fatalf("create EdgeObsRollup failed: rollup=%+v err=%v", rollup, err)
			}
			scoreRow, err := s.Ent.EdgeScore.Create().
				SetNodeID(1).
				SetCandidateCode("abcd1234").
				SetBucketID("cn:ct:gd").
				SetDistinctUsers(1).
				SetKAnonReady(false).
				SetTrafficConns(5).
				SetLowGoodputRatio(0.4).
				SetLocalProbeOkRate(1.0).
				SetLocalProbeGoodputBps(524288).
				SetOriginCheckOk(true).
				Save(ctx)
			if err != nil || scoreRow.KAnonReady || scoreRow.TrafficConns != 5 || scoreRow.OriginCheckOk == nil || !*scoreRow.OriginCheckOk {
				t.Fatalf("create EdgeScore failed: row=%+v err=%v", scoreRow, err)
			}

			// 模拟二次重启：再次执行 s.migrate，min_users=1 与 min_users=5 必须严格保持不变，不可被重置为 3！
			if err := s.migrate(ctx, ""); err != nil {
				t.Fatalf("second startup migrate failed: %v", err)
			}
			for poolName, want := range wantMinUsers {
				got := s.Ent.EdgePool.Query().Where(edgepool.NameEQ(poolName)).OnlyX(ctx)
				if got.MinUsers != want {
					t.Fatalf("pool %q min_users reset on second startup: got=%d want=%d", poolName, got.MinUsers, want)
				}
			}

			createdAfter, err := s.Ent.EdgePool.Create().SetName("post-upgrade-pool").SetMinUsers(1).SetMinGoodputBps(262144).Save(ctx)
			if err != nil || createdAfter.MinUsers != 1 || createdAfter.MinGoodputBps != 262144 {
				t.Fatalf("create pool after upgrade failed: %+v err=%v", createdAfter, err)
			}
		})
	}
}

func TestEmptyDBCheckExitConstraintsDoesNotCreateSchemaMigrations(t *testing.T) {
	for name, open := range backends(t) {
		t.Run(name, func(t *testing.T) {
			s := open(t)
			if s.Driver == DriverPostgres {
				lock := s.Lock.(pgLocker)
				lock.db.SetMaxOpenConns(1)
			}
			ctx := t.Context()

			g := s.Ent.Gate.Create().SetName("empty-gate").SetPublicKey("pk-empty-guard").SaveX(ctx)
			directExit := s.Ent.Exit.Create().SetGateID(g.ID).SetKind("freedom").SetTag("direct").SaveX(ctx)
			targetNode := s.Ent.Node.Create().SetGateID(g.ID).SetName("empty-target").SetKernel("sing-box").SetProtocol("vless").SetPort(23001).SetExitID(directExit.ID).SaveX(ctx)

			if _, err := s.DB.ExecContext(ctx, `DROP INDEX IF EXISTS exits_node_global_unique`); err != nil {
				t.Fatal(err)
			}
			if _, err := s.DB.ExecContext(ctx, `DROP INDEX IF EXISTS exits_node_owner_unique`); err != nil {
				t.Fatal(err)
			}
			s.Ent.Exit.Create().SetKind("node").SetExitNodeID(targetNode.ID).SetTag("dup-empty-1").SaveX(ctx)
			s.Ent.Exit.Create().SetKind("node").SetExitNodeID(targetNode.ID).SetTag("dup-empty-2").SaveX(ctx)
			if _, err := s.DB.ExecContext(ctx, `DROP TABLE schema_migrations`); err != nil {
				t.Fatal(err)
			}

			existsBefore, err := tableExists(ctx, s.DB, s.Driver, "schema_migrations")
			if err != nil || existsBefore {
				t.Fatalf("expected schema_migrations absent before migrate, exists=%v err=%v", existsBefore, err)
			}

			err = s.migrate(ctx, "")
			if err == nil || !strings.Contains(err.Error(), "duplicate kind='node' exits") {
				t.Fatalf("expected checkExitConstraints rejection, got %v", err)
			}

			existsAfter, err := tableExists(ctx, s.DB, s.Driver, "schema_migrations")
			if err != nil {
				t.Fatal(err)
			}
			if existsAfter {
				t.Fatal("schema_migrations must NOT be created when checkExitConstraints rejects startup")
			}
		})
	}
}

func TestEnsureEdgeRouteSaltConcurrentAndImmutable(t *testing.T) {
	for name, open := range backends(t) {
		t.Run(name, func(t *testing.T) {
			s := open(t)
			ctx := t.Context()

			const workers = 16
			start := make(chan struct{})
			salts := make([]string, workers)
			errs := make([]error, workers)
			var wg sync.WaitGroup
			for i := 0; i < workers; i++ {
				wg.Add(1)
				go func(idx int) {
					defer wg.Done()
					<-start
					salts[idx], errs[idx] = s.EnsureEdgeRouteSalt(ctx)
				}(i)
			}
			close(start)
			wg.Wait()

			var expected string
			for i := 0; i < workers; i++ {
				if errs[i] != nil {
					t.Fatalf("worker %d EnsureEdgeRouteSalt error: %v", i, errs[i])
				}
				if len(salts[i]) != 64 {
					t.Fatalf("worker %d unexpected salt length %d (%q)", i, len(salts[i]), salts[i])
				}
				if i == 0 {
					expected = salts[i]
				} else if salts[i] != expected {
					t.Fatalf("worker %d got divergent salt %q != %q", i, salts[i], expected)
				}
			}

			cnt, err := s.Ent.Resource.Query().Where(resource.KindEQ(EdgeRouteSaltResourceKind), resource.KeyEQ(EdgeRouteSaltResourceKey)).Count(ctx)
			if err != nil || cnt != 1 {
				t.Fatalf("expected single salt row, got count=%d err=%v", cnt, err)
			}
			again, err := s.EnsureEdgeRouteSalt(ctx)
			if err != nil || again != expected {
				t.Fatalf("subsequent EnsureEdgeRouteSalt = (%q, %v), want %q", again, err, expected)
			}

			// 破坏既有盐记录时必须明确报错，绝不静默覆盖轮换。
			if _, err := s.DB.ExecContext(ctx, `UPDATE resources SET data = `+sqlPlaceholder(s.Driver, 1)+` WHERE kind = `+sqlPlaceholder(s.Driver, 2)+` AND key = `+sqlPlaceholder(s.Driver, 3), `{}`, EdgeRouteSaltResourceKind, EdgeRouteSaltResourceKey); err != nil {
				t.Fatal(err)
			}
			if _, err := s.EnsureEdgeRouteSalt(ctx); err == nil {
				t.Fatal("expected error when stored edge route salt payload is empty")
			}
		})
	}
}

func TestRateSampleDedupNormalizationAndBounds(t *testing.T) {
	for name, open := range backends(t) {
		t.Run(name, func(t *testing.T) {
			t.Run("same_instant_multi_format_and_distinct_instant_kept", func(t *testing.T) {
				s := open(t)
				if s.Driver == DriverPostgres {
					lock := s.Lock.(pgLocker)
					lock.db.SetMaxOpenConns(1)
				}
				ctx := t.Context()

				if _, err := s.DB.ExecContext(ctx, `DROP INDEX IF EXISTS ratesample_user_id_node_id_chain_id_at`); err != nil {
					t.Fatal(err)
				}
				var atValues [4]any
				if s.Driver == DriverSQLite {
					atValues = [4]any{
						"2026-12-16T10:00:00Z",
						"2026-12-16 18:00:00+08:00",
						"2026-12-16 10:00:00 +0000 UTC",
						"2026-12-16T10:01:00Z",
					}
				} else {
					t0 := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
					t0Plus8 := t0.In(time.FixedZone("UTC+8", 8*3600))
					t1 := t0.Add(time.Minute)
					atValues = [4]any{t0, t0Plus8, t0, t1}
				}
				now := time.Now().UTC()
				ins := `INSERT INTO rate_samples (user_id, node_id, chain_id, at, bytes, seconds, created_at) VALUES (` + sqlPlaceholders(s.Driver, 1, 7) + `)`
				rows := []struct {
					at      any
					bytes   int64
					seconds float64
				}{
					{atValues[0], 100, 1.5},
					{atValues[1], 250, 2.5},
					{atValues[2], 50, 1.0},
					{atValues[3], 999, 9.0},
				}
				for _, r := range rows {
					if _, err := s.DB.ExecContext(ctx, ins, 1, 10, 0, r.at, r.bytes, r.seconds, now); err != nil {
						t.Fatalf("insert rate_sample: %v", err)
					}
				}

				if err := s.migrateRateSampleDedup(ctx); err != nil {
					t.Fatalf("migrateRateSampleDedup failed: %v", err)
				}

				all, err := s.Ent.RateSample.Query().Order(ent.Asc("id")).All(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if len(all) != 2 {
					t.Fatalf("expected 2 rate_samples after dedup, got %d: %+v", len(all), all)
				}
				if all[0].Bytes != 400 || all[0].Seconds != 5.0 {
					t.Fatalf("merged row mismatch: %+v, want bytes=400 seconds=5", all[0])
				}
				if all[1].Bytes != 999 || all[1].Seconds != 9.0 {
					t.Fatalf("distinct instant row altered: %+v", all[1])
				}
			})

			badCases := []struct {
				name       string
				b1, b2     int64
				s1, s2     float64
				pgSpecialS string
			}{
				{name: "negative_bytes", b1: -1, b2: 10, s1: 1, s2: 1},
				{name: "overflow_bytes", b1: math.MaxInt64, b2: 1, s1: 1, s2: 1},
				{name: "negative_seconds", b1: 10, b2: 20, s1: -0.5, s2: 1.0},
				{name: "overflow_seconds", b1: 10, b2: 20, s1: 1e308, s2: 1e308},
			}
			for _, tc := range badCases {
				t.Run(tc.name, func(t *testing.T) {
					s := open(t)
					ctx := t.Context()
					if _, err := s.DB.ExecContext(ctx, `DROP INDEX IF EXISTS ratesample_user_id_node_id_chain_id_at`); err != nil {
						t.Fatal(err)
					}
					t0 := time.Date(2026, 12, 16, 11, 0, 0, 0, time.UTC)
					ins := `INSERT INTO rate_samples (user_id, node_id, chain_id, at, bytes, seconds, created_at) VALUES (` + sqlPlaceholders(s.Driver, 1, 7) + `)`
					if _, err := s.DB.ExecContext(ctx, ins, 2, 20, 0, t0, tc.b1, tc.s1, t0); err != nil {
						t.Fatal(err)
					}
					if _, err := s.DB.ExecContext(ctx, ins, 2, 20, 0, t0, tc.b2, tc.s2, t0); err != nil {
						t.Fatal(err)
					}
					if err := s.migrateRateSampleDedup(ctx); err == nil {
						t.Fatalf("expected error for %s, got nil", tc.name)
					}
					if cnt, err := s.Ent.RateSample.Query().Count(ctx); err != nil || cnt != 2 {
						t.Fatalf("expected rollback preserving 2 rows, got count=%d err=%v", cnt, err)
					}
				})
			}

			if name == DriverPostgres {
				t.Run("pg_nan_seconds", func(t *testing.T) {
					s := open(t)
					ctx := t.Context()
					if _, err := s.DB.ExecContext(ctx, `DROP INDEX IF EXISTS ratesample_user_id_node_id_chain_id_at`); err != nil {
						t.Fatal(err)
					}
					t0 := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
					if _, err := s.DB.ExecContext(ctx, `INSERT INTO rate_samples (user_id, node_id, chain_id, at, bytes, seconds, created_at) VALUES (3, 30, 0, $1, 10, 'NaN'::double precision, $1), (3, 30, 0, $1, 20, 1.0, $1)`, t0); err != nil {
						t.Fatal(err)
					}
					if err := s.migrateRateSampleDedup(ctx); err == nil {
						t.Fatal("expected error for NaN seconds")
					}
				})
			}
		})
	}
}

func TestLegacyEdgePoolEntriesBackfillNormalizeAndLabel(t *testing.T) {
	for name, open := range backends(t) {
		t.Run(name, func(t *testing.T) {
			s := open(t)
			if s.Driver == DriverPostgres {
				lock := s.Lock.(pgLocker)
				lock.db.SetMaxOpenConns(1)
			}
			ctx := t.Context()

			if _, err := s.DB.ExecContext(ctx, `DROP TABLE edge_pools`); err != nil {
				t.Fatal(err)
			}
			if s.Driver == DriverPostgres {
				if _, err := s.DB.ExecContext(ctx, `CREATE TABLE edge_pools (id bigint GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY, name character varying(100) NOT NULL UNIQUE, entries jsonb NOT NULL, revision bigint NOT NULL DEFAULT 1, position bigint NOT NULL DEFAULT 0, created_at timestamp with time zone NOT NULL, updated_at timestamp with time zone NOT NULL)`); err != nil {
					t.Fatal(err)
				}
			} else {
				if _, err := s.DB.ExecContext(ctx, `CREATE TABLE edge_pools (id integer NOT NULL PRIMARY KEY AUTOINCREMENT, name text NOT NULL, entries json NOT NULL, revision integer NOT NULL DEFAULT 1, position integer NOT NULL DEFAULT 0, created_at datetime NOT NULL, updated_at datetime NOT NULL)`); err != nil {
					t.Fatal(err)
				}
				if _, err := s.DB.ExecContext(ctx, `CREATE UNIQUE INDEX edge_pools_name_key ON edge_pools (name)`); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := s.DB.ExecContext(ctx, `UPDATE schema_migrations SET version='2026121401',checksum='v0145-checksum'`); err != nil {
				t.Fatal(err)
			}

			longPrefix := strings.Repeat("长", 95)
			entriesJSON := fmt.Sprintf(`[
				{"id":"e1","addr":" EDGE.Example.COM. ","label":"","enabled":true},
				{"id":"e2","addr":"[2606:4700:4700::1111]","label":"   ","enabled":false},
				{"id":"e3","addr":"edge.example.com","label":"dup-after-norm","enabled":true},
				{"id":"e4","addr":"127.0.0.1","label":"private","enabled":true},
				{"id":"e5","addr":"https://bad.example.com/ws","label":"url","enabled":true},
				{"id":"e6","addr":" 104.16.0.55 ","label":"already-exists","enabled":true},
				{"id":"e7","addr":"104.16.0.66","label":%q,"enabled":true}
			]`, longPrefix+"1234567890")
			t0 := time.Now().UTC()
			var poolID int
			if err := s.DB.QueryRowContext(ctx, `INSERT INTO edge_pools (name,entries,revision,position,created_at,updated_at) VALUES ('norm-pool',$1,1,0,$2,$2) RETURNING id`, entriesJSON, t0).Scan(&poolID); err != nil {
				t.Fatal(err)
			}
			s.Ent.EdgeCandidate.Create().
				SetPoolID(poolID).
				SetCode("pre00001").
				SetAddr("104.16.0.55").
				SetLabel("existing").
				SetState(edgecandidate.StateActive).
				SaveX(ctx)

			if err := s.migrate(ctx, ""); err != nil {
				t.Fatalf("migrate failed: %v", err)
			}

			hasEntries, err := columnExists(ctx, s.DB, s.Driver, "edge_pools", "entries")
			if err != nil || hasEntries {
				t.Fatalf("edge_pools.entries still present: exists=%v err=%v", hasEntries, err)
			}

			cands, err := s.Ent.EdgeCandidate.Query().Where(edgecandidate.PoolIDEQ(poolID)).Order(ent.Asc(edgecandidate.FieldID)).All(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if len(cands) != 4 {
				t.Fatalf("expected 4 candidates (1 existing + 3 valid normalized), got %d: %+v", len(cands), cands)
			}
			if cands[1].Addr != "edge.example.com" || cands[1].Label != "edge.example.com" || cands[1].State != edgecandidate.StateActive {
				t.Fatalf("unexpected candidate 1: %+v", cands[1])
			}
			if cands[2].Addr != "2606:4700:4700::1111" || cands[2].Label != "2606:4700:4700::1111" || cands[2].State != edgecandidate.StateProposed {
				t.Fatalf("unexpected candidate 2: %+v", cands[2])
			}
			if cands[3].Addr != "104.16.0.66" || len([]rune(cands[3].Label)) != 100 {
				t.Fatalf("unexpected candidate 3 label len=%d: %+v", len([]rune(cands[3].Label)), cands[3])
			}
		})
	}
}
