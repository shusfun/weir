package store

import (
	"context"
	"encoding/json"
	"strconv"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent/credential"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/internal/store/ent/resource"
)

func TestMigrationRecoveryAndVersionGuard(t *testing.T) {
	for name, open := range backends(t) {
		t.Run(name, func(t *testing.T) {
			s := open(t)
			if s.Driver == DriverPostgres {
				lock := s.Lock.(pgLocker)
				lock.db.SetMaxOpenConns(1)
			}
			ctx := t.Context()
			u := s.Ent.User.Create().SetEmail("migration@example.test").SetPasswordHash("unchanged").SetQuota(1234).SaveX(ctx)
			// An interrupted idempotent stage resumes through Atlas on startup.
			if _, err := s.DB.ExecContext(ctx, `UPDATE schema_migrations SET version='2026111301',checksum='previous-release',status='running',stage='workers'`); err != nil {
				t.Fatal(err)
			}
			if err := s.migrate(ctx, ""); err != nil {
				t.Fatal(err)
			}
			if err := s.migrate(ctx, ""); err != nil {
				t.Fatal(err)
			}
			got := s.Ent.User.GetX(ctx, u.ID)
			if got.PasswordHash != u.PasswordHash || got.Quota != u.Quota {
				t.Fatal("migration changed account data")
			}
			var status string
			if err := s.DB.QueryRowContext(ctx, `SELECT status FROM schema_migrations WHERE version=$1`, schemaVersion).Scan(&status); err != nil || status != "applied" {
				t.Fatalf("status %s %v", status, err)
			}
			if _, err := s.DB.ExecContext(ctx, `UPDATE schema_migrations SET version='9999999999' WHERE version=$1`, schemaVersion); err != nil {
				t.Fatal(err)
			}
			if err := s.migrate(context.Background(), ""); err == nil {
				t.Fatal("older binary accepted newer database")
			}
		})
	}
}

