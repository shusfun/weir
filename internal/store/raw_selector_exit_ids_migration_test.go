package store

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/shusfun/weir/packages/contracts"
)

func TestMigrateSelectorExitIDs(t *testing.T) {
	for name, open := range backends(t) {
		t.Run(name, func(t *testing.T) {
			s := open(t)
			ctx := t.Context()

			if s.Driver == DriverSQLite {
				s.DB.SetMaxOpenConns(1)
			}

			u := s.Ent.User.Create().
				SetEmail("selector-mig@example.test").
				SetPasswordHash("pw-hash").
				SaveX(ctx)
			gv := s.Ent.ProxyGroupVersion.Create().
				SetOwnerID(u.ID).
				SetGroupID(11).
				SetSnapshot(contracts.ProxyGroup{}).
				SaveX(ctx)

			// 写入旧格式 JSON（含 selector.exit_id 与非选择器组混存、大整数字段保留）。
			legacyPolicy := `{"version":3,"revision":7,"groups":[{"id":1,"name":"普通组","kind":"url-test","members":["node:1"],"interval_seconds":300,"tolerance_ms":50},{"id":11,"name":"AI 专线","kind":"fallback","members":[],"selector":{"exit_id":17},"interval_seconds":300,"tolerance_ms":50}],"custom":{"version":2,"revision":2,"entries":[]}}`
			legacySnapshot := `{"id":11,"name":"AI 专线","kind":"fallback","members":[],"selector":{"exit_id":17},"interval_seconds":300,"tolerance_ms":50}`

			updUser := "UPDATE users SET proxy_policy = " + sqlPlaceholder(s.Driver, 1) + " WHERE id = " + sqlPlaceholder(s.Driver, 2)
			if _, err := s.DB.ExecContext(ctx, updUser, legacyPolicy, u.ID); err != nil {
				t.Fatalf("seed legacy user policy: %v", err)
			}
			updVer := "UPDATE proxy_group_versions SET snapshot = " + sqlPlaceholder(s.Driver, 1) + " WHERE id = " + sqlPlaceholder(s.Driver, 2)
			if _, err := s.DB.ExecContext(ctx, updVer, legacySnapshot, gv.ID); err != nil {
				t.Fatalf("seed legacy group version snapshot: %v", err)
			}

			// 额外构造一条含空 exit_ids 与旧 exit_id 并存、以及一条已是新格式的行。
			u2 := s.Ent.User.Create().
				SetEmail("selector-mig-2@example.test").
				SetPasswordHash("pw-hash").
				SaveX(ctx)
			legacyWithEmpty := `{"version":3,"revision":1,"groups":[{"id":12,"name":"AI 专线","kind":"fallback","members":[],"selector":{"exit_id":23,"exit_ids":[]}}]}`
			if _, err := s.DB.ExecContext(ctx, updUser, legacyWithEmpty, u2.ID); err != nil {
				t.Fatalf("seed legacy user2 policy: %v", err)
			}

			u3 := s.Ent.User.Create().
				SetEmail("selector-mig-3@example.test").
				SetPasswordHash("pw-hash").
				SaveX(ctx)
			alreadyNew := `{"version":3,"revision":1,"groups":[{"id":13,"name":"AI 专线","kind":"fallback","members":[],"selector":{"exit_ids":[5,9]}}]}`
			if _, err := s.DB.ExecContext(ctx, updUser, alreadyNew, u3.ID); err != nil {
				t.Fatalf("seed new user3 policy: %v", err)
			}

			// 第一次迁移。
			if err := migrateSelectorExitIDs(ctx, s.DB, s.Driver); err != nil {
				t.Fatalf("first migrateSelectorExitIDs: %v", err)
			}

			readJSON := func(table, col string, id int) map[string]any {
				t.Helper()
				q := "SELECT " + col + " FROM " + table + " WHERE id = " + sqlPlaceholder(s.Driver, 1)
				var raw any
				if err := s.DB.QueryRowContext(ctx, q, id).Scan(&raw); err != nil {
					t.Fatalf("read %s.%s id=%d: %v", table, col, id, err)
				}
				doc, ok, err := decodeJSONObjectUseNumber(raw)
				if err != nil || !ok {
					t.Fatalf("decode %s.%s id=%d: ok=%v err=%v", table, col, id, ok, err)
				}
				return doc
			}
			assertExitIDs := func(label string, sel map[string]any, want []int) {
				t.Helper()
				if _, hasOld := sel["exit_id"]; hasOld {
					t.Fatalf("%s still has legacy exit_id key: %#v", label, sel)
				}
				b, _ := json.Marshal(sel["exit_ids"])
				var got []int
				if err := json.Unmarshal(b, &got); err != nil {
					t.Fatalf("%s decode exit_ids: %v", label, err)
				}
				if !slices.Equal(got, want) {
					t.Fatalf("%s exit_ids = %v, want %v", label, got, want)
				}
			}

			uDoc := readJSON("users", "proxy_policy", u.ID)
			groups := uDoc["groups"].([]any)
			if len(groups) != 2 {
				t.Fatalf("user groups count = %d, want 2", len(groups))
			}
			normalGrp := groups[0].(map[string]any)
			if normalGrp["name"] != "普通组" {
				t.Fatalf("normal group corrupted: %#v", normalGrp)
			}
			if _, hasSel := normalGrp["selector"]; hasSel {
				t.Fatalf("normal group unexpectedly gained selector: %#v", normalGrp)
			}
			selGrp := groups[1].(map[string]any)
			assertExitIDs("user1.groups[1].selector", selGrp["selector"].(map[string]any), []int{17})

			u2Doc := readJSON("users", "proxy_policy", u2.ID)
			u2Sel := u2Doc["groups"].([]any)[0].(map[string]any)["selector"].(map[string]any)
			assertExitIDs("user2.groups[0].selector", u2Sel, []int{23})

			u3Doc := readJSON("users", "proxy_policy", u3.ID)
			u3Sel := u3Doc["groups"].([]any)[0].(map[string]any)["selector"].(map[string]any)
			assertExitIDs("user3.groups[0].selector", u3Sel, []int{5, 9})

			gvDoc := readJSON("proxy_group_versions", "snapshot", gv.ID)
			assertExitIDs("proxy_group_versions.snapshot.selector", gvDoc["selector"].(map[string]any), []int{17})

			// 记录变更基线后执行第二次迁移，验证零写入。
			var beforeChanges int64
			var beforeUserCTID, beforeVerCTID string
			if s.Driver == DriverSQLite {
				if err := s.DB.QueryRowContext(ctx, "SELECT total_changes()").Scan(&beforeChanges); err != nil {
					t.Fatalf("read total_changes before second run: %v", err)
				}
			} else {
				if err := s.DB.QueryRowContext(ctx, "SELECT ctid::text FROM users WHERE id = $1", u.ID).Scan(&beforeUserCTID); err != nil {
					t.Fatalf("read user ctid before second run: %v", err)
				}
				if err := s.DB.QueryRowContext(ctx, "SELECT ctid::text FROM proxy_group_versions WHERE id = $1", gv.ID).Scan(&beforeVerCTID); err != nil {
					t.Fatalf("read version ctid before second run: %v", err)
				}
			}

			if err := migrateSelectorExitIDs(ctx, s.DB, s.Driver); err != nil {
				t.Fatalf("second migrateSelectorExitIDs: %v", err)
			}

			if s.Driver == DriverSQLite {
				var afterChanges int64
				if err := s.DB.QueryRowContext(ctx, "SELECT total_changes()").Scan(&afterChanges); err != nil {
					t.Fatalf("read total_changes after second run: %v", err)
				}
				if afterChanges != beforeChanges {
					t.Fatalf("second migrateSelectorExitIDs performed %d SQLite row writes, want 0", afterChanges-beforeChanges)
				}
			} else {
				var afterUserCTID, afterVerCTID string
				if err := s.DB.QueryRowContext(ctx, "SELECT ctid::text FROM users WHERE id = $1", u.ID).Scan(&afterUserCTID); err != nil {
					t.Fatalf("read user ctid after second run: %v", err)
				}
				if err := s.DB.QueryRowContext(ctx, "SELECT ctid::text FROM proxy_group_versions WHERE id = $1", gv.ID).Scan(&afterVerCTID); err != nil {
					t.Fatalf("read version ctid after second run: %v", err)
				}
				if afterUserCTID != beforeUserCTID || afterVerCTID != beforeVerCTID {
					t.Fatalf("second migrateSelectorExitIDs rewrote Postgres rows: user %s->%s, ver %s->%s", beforeUserCTID, afterUserCTID, beforeVerCTID, afterVerCTID)
				}
			}
		})
	}
}