func TestPreUpgradeNodesPortAndUoTMigration(t *testing.T) {
	for name, open := range backends(t) {
		t.Run(name, func(t *testing.T) {
			s := open(t)
			if s.Driver == DriverPostgres {
				lock := s.Lock.(pgLocker)
				lock.db.SetMaxOpenConns(1)
			}
			ctx := t.Context()

			g1 := s.Ent.Gate.Create().SetName("hk-entry").SetPublicKey("pk-entry-1").SetPublicHost("1.1.1.1").SaveX(ctx)
			g2 := s.Ent.Gate.Create().SetName("jp-target").SetPublicKey("pk-target-2").SetPublicHost("2.2.2.2").SaveX(ctx)
			directExit := s.Ent.Exit.Create().SetGateID(g2.ID).SetKind("freedom").SetTag("direct").SaveX(ctx)
			targetNode := s.Ent.Node.Create().
				SetGateID(g2.ID).
				SetName("jp-vless").
				SetKernel("sing-box").
				SetProtocol("vless").
				SetPort(20001).
				SetExitID(directExit.ID).
				SaveX(ctx)
			nodeExit := s.Ent.Exit.Create().
				SetKind("node").
				SetRemark("jp-relay-exit").
				SetTag("node-jp").
				SetExitNodeID(targetNode.ID).
				SaveX(ctx)

			formalKey := "exitx-" + strconv.Itoa(nodeExit.ID)
			formalCred := s.Ent.Credential.Create().
				SetNodeID(targetNode.ID).
				SetStatsKey(formalKey).
				SetPassword("formal-pw").
				SetInternal(true).
				SaveX(ctx)
			probeCred := s.Ent.Credential.Create().
				SetNodeID(targetNode.ID).
				SetStatsKey("probe-" + strconv.Itoa(targetNode.ID)).
				SetUUID("probe-uuid").
				SetPassword("probe-pw").
				SetInternal(true).
				SetPurpose("probe").
				SaveX(ctx)

			s.Ent.Resource.Create().
				SetKind("gate-uot").
				SetKey(strconv.Itoa(nodeExit.ID)).
				SetOwnerID(g2.ID).
				SetData(map[string]any{
					"exit_id":           nodeExit.ID,
					"node_id":           targetNode.ID,
					"entry_id":          g1.ID,
					"gate_id":           g2.ID,
					"port":              40001,
					"server_key":        "enc-srv",
					"user_key":          "enc-usr",
					"receiver_revision": 5,
					"ready":             true,
				}).
				SaveX(ctx)
			expiredID := 1099511627777
			s.Ent.Resource.Create().
				SetKind("gate-uot").
				SetKey(strconv.Itoa(expiredID)).
				SetOwnerID(g2.ID).
				SetData(map[string]any{
					"exit_id":       expiredID,
					"node_id":       targetNode.ID,
					"entry_id":      g1.ID,
					"gate_id":       g2.ID,
					"port":          40002,
					"server_key":    "enc-srv-exp",
					"user_key":      "enc-usr-exp",
					"probe":         true,
					"expires":       time.Now().Add(-time.Minute),
					"credential_id": probeCred.ID,
				}).
				SaveX(ctx)
			activeProbeID := 1099511627778
			s.Ent.Resource.Create().
				SetKind("gate-uot").
				SetKey(strconv.Itoa(activeProbeID)).
				SetOwnerID(g2.ID).
				SetData(map[string]any{
					"exit_id":       activeProbeID,
					"node_id":       targetNode.ID,
					"entry_id":      g1.ID,
					"gate_id":       g2.ID,
					"port":          40003,
					"server_key":    "enc-srv-act",
					"user_key":      "enc-usr-act",
					"probe":         true,
					"expires":       time.Now().Add(2 * time.Minute),
					"credential_id": probeCred.ID,
				}).
				SaveX(ctx)

			// Downgrade table schemas in place to mirror pre-2026120401 schema before running migrate().
			if s.Driver == DriverPostgres {
				stmts := []string{
					`ALTER TABLE nodes DROP COLUMN IF EXISTS role, ALTER COLUMN port SET NOT NULL`,
					`ALTER TABLE exits DROP COLUMN IF EXISTS pin_mode, DROP COLUMN IF EXISTS pinned_gate_id, DROP COLUMN IF EXISTS pinned_gate_name, DROP COLUMN IF EXISTS policy_version, DROP COLUMN IF EXISTS expires_at, DROP COLUMN IF EXISTS billing_note`,
					`ALTER TABLE gates DROP COLUMN IF EXISTS expires_at, DROP COLUMN IF EXISTS billing_note`,
				}
				for _, q := range stmts {
					if _, err := s.DB.ExecContext(ctx, q); err != nil {
						t.Fatal(err)
					}
				}
			} else {
				stmts := []string{
					`PRAGMA foreign_keys = OFF`,
					`CREATE TABLE nodes_old (id integer PRIMARY KEY AUTOINCREMENT, gate_id integer NOT NULL, name varchar(100) NOT NULL, preset varchar(64) NOT NULL DEFAULT '', kernel varchar(16) NOT NULL, protocol varchar(32) NOT NULL, port integer NOT NULL, network varchar(16) NOT NULL DEFAULT 'tcp', security varchar(16) NOT NULL DEFAULT 'none', settings json NULL, cert_id integer NULL, enabled bool NOT NULL DEFAULT true, created_at datetime NOT NULL, exit_id integer NOT NULL, CONSTRAINT nodes_exits_nodes FOREIGN KEY (exit_id) REFERENCES exits(id))`,
					`INSERT INTO nodes_old (id, gate_id, name, preset, kernel, protocol, port, network, security, settings, cert_id, enabled, created_at, exit_id) SELECT id, gate_id, name, preset, kernel, protocol, port, network, security, settings, cert_id, enabled, created_at, exit_id FROM nodes`,
					`DROP TABLE nodes`,
					`ALTER TABLE nodes_old RENAME TO nodes`,
					`CREATE UNIQUE INDEX node_gate_id_port ON nodes (gate_id, port)`,
					`CREATE TABLE exits_old (id integer PRIMARY KEY AUTOINCREMENT, gate_id integer NULL, owner_user_id integer NULL, remark varchar(100) NOT NULL DEFAULT '', kind varchar(32) NOT NULL, address varchar(255) NOT NULL DEFAULT '', port integer NOT NULL DEFAULT 0, username varchar(255) NOT NULL DEFAULT '', password text NOT NULL DEFAULT '', link text NOT NULL DEFAULT '', exit_node_id integer NULL, source json NULL, enabled bool NOT NULL DEFAULT true, tag varchar(64) NOT NULL, policy_type varchar(64) NOT NULL DEFAULT '', created_at datetime NOT NULL)`,
					`INSERT INTO exits_old (id, gate_id, owner_user_id, remark, kind, address, port, username, password, link, exit_node_id, source, enabled, tag, policy_type, created_at) SELECT id, gate_id, owner_user_id, remark, kind, address, port, username, password, link, exit_node_id, source, enabled, tag, policy_type, created_at FROM exits`,
					`DROP TABLE exits`,
					`ALTER TABLE exits_old RENAME TO exits`,
					`CREATE UNIQUE INDEX exit_gate_id_tag ON exits (gate_id, tag)`,
					`CREATE INDEX exit_owner_user_id_policy_type ON exits (owner_user_id, policy_type)`,
					`CREATE TABLE gates_old (id integer PRIMARY KEY AUTOINCREMENT, name varchar(100) NOT NULL, public_key varchar(255) NOT NULL, status varchar(32) NOT NULL DEFAULT 'active', public_host varchar(255) NOT NULL DEFAULT '', center_url varchar(255) NOT NULL DEFAULT '', version varchar(255) NOT NULL DEFAULT '', hostname varchar(255) NOT NULL DEFAULT '', arch varchar(32) NOT NULL DEFAULT 'amd64', last_seen_at datetime NULL, listening_ports json NULL, kernels_running json NULL, kernel_pins json NULL, host json NULL, panel json NULL, firewall json NULL, self_update json NULL, config_revision integer NOT NULL DEFAULT 1, applied_revision integer NOT NULL DEFAULT 0, failed_revision integer NOT NULL DEFAULT 0, last_error text NOT NULL DEFAULT '', xray_stats_port integer NOT NULL DEFAULT 0, singbox_stats_port integer NOT NULL DEFAULT 0, meter_epoch varchar(255) NOT NULL DEFAULT '', meter_seq integer NOT NULL DEFAULT 0, created_at datetime NOT NULL)`,
					`INSERT INTO gates_old SELECT id, name, public_key, status, public_host, center_url, version, hostname, arch, last_seen_at, listening_ports, kernels_running, kernel_pins, host, panel, firewall, self_update, config_revision, applied_revision, failed_revision, last_error, xray_stats_port, singbox_stats_port, meter_epoch, meter_seq, created_at FROM gates`,
					`DROP TABLE gates`,
					`ALTER TABLE gates_old RENAME TO gates`,
					`CREATE UNIQUE INDEX gates_public_key ON gates (public_key)`,
					`PRAGMA foreign_keys = ON`,
				}
				for _, q := range stmts {
					if _, err := s.DB.ExecContext(ctx, q); err != nil {
						t.Fatalf("exec %q: %v", q, err)
					}
				}
			}
			if _, err := s.DB.ExecContext(ctx, `UPDATE schema_migrations SET version='2026112001',checksum='previous-release',status='applied',stage='done'`); err != nil {
				t.Fatal(err)
			}

			// Run migration twice for idempotency.
			if err := s.migrate(ctx, ""); err != nil {
				t.Fatal(err)
			}
			if err := s.migrate(ctx, ""); err != nil {
				t.Fatal(err)
			}

			// Existing Gate / Exit / Node rows are intact with expected defaults.
			gotG2 := s.Ent.Gate.GetX(ctx, g2.ID)
			if gotG2.PublicHost != "2.2.2.2" || gotG2.ExpiresAt != nil || gotG2.BillingNote != "" {
				t.Fatalf("unexpected migrated gate: %+v", gotG2)
			}
			gotExit := s.Ent.Exit.GetX(ctx, nodeExit.ID)
			if gotExit.PinMode != "unrestricted" || gotExit.PolicyVersion != 1 || gotExit.ExpiresAt != nil {
				t.Fatalf("unexpected migrated exit: %+v", gotExit)
			}
			gotNode := s.Ent.Node.GetX(ctx, targetNode.ID)
			if gotNode.Role != node.RoleClient || gotNode.Port == nil || *gotNode.Port != 20001 || gotNode.ExitID != directExit.ID {
				t.Fatalf("unexpected migrated node: %+v", gotNode)
			}

			// Multiple relay nodes with NULL port on the same Gate succeed.
			r1, err := s.Ent.Node.Create().SetGateID(g2.ID).SetRole(node.RoleRelay).SetName("relay-1").SetKernel("").SetProtocol("").SetExitID(directExit.ID).Save(ctx)
			if err != nil || r1.Port != nil || r1.Role != node.RoleRelay {
				t.Fatalf("create relay-1: node=%+v err=%v", r1, err)
			}
			r2, err := s.Ent.Node.Create().SetGateID(g2.ID).SetRole(node.RoleRelay).SetName("relay-2").SetKernel("").SetProtocol("").SetExitID(directExit.ID).Save(ctx)
			if err != nil || r2.Port != nil {
				t.Fatalf("create relay-2 with NULL port on same gate: node=%+v err=%v", r2, err)
			}

			// Duplicate non-NULL port on the same Gate still violates unique constraint.
			if _, err := s.Ent.Node.Create().SetGateID(g2.ID).SetRole(node.RoleClient).SetName("dup-port").SetKernel("sing-box").SetProtocol("vless").SetPort(20001).SetExitID(directExit.ID).Save(ctx); err == nil {
				t.Fatal("duplicate non-NULL (gate_id, port) unexpectedly succeeded")
			}

			// Verify UoT migration and credential preservation.
			if _, err := s.Ent.Credential.Get(ctx, formalCred.ID); err != nil {
				t.Fatalf("formal credential deleted: %v", err)
			}
			if _, err := s.Ent.Credential.Get(ctx, probeCred.ID); err != nil {
				t.Fatalf("probe credential deleted: %v", err)
			}
			formalRow, err := s.Ent.Resource.Query().Where(resource.KindEQ("gate-uot"), resource.KeyEQ(strconv.Itoa(nodeExit.ID)+":"+strconv.Itoa(targetNode.ID))).Only(ctx)
			if err != nil {
				t.Fatalf("missing upgraded formal UoT row: %v", err)
			}
			var decoded uotMigrationRaw
			rawJSON, _ := json.Marshal(formalRow.Data)
			_ = json.Unmarshal(rawJSON, &decoded)
			if len(decoded.Entries) != 1 || decoded.Entries[0].EntryID != g1.ID || decoded.Entries[0].CredentialID != formalCred.ID || decoded.Entries[0].StatsKey != formalKey || !decoded.Entries[0].Ready || decoded.Entries[0].ReceiverRevision != 5 {
				t.Fatalf("unexpected migrated UoT entries: %+v", decoded)
			}
			if exists, err := s.Ent.Resource.Query().Where(resource.KindEQ("gate-uot"), resource.KeyEQ(strconv.Itoa(expiredID))).Exist(ctx); err != nil || exists {
				t.Fatalf("expired probe row still present: exists=%v err=%v", exists, err)
			}
			if exists, err := s.Ent.Resource.Query().Where(resource.KindEQ("gate-uot"), resource.KeyEQ("probe:"+strconv.Itoa(g1.ID)+":"+strconv.Itoa(targetNode.ID))).Exist(ctx); err != nil || !exists {
				t.Fatalf("active probe row missing after upgrade: exists=%v err=%v", exists, err)
			}
			if n, err := s.Ent.Credential.Query().Where(credential.PurposeEQ("probe")).Count(ctx); err != nil || n != 1 {
				t.Fatalf("unexpected probe credential count=%d err=%v", n, err)
			}
		})
	}
}

func TestEdgePoolIncrementalMigration(t *testing.T) {
	for name, open := range backends(t) {
		t.Run(name, func(t *testing.T) {
			s := open(t)
			ctx := t.Context()
			const rateIndex = "ratesample_user_id_node_id_chain_id_at"
			statements := []string{
				"DROP INDEX " + rateIndex,
				"ALTER TABLE rate_samples DROP COLUMN edge_entry_id",
				"CREATE UNIQUE INDEX " + rateIndex + " ON rate_samples (user_id, node_id, chain_id, at)",
				"DROP INDEX node_edge_pool_id",
				"ALTER TABLE nodes DROP COLUMN edge_pool_id",
				"ALTER TABLE nodes DROP COLUMN edge_mode",
				"DROP INDEX credential_node_id_edge_entry_id",
				"ALTER TABLE credentials DROP COLUMN edge_entry_id",
				"DROP TABLE edge_pools",
				"UPDATE schema_migrations SET version='2026120401',checksum='previous-release'",
			}
			for _, stmt := range statements {
				if _, err := s.DB.ExecContext(ctx, stmt); err != nil {
					t.Fatalf("%s: %v", stmt, err)
				}
			}
			g := s.Ent.Gate.Create().SetName("old").SetPublicKey("old").SaveX(ctx)
			ex := s.Ent.Exit.Create().SetGateID(g.ID).SetKind("freedom").SetTag("direct").SaveX(ctx)
			at := time.Now().UTC().Truncate(time.Minute)
			var nodeID, credID int
			if err := s.DB.QueryRowContext(ctx, `INSERT INTO nodes (gate_id,name,kernel,protocol,exit_id,created_at) VALUES ($1,'old','xray','vless',$2,$3) RETURNING id`, g.ID, ex.ID, at).Scan(&nodeID); err != nil {
				t.Fatal(err)
			}
			if err := s.DB.QueryRowContext(ctx, `INSERT INTO credentials (node_id,stats_key,uuid,created_at) VALUES ($1,'old','historic-uuid',$2) RETURNING id`, nodeID, at).Scan(&credID); err != nil {
				t.Fatal(err)
			}
			if _, err := s.DB.ExecContext(ctx, `INSERT INTO rate_samples (user_id,node_id,at,bytes,seconds,created_at) VALUES (1,$1,$2,999,30,$2)`, nodeID, at); err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 2; i++ {
				if err := s.migrate(ctx, ""); err != nil {
					t.Fatal(err)
				}
			}
			n := s.Ent.Node.GetX(ctx, nodeID)
			cr := s.Ent.Credential.GetX(ctx, credID)
			old := s.Ent.RateSample.Query().OnlyX(ctx)
			if n.EdgeMode != "off" || n.EdgePoolID != nil || cr.EdgeEntryID != nil || cr.UUID != "historic-uuid" || old.EdgeEntryID != "" || old.Bytes != 999 {
				t.Fatalf("原有数据迁移错误: node=%+v cred=%+v rate=%+v", n, cr, old)
			}
			for _, id := range []string{"aabbccddeeff", "bbccddeeffaa"} {
				if _, err := s.Ent.RateSample.Create().SetUserID(1).SetNodeID(nodeID).SetAt(old.At).SetEdgeEntryID(id).Save(ctx); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := s.Ent.RateSample.Create().SetUserID(1).SetNodeID(nodeID).SetAt(old.At).Save(ctx); err == nil {
				t.Fatal("相同入口和分钟应保持唯一")
			}
		})
	}
}

func TestPreUpgradeUsersPasswordWeakMigration(t *testing.T) {
	for name, open := range backends(t) {
		t.Run(name, func(t *testing.T) {
			s := open(t)
			if s.Driver == DriverPostgres {
				lock := s.Lock.(pgLocker)
				lock.db.SetMaxOpenConns(1)
			}
			ctx := t.Context()
			u := s.Ent.User.Create().
				SetEmail("legacy-weak@example.test").
				SetPasswordHash("$2a$10$legacyhashvalue").
				SetQuota(4096).
				SaveX(ctx)

			stmts := []string{
				`ALTER TABLE users DROP COLUMN password_weak`,
				`ALTER TABLE users DROP COLUMN password_weak_reason`,
				`UPDATE schema_migrations SET version='2026121301',checksum='previous-release',status='applied',stage='complete'`,
			}
			for _, stmt := range stmts {
				if _, err := s.DB.ExecContext(ctx, stmt); err != nil {
					t.Fatalf("exec %q: %v", stmt, err)
				}
			}

			for i := 0; i < 2; i++ {
				if err := s.migrate(ctx, ""); err != nil {
					t.Fatalf("migrate pass %d: %v", i+1, err)
				}
			}

			got := s.Ent.User.GetX(ctx, u.ID)
			if got.ID != u.ID || got.Email != u.Email || got.PasswordHash != u.PasswordHash || got.Quota != u.Quota {
				t.Fatalf("existing user data altered after migration: %+v", got)
			}
			if got.PasswordWeak != nil || got.PasswordWeakReason != "" {
				t.Fatalf("expected nil/empty password_weak fields on legacy row, got weak=%v reason=%q", got.PasswordWeak, got.PasswordWeakReason)
			}
		})
	}
}
