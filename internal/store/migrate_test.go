package store

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/credential"
	"github.com/shusfun/weir/internal/store/ent/edgecandidate"
	"github.com/shusfun/weir/internal/store/ent/link"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/internal/store/ent/ratesample"
	"github.com/shusfun/weir/internal/store/ent/resource"
)

func TestMigrationRecoveryAndVersionGuard(t *testing.T) {
	for name, open := range backendsEmpty(t) {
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
			if err := s.DB.QueryRowContext(ctx, `SELECT status FROM schema_migrations WHERE version=$1`, SchemaVersion).Scan(&status); err != nil || status != "applied" {
				t.Fatalf("status %s %v", status, err)
			}
			if _, err := s.DB.ExecContext(ctx, `UPDATE schema_migrations SET version='9999999999' WHERE version=$1`, SchemaVersion); err != nil {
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
			if s.Driver == DriverPostgres {
				lock := s.Lock.(pgLocker)
				lock.db.SetMaxOpenConns(1)
			}
			ctx := t.Context()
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
			if _, err := s.DB.ExecContext(ctx, `INSERT INTO rate_samples (user_id,node_id,chain_id,at,bytes,seconds,created_at) VALUES (1,$1,0,$2,999,30,$2)`, nodeID, at); err != nil {
				t.Fatal(err)
			}
			if _, err := s.DB.ExecContext(ctx, `UPDATE schema_migrations SET version='2026121401',checksum='previous-release'`); err != nil {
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
			if n.EdgeMode != "off" || n.EdgePoolID != nil || cr.UUID != "historic-uuid" || old.Bytes != 999 || g.Role != "gate" {
				t.Fatalf("原有数据迁移错误: node=%+v cred=%+v rate=%+v gate=%+v", n, cr, old, g)
			}
			// 重建后的 4 列唯一索引 (user_id, node_id, chain_id, at) 对同分钟同路径生效，不同 chain_id 允许写入。
			if _, err := s.Ent.RateSample.Create().SetUserID(1).SetNodeID(nodeID).SetChainID(1).SetAt(old.At).Save(ctx); err != nil {
				t.Fatalf("different chain_id failed: %v", err)
			}
			if _, err := s.Ent.RateSample.Create().SetUserID(1).SetNodeID(nodeID).SetChainID(0).SetAt(old.At).Save(ctx); err == nil {
				t.Fatal("duplicate (user_id, node_id, chain_id, at) unexpectedly succeeded")
			}
			pool := s.Ent.EdgePool.Create().SetName("终态优选池").SaveX(ctx)
			if pool.TopK != 3 || pool.ExploreRatioPct != 10 || pool.MinUsers != 3 || pool.MinGoodputBps != 0 || !pool.AutoPromote || !pool.AutoQuarantine {
				t.Fatalf("unexpected edge_pool defaults: %+v", pool)
			}
		})
	}
}

func isLowerHex32(v string) bool {
	if len(v) != 32 {
		return false
	}
	for i := 0; i < len(v); i++ {
		c := v[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func TestExitConstraintsAndEdgeLinkTagMigrationAndHooks(t *testing.T) {
	for name, open := range backends(t) {
		t.Run(name, func(t *testing.T) {
			s := open(t)
			if s.Driver == DriverPostgres {
				lock := s.Lock.(pgLocker)
				lock.db.SetMaxOpenConns(1)
			}
			ctx := t.Context()

			// 1. Link Hook：Direct Create、Tx Create、无关字段更新保原 tag、Token 更新自动轮换 tag、清空 tag 拒绝。
			directLink := s.Ent.Link.Create().SetUserID(1).SetName("主订阅").SetToken("tok-direct-1234567890").SaveX(ctx)
			if directLink.EdgeLinkTag == nil || !isLowerHex32(*directLink.EdgeLinkTag) {
				t.Fatalf("create link missing 32-hex edge_link_tag: %+v", directLink.EdgeLinkTag)
			}
			origTag := *directLink.EdgeLinkTag
			origToken := directLink.Token

			updatedSame := directLink.Update().SetName("改名").SetLastBucketID("cn:ct:gd").SaveX(ctx)
			if updatedSame.EdgeLinkTag == nil || *updatedSame.EdgeLinkTag != origTag || updatedSame.LastBucketID != "cn:ct:gd" {
				t.Fatalf("updating non-token changed edge_link_tag: %v -> %v", origTag, updatedSame.EdgeLinkTag)
			}
			if _, err := updatedSame.Update().ClearEdgeLinkTag().Save(ctx); err == nil {
				t.Fatal("clearing edge_link_tag should be rejected")
			}

			rotated := updatedSame.Update().SetToken("tok-rotated-1234567890").SaveX(ctx)
			if rotated.Token != "tok-rotated-1234567890" || rotated.EdgeLinkTag == nil || !isLowerHex32(*rotated.EdgeLinkTag) || *rotated.EdgeLinkTag == origTag {
				t.Fatalf("rotating token did not issue fresh edge_link_tag: got=%v orig=%s", rotated.EdgeLinkTag, origTag)
			}

			tx, err := s.Ent.Tx(ctx)
			if err != nil {
				t.Fatal(err)
			}
			txLink := tx.Link.Create().SetUserID(2).SetName("事务订阅").SetToken("tok-tx-1234567890").SaveX(ctx)
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}
			if txLink.EdgeLinkTag == nil || !isLowerHex32(*txLink.EdgeLinkTag) {
				t.Fatalf("tx create link missing 32-hex edge_link_tag: %v", txLink.EdgeLinkTag)
			}
			// 冲突绝不轮换 Link.Token。
			if _, err := s.Ent.Link.Create().SetUserID(3).SetToken("tok-conflict-keep-token").SetEdgeLinkTag(*txLink.EdgeLinkTag).Save(ctx); err == nil {
				t.Fatal("duplicate non-empty edge_link_tag should fail")
			}
			if kept := s.Ent.Link.GetX(ctx, txLink.ID); kept.Token != "tok-tx-1234567890" {
				t.Fatalf("conflict altered existing Link.Token: %q", kept.Token)
			}
			if rotated.Token == origToken {
				t.Fatal("sanity check")
			}

			// 2. raw_edge_link_tag 纯 Go 回填存量 NULL / 空字符串，且保留原 Token。
			now := time.Now().UTC()
			if _, err := s.DB.ExecContext(ctx, `DROP INDEX IF EXISTS links_edge_link_tag_unique`); err != nil {
				t.Fatal(err)
			}
			if _, err := s.DB.ExecContext(ctx, `INSERT INTO links (user_id,name,token,all_nodes,enabled,used,last_bucket_id,edge_link_tag,created_at) VALUES (10,'legacy-null','legacy-token-null',true,true,0,'',NULL,$1)`, now); err != nil {
				t.Fatal(err)
			}
			if _, err := s.DB.ExecContext(ctx, `INSERT INTO links (user_id,name,token,all_nodes,enabled,used,last_bucket_id,edge_link_tag,created_at) VALUES (11,'legacy-empty','legacy-token-empty',true,true,0,'','',$1)`, now); err != nil {
				t.Fatal(err)
			}
			if err := s.migrateEdgeLinkTags(ctx); err != nil {
				t.Fatalf("migrateEdgeLinkTags: %v", err)
			}
			for _, tc := range []struct {
				userID int
				token  string
			}{{10, "legacy-token-null"}, {11, "legacy-token-empty"}} {
				got, err := s.Ent.Link.Query().Where(link.UserIDEQ(tc.userID)).Only(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if got.Token != tc.token || got.EdgeLinkTag == nil || !isLowerHex32(*got.EdgeLinkTag) {
					t.Fatalf("legacy link %+v lost token or failed tag backfill: %+v", tc, got)
				}
			}

			// 3. raw_exit_constraints 重复检查与部分唯一索引语义。
			g := s.Ent.Gate.Create().SetName("exit-gate").SetPublicKey("pk-exit-constraint").SaveX(ctx)
			directExit := s.Ent.Exit.Create().SetGateID(g.ID).SetKind("freedom").SetTag("direct").SaveX(ctx)
			targetNode := s.Ent.Node.Create().SetGateID(g.ID).SetName("exit-target").SetKernel("sing-box").SetProtocol("vless").SetPort(21000).SetExitID(directExit.ID).SaveX(ctx)

			// 允许全局 (NULL) 与不同 owner_user_id (7, 8) 共用同一个 exit_node_id。
			eGlobal := s.Ent.Exit.Create().SetKind("node").SetExitNodeID(targetNode.ID).SetTag("exit-g-1").SetRemark("全局").SaveX(ctx)
			eUser7 := s.Ent.Exit.Create().SetKind("node").SetOwnerUserID(7).SetExitNodeID(targetNode.ID).SetTag("exit-u7-1").SaveX(ctx)
			_ = s.Ent.Exit.Create().SetKind("node").SetOwnerUserID(8).SetExitNodeID(targetNode.ID).SetTag("exit-u8-1").SaveX(ctx)
			if err := s.migrateExitConstraints(ctx); err != nil {
				t.Fatalf("distinct owners sharing exit_node_id should pass: %v", err)
			}
			// 不同 gate_id 也受同 owner/global 部分唯一索引约束。
			if _, err := s.Ent.Exit.Create().SetKind("node").SetGateID(g.ID).SetExitNodeID(targetNode.ID).SetTag("exit-g-dup").Save(ctx); err == nil {
				t.Fatal("duplicate global kind='node' exit (with gate_id) should violate unique index")
			}
			if _, err := s.Ent.Exit.Create().SetKind("node").SetOwnerUserID(7).SetGateID(g.ID).SetExitNodeID(targetNode.ID).SetTag("exit-u7-dup").Save(ctx); err == nil {
				t.Fatal("duplicate user-owned kind='node' exit should violate unique index")
			}

			// 删索引造脏重复，验证启动迁移严报错并列明 exit_id / exit_node_id / owner_user_id 与引用计数。
			if _, err := s.DB.ExecContext(ctx, `DROP INDEX IF EXISTS exits_node_global_unique`); err != nil {
				t.Fatal(err)
			}
			if _, err := s.DB.ExecContext(ctx, `DROP INDEX IF EXISTS exits_node_owner_unique`); err != nil {
				t.Fatal(err)
			}
			eDup := s.Ent.Exit.Create().SetKind("node").SetExitNodeID(targetNode.ID).SetTag("exit-g-dirty-dup").SaveX(ctx)
			_ = s.Ent.Node.Create().SetGateID(g.ID).SetName("ref-node").SetKernel("sing-box").SetProtocol("vless").SetPort(21001).SetExitID(eGlobal.ID).SaveX(ctx)
			_ = s.Ent.Chain.Create().SetUserID(7).SetName("c1").SetEntryNodeID(targetNode.ID).SetExitID(eGlobal.ID).SaveX(ctx)
			_ = s.Ent.Route.Create().SetGateID(g.ID).SetDomain("example.test").SetExitID(eGlobal.ID).SaveX(ctx)

			err = s.migrateExitConstraints(ctx)
			if err == nil {
				t.Fatal("expected migrateExitConstraints to block startup on duplicate kind='node' exits")
			}
			msg := err.Error()
			for _, wantSubstr := range []string{
				"exit_id=" + strconv.Itoa(eGlobal.ID),
				"exit_id=" + strconv.Itoa(eDup.ID),
				"exit_node_id=" + strconv.Itoa(targetNode.ID),
				"owner_user_id=NULL",
				"refs={nodes:1,chains:1,routes:1}",
			} {
				if !strings.Contains(msg, wantSubstr) {
					t.Fatalf("error %q missing expected detail %q", msg, wantSubstr)
				}
			}
			_ = eUser7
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

func isLowerHex8(v string) bool {
	if len(v) != 8 {
		return false
	}
	for i := 0; i < len(v); i++ {
		c := v[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func indexExistsForTest(ctx context.Context, s *Store, indexName string) (bool, error) {
	var exists bool
	var err error
	if s.Driver == DriverPostgres {
		err = s.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pg_indexes WHERE schemaname = current_schema() AND indexname = $1)`, indexName).Scan(&exists)
	} else {
		err = s.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM sqlite_master WHERE type = 'index' AND name = ?)`, indexName).Scan(&exists)
	}
	return exists, err
}

func TestUpgradeFromV0145EdgeSchema(t *testing.T) {
	for name, open := range backends(t) {
		t.Run(name, func(t *testing.T) {
			t.Run("upgrade_v0145_full", func(t *testing.T) {
				s := open(t)
				if s.Driver == DriverPostgres {
					lock := s.Lock.(pgLocker)
					lock.db.SetMaxOpenConns(1)
				}
				ctx := t.Context()

				u := s.Ent.User.Create().SetEmail("v0145@example.test").SetPasswordHash("h").SaveX(ctx)
				g := s.Ent.Gate.Create().SetName("v0145-gate").SetPublicKey("pk-v0145-edge").SaveX(ctx)
				directExit := s.Ent.Exit.Create().SetGateID(g.ID).SetKind("freedom").SetTag("direct").SaveX(ctx)
				n := s.Ent.Node.Create().SetGateID(g.ID).SetName("v0145-node").SetKernel("xray").SetProtocol("vless").SetPort(22001).SetExitID(directExit.ID).SaveX(ctx)
				l := s.Ent.Link.Create().SetUserID(u.ID).SetName("v0145-link").SetToken("tok-v0145-edge-upgrade").SaveX(ctx)
				ch := s.Ent.Chain.Create().SetUserID(u.ID).SetName("v0145-chain").SetEntryNodeID(n.ID).SetExitID(directExit.ID).SaveX(ctx)

				// 还原为真实 v0.1.45 表结构（schema_migrations=2026121401）。
				stmts := []string{
					`DROP TABLE IF EXISTS edge_candidates`,
					`DROP TABLE IF EXISTS edge_bucket_users`,
					`DROP TABLE IF EXISTS edge_obs_rollups`,
					`DROP TABLE IF EXISTS edge_scores`,
					`DROP INDEX IF EXISTS ratesample_user_id_node_id_chain_id_at`,
					`ALTER TABLE rate_samples ADD COLUMN edge_entry_id varchar(64) NOT NULL DEFAULT ''`,
					`CREATE UNIQUE INDEX ratesample_user_id_node_id_chain_id_at ON rate_samples (user_id, node_id, chain_id, edge_entry_id, at)`,
					`DROP INDEX IF EXISTS credential_node_id`,
					`ALTER TABLE credentials ADD COLUMN edge_entry_id varchar(64) NULL`,
					`CREATE INDEX credential_node_id_edge_entry_id ON credentials (node_id, edge_entry_id)`,
					`DROP TABLE edge_pools`,
					`DROP INDEX IF EXISTS links_edge_link_tag_unique`,
					`ALTER TABLE links DROP COLUMN last_bucket_id`,
					`ALTER TABLE links DROP COLUMN edge_link_tag`,
					`ALTER TABLE gates DROP COLUMN role`,
				}
				if s.Driver == DriverPostgres {
					stmts = append(stmts,
						`CREATE TABLE edge_pools (id bigint GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY, name character varying(100) NOT NULL UNIQUE, entries jsonb NOT NULL, revision bigint NOT NULL DEFAULT 1, position bigint NOT NULL DEFAULT 0, created_at timestamp with time zone NOT NULL, updated_at timestamp with time zone NOT NULL)`,
					)
				} else {
					stmts = append(stmts,
						`CREATE TABLE edge_pools (id integer NOT NULL PRIMARY KEY AUTOINCREMENT, name text NOT NULL, entries json NOT NULL, revision integer NOT NULL DEFAULT 1, position integer NOT NULL DEFAULT 0, created_at datetime NOT NULL, updated_at datetime NOT NULL)`,
						`CREATE UNIQUE INDEX edge_pools_name_key ON edge_pools (name)`,
					)
				}
				for _, stmt := range stmts {
					if _, err := s.DB.ExecContext(ctx, stmt); err != nil {
						t.Fatalf("downgrade exec %q: %v", stmt, err)
					}
				}
				if _, err := s.DB.ExecContext(ctx, `DELETE FROM schema_migrations`); err != nil {
					t.Fatal(err)
				}
				if _, err := s.DB.ExecContext(ctx, `INSERT INTO schema_migrations(version,checksum,stage,status,updated_at) VALUES ('2026121401','v0145-checksum','complete','applied',1734134400000)`); err != nil {
					t.Fatal(err)
				}

				t0 := time.Now().UTC().Truncate(time.Minute)
				var rsKeepID, rsOtherID int
				if err := s.DB.QueryRowContext(ctx,
					`INSERT INTO rate_samples (user_id,node_id,chain_id,edge_entry_id,at,bytes,seconds,created_at) VALUES ($1,$2,0,'',$3,100,10,$3) RETURNING id`,
					u.ID, n.ID, t0,
				).Scan(&rsKeepID); err != nil {
					t.Fatal(err)
				}
				if _, err := s.DB.ExecContext(ctx,
					`INSERT INTO rate_samples (user_id,node_id,chain_id,edge_entry_id,at,bytes,seconds,created_at) VALUES ($1,$2,0,'e1',$3,200,15,$3), ($1,$2,0,'e2',$3,300,20,$3)`,
					u.ID, n.ID, t0,
				); err != nil {
					t.Fatal(err)
				}
				if err := s.DB.QueryRowContext(ctx,
					`INSERT INTO rate_samples (user_id,node_id,chain_id,edge_entry_id,at,bytes,seconds,created_at) VALUES ($1,$2,$3,'e1',$4,50,5,$4) RETURNING id`,
					u.ID, n.ID, ch.ID, t0,
				).Scan(&rsOtherID); err != nil {
					t.Fatal(err)
				}

				// 构造三类凭据：edge+direct（含 NULL vs 0 隔离测试）、edge-only、internal=true（含探测子凭据）。
				var credDirect, credEdge1, credEdge2, credDirectProbe, credEdge1Probe int
				var credEdgeOnlyKeep, credEdgeOnlyDrop, credEdgeOnlyDropProbe int
				var credChainZero, credInternalNull, credInternalEdge int

				if err := s.DB.QueryRowContext(ctx,
					`INSERT INTO credentials (node_id,edge_entry_id,link_id,chain_id,user_id,stats_key,uuid,password,internal,created_at) VALUES ($1,NULL,$2,NULL,$3,'k-direct','u-dir','p-dir',false,$4) RETURNING id`,
					n.ID, l.ID, u.ID, t0,
				).Scan(&credDirect); err != nil {
					t.Fatal(err)
				}
				if err := s.DB.QueryRowContext(ctx,
					`INSERT INTO credentials (node_id,edge_entry_id,link_id,chain_id,user_id,stats_key,uuid,password,internal,created_at) VALUES ($1,'e1',$2,NULL,$3,'k-edge-1','u-e1','p-e1',false,$4) RETURNING id`,
					n.ID, l.ID, u.ID, t0,
				).Scan(&credEdge1); err != nil {
					t.Fatal(err)
				}
				if err := s.DB.QueryRowContext(ctx,
					`INSERT INTO credentials (node_id,edge_entry_id,link_id,chain_id,user_id,stats_key,uuid,password,internal,created_at) VALUES ($1,'e2',$2,NULL,$3,'k-edge-2','u-e2','p-e2',false,$4) RETURNING id`,
					n.ID, l.ID, u.ID, t0,
				).Scan(&credEdge2); err != nil {
					t.Fatal(err)
				}
				if err := s.DB.QueryRowContext(ctx,
					`INSERT INTO credentials (node_id,edge_entry_id,link_id,chain_id,user_id,stats_key,uuid,password,internal,probe_parent_id,created_at) VALUES ($1,NULL,$2,NULL,$3,'k-dir-probe','u-dp','p-dp',false,$4,$5) RETURNING id`,
					n.ID, l.ID, u.ID, credDirect, t0,
				).Scan(&credDirectProbe); err != nil {
					t.Fatal(err)
				}
				if err := s.DB.QueryRowContext(ctx,
					`INSERT INTO credentials (node_id,edge_entry_id,link_id,chain_id,user_id,stats_key,uuid,password,internal,probe_parent_id,created_at) VALUES ($1,'e1',$2,NULL,$3,'k-e1-probe','u-e1p','p-e1p',false,$4,$5) RETURNING id`,
					n.ID, l.ID, u.ID, credEdge1, t0,
				).Scan(&credEdge1Probe); err != nil {
					t.Fatal(err)
				}

				if err := s.DB.QueryRowContext(ctx,
					`INSERT INTO credentials (node_id,edge_entry_id,link_id,chain_id,user_id,stats_key,uuid,password,internal,created_at) VALUES ($1,'e1',$2,$3,$4,'k-eo-1','u-eo1','p-eo1',false,$5) RETURNING id`,
					n.ID, l.ID, ch.ID, u.ID, t0,
				).Scan(&credEdgeOnlyKeep); err != nil {
					t.Fatal(err)
				}
				if err := s.DB.QueryRowContext(ctx,
					`INSERT INTO credentials (node_id,edge_entry_id,link_id,chain_id,user_id,stats_key,uuid,password,internal,created_at) VALUES ($1,'e2',$2,$3,$4,'k-eo-2','u-eo2','p-eo2',false,$5) RETURNING id`,
					n.ID, l.ID, ch.ID, u.ID, t0,
				).Scan(&credEdgeOnlyDrop); err != nil {
					t.Fatal(err)
				}
				if err := s.DB.QueryRowContext(ctx,
					`INSERT INTO credentials (node_id,edge_entry_id,link_id,chain_id,user_id,stats_key,uuid,password,internal,probe_parent_id,created_at) VALUES ($1,'e2',$2,$3,$4,'k-eo2-probe','u-eo2p','p-eo2p',false,$5,$6) RETURNING id`,
					n.ID, l.ID, ch.ID, u.ID, credEdgeOnlyDrop, t0,
				).Scan(&credEdgeOnlyDropProbe); err != nil {
					t.Fatal(err)
				}

				// chain_id = 0 必须与 chain_id IS NULL 严格区分，不能误合并删除。
				if err := s.DB.QueryRowContext(ctx,
					`INSERT INTO credentials (node_id,edge_entry_id,link_id,chain_id,user_id,stats_key,uuid,password,internal,created_at) VALUES ($1,'e1',$2,0,$3,'k-c0-1','u-c0','p-c0',false,$4) RETURNING id`,
					n.ID, l.ID, u.ID, t0,
				).Scan(&credChainZero); err != nil {
					t.Fatal(err)
				}

				// internal = true 无论 edge_entry_id 是否为空都必须原封不动。
				if err := s.DB.QueryRowContext(ctx,
					`INSERT INTO credentials (node_id,edge_entry_id,link_id,chain_id,user_id,stats_key,uuid,password,internal,created_at) VALUES ($1,NULL,NULL,NULL,NULL,'k-int-null','u-in','p-in',true,$2) RETURNING id`,
					n.ID, t0,
				).Scan(&credInternalNull); err != nil {
					t.Fatal(err)
				}
				if err := s.DB.QueryRowContext(ctx,
					`INSERT INTO credentials (node_id,edge_entry_id,link_id,chain_id,user_id,stats_key,uuid,password,internal,created_at) VALUES ($1,'e1',NULL,NULL,NULL,'k-int-edge','u-ie','p-ie',true,$2) RETURNING id`,
					n.ID, t0,
				).Scan(&credInternalEdge); err != nil {
					t.Fatal(err)
				}

				entriesJSON := `[{"id":"e1","addr":" 1.1.1.1 ","label":"CF-1","enabled":true},{"id":"e2","addr":"1.0.0.1","label":"CF-2","enabled":true},{"id":"e3","addr":"104.16.0.1","label":"CF-3","enabled":false},{"id":"e4","addr":"1.1.1.1","label":"dup","enabled":true},{"id":"e5","addr":"  ","label":"blank","enabled":true}]`
				var poolID int
				if err := s.DB.QueryRowContext(ctx,
					`INSERT INTO edge_pools (name,entries,revision,position,created_at,updated_at) VALUES ('legacy-pool',$1,2,1,$2,$2) RETURNING id`,
					entriesJSON, t0,
				).Scan(&poolID); err != nil {
					t.Fatal(err)
				}

				// 连续跑两次 s.migrate 验证升级与幂等。
				for pass := 1; pass <= 2; pass++ {
					if err := s.migrate(ctx, ""); err != nil {
						t.Fatalf("migrate pass %d: %v", pass, err)
					}
				}

				// 1. 验证 rate_samples 合并与删列及 4 列唯一约束。
				for _, tc := range []struct {
					table, col string
				}{
					{"rate_samples", "edge_entry_id"},
					{"credentials", "edge_entry_id"},
					{"edge_pools", "entries"},
				} {
					exists, err := columnExists(ctx, s.DB, s.Driver, tc.table, tc.col)
					if err != nil {
						t.Fatal(err)
					}
					if exists {
						t.Fatalf("column %s.%s still exists after upgrade", tc.table, tc.col)
					}
				}
				if idxExists, err := indexExistsForTest(ctx, s, "credential_node_id_edge_entry_id"); err != nil || idxExists {
					t.Fatalf("legacy index credential_node_id_edge_entry_id still present: exists=%v err=%v", idxExists, err)
				}

				rsRows, err := s.Ent.RateSample.Query().Where(ratesample.UserIDEQ(u.ID), ratesample.NodeIDEQ(n.ID)).Order(ent.Asc(ratesample.FieldID)).All(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if len(rsRows) != 2 {
					t.Fatalf("expected 2 rate_samples after dedup, got %d", len(rsRows))
				}
				if rsRows[0].ID != rsKeepID || rsRows[0].ChainID != 0 || rsRows[0].Bytes != 600 || rsRows[0].Seconds != 45 {
					t.Fatalf("unexpected merged rate_sample: %+v (want id=%d bytes=600 seconds=45)", rsRows[0], rsKeepID)
				}
				if rsRows[1].ID != rsOtherID || rsRows[1].ChainID != ch.ID || rsRows[1].Bytes != 50 || rsRows[1].Seconds != 5 {
					t.Fatalf("unexpected non-conflicting rate_sample: %+v", rsRows[1])
				}
				if _, err := s.Ent.RateSample.Create().SetUserID(u.ID).SetNodeID(n.ID).SetChainID(0).SetAt(t0).Save(ctx); err == nil {
					t.Fatal("duplicate 4-col rate_sample unexpectedly succeeded")
				}
				if _, err := s.Ent.RateSample.Create().SetUserID(u.ID).SetNodeID(n.ID).SetChainID(ch.ID + 10).SetAt(t0).Save(ctx); err != nil {
					t.Fatalf("distinct chain_id rate_sample failed: %v", err)
				}

				// 2. 验证 credentials 去重、探测子行联动清理及 internal=true 保留。
				for _, keepID := range []int{credDirect, credDirectProbe, credEdgeOnlyKeep, credChainZero, credInternalNull, credInternalEdge} {
					if _, err := s.Ent.Credential.Get(ctx, keepID); err != nil {
						t.Fatalf("expected credential %d to be kept: %v", keepID, err)
					}
				}
				for _, dropID := range []int{credEdge1, credEdge2, credEdge1Probe, credEdgeOnlyDrop, credEdgeOnlyDropProbe} {
					if exists, err := s.Ent.Credential.Query().Where(credential.IDEQ(dropID)).Exist(ctx); err != nil || exists {
						t.Fatalf("expected credential %d to be deleted: exists=%v err=%v", dropID, exists, err)
					}
				}

				// 3. 验证 edge_pools.entries 回填 3 条候选，清空候选重跑不复活，且新建 Pool 成功。
				cands, err := s.Ent.EdgeCandidate.Query().Where(edgecandidate.PoolIDEQ(poolID)).Order(ent.Asc(edgecandidate.FieldPriority)).All(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if len(cands) != 3 {
					t.Fatalf("expected 3 backfilled edge_candidates, got %d", len(cands))
				}
				wantCands := []struct {
					addr, label string
					state       edgecandidate.State
					priority    int
				}{
					{"1.1.1.1", "CF-1", edgecandidate.StateActive, 0},
					{"1.0.0.1", "CF-2", edgecandidate.StateActive, 1},
					{"104.16.0.1", "CF-3", edgecandidate.StateProposed, 2},
				}
				seenCodes := map[string]bool{}
				for i, w := range wantCands {
					got := cands[i]
					if got.Addr != w.addr || got.Label != w.label || got.State != w.state || got.Source != "migration" || got.Priority != w.priority || !isLowerHex8(got.Code) || seenCodes[got.Code] {
						t.Fatalf("unexpected candidate[%d]: %+v", i, got)
					}
					seenCodes[got.Code] = true
				}

				if _, err := s.Ent.EdgeCandidate.Delete().Exec(ctx); err != nil {
					t.Fatal(err)
				}
				if err := s.migrate(ctx, ""); err != nil {
					t.Fatalf("remigrate after clearing candidates: %v", err)
				}
				if cnt, err := s.Ent.EdgeCandidate.Query().Where(edgecandidate.PoolIDEQ(poolID)).Count(ctx); err != nil || cnt != 0 {
					t.Fatalf("cleared candidates resurrected on remigrate: count=%d err=%v", cnt, err)
				}

				newPool, err := s.Ent.EdgePool.Create().SetName("upgraded-new-pool").Save(ctx)
				if err != nil {
					t.Fatalf("create new EdgePool after dropping entries column: %v", err)
				}
				if newPool.TopK != 3 || newPool.ExploreRatioPct != 10 || newPool.MinUsers != 3 || newPool.MinGoodputBps != 0 || !newPool.AutoPromote || !newPool.AutoQuarantine {
					t.Fatalf("unexpected EdgePool defaults: %+v", newPool)
				}

				var ver, stage, status string
				if err := s.DB.QueryRowContext(ctx, `SELECT version, stage, status FROM schema_migrations ORDER BY version DESC LIMIT 1`).Scan(&ver, &stage, &status); err != nil {
					t.Fatal(err)
				}
				if ver != SchemaVersion || stage != "complete" || status != "applied" {
					t.Fatalf("unexpected schema_migrations row: version=%s stage=%s status=%s", ver, stage, status)
				}
			})

			t.Run("reject_duplicate_exits_without_touching_schema_migrations", func(t *testing.T) {
				s := open(t)
				if s.Driver == DriverPostgres {
					lock := s.Lock.(pgLocker)
					lock.db.SetMaxOpenConns(1)
				}
				ctx := t.Context()

				g := s.Ent.Gate.Create().SetName("dup-exit-gate").SetPublicKey("pk-dup-exit-guard").SaveX(ctx)
				directExit := s.Ent.Exit.Create().SetGateID(g.ID).SetKind("freedom").SetTag("direct").SaveX(ctx)
				targetNode := s.Ent.Node.Create().SetGateID(g.ID).SetName("dup-exit-target").SetKernel("sing-box").SetProtocol("vless").SetPort(22002).SetExitID(directExit.ID).SaveX(ctx)

				if _, err := s.DB.ExecContext(ctx, `DROP INDEX IF EXISTS exits_node_global_unique`); err != nil {
					t.Fatal(err)
				}
				if _, err := s.DB.ExecContext(ctx, `DROP INDEX IF EXISTS exits_node_owner_unique`); err != nil {
					t.Fatal(err)
				}
				e1 := s.Ent.Exit.Create().SetKind("node").SetExitNodeID(targetNode.ID).SetTag("dup-g-1").SaveX(ctx)
				e2 := s.Ent.Exit.Create().SetKind("node").SetExitNodeID(targetNode.ID).SetTag("dup-g-2").SaveX(ctx)

				if _, err := s.DB.ExecContext(ctx, `DELETE FROM schema_migrations`); err != nil {
					t.Fatal(err)
				}
				if _, err := s.DB.ExecContext(ctx, `INSERT INTO schema_migrations(version,checksum,stage,status,updated_at) VALUES ('2026121401','v0145-checksum','complete','applied',1734134400000)`); err != nil {
					t.Fatal(err)
				}

				err := s.migrate(ctx, "")
				if err == nil {
					t.Fatal("expected s.migrate to reject duplicate kind='node' exits")
				}
				msg := err.Error()
				for _, sub := range []string{
					"duplicate kind='node' exits",
					"exit_id=" + strconv.Itoa(e1.ID),
					"exit_id=" + strconv.Itoa(e2.ID),
				} {
					if !strings.Contains(msg, sub) {
						t.Fatalf("expected error %q to contain %q", msg, sub)
					}
				}

				var count int
				if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations`).Scan(&count); err != nil {
					t.Fatal(err)
				}
				if count != 1 {
					t.Fatalf("expected schema_migrations to keep 1 row, got %d", count)
				}
				var ver, checksum, stage, status string
				if err := s.DB.QueryRowContext(ctx, `SELECT version, checksum, stage, status FROM schema_migrations`).Scan(&ver, &checksum, &stage, &status); err != nil {
					t.Fatal(err)
				}
				if ver != "2026121401" || checksum != "v0145-checksum" || stage != "complete" || status != "applied" {
					t.Fatalf("schema_migrations mutated on pre-check rejection: version=%s checksum=%s stage=%s status=%s", ver, checksum, stage, status)
				}
			})
		})
	}
}

func TestMigrationFastPathAndGuards(t *testing.T) {
	ctx := t.Context()

	t.Run("sqlite_reopen_fastpath_initializes_kv", func(t *testing.T) {
		dbPath := filepath.Join(t.TempDir(), "fastpath.db")
		cfg := Config{Driver: DriverSQLite, SQLitePath: dbPath}
		s1, err := Open(ctx, cfg)
		if err != nil {
			t.Fatal(err)
		}
		if err := s1.KV.Set(ctx, "fastpath-probe", "ok", 0); err != nil {
			t.Fatal(err)
		}
		var firstUpdatedAt int64
		if err := s1.DB.QueryRowContext(ctx, `SELECT updated_at FROM schema_migrations WHERE version=$1`, SchemaVersion).Scan(&firstUpdatedAt); err != nil {
			t.Fatal(err)
		}
		if err := s1.Close(); err != nil {
			t.Fatal(err)
		}

		// 再次 Open 应命中已完成快路径（updated_at 不变）且正确装配 SQLite KV。
		s2, err := Open(ctx, cfg)
		if err != nil {
			t.Fatal(err)
		}
		defer s2.Close()

		var secondUpdatedAt int64
		if err := s2.DB.QueryRowContext(ctx, `SELECT updated_at FROM schema_migrations WHERE version=$1`, SchemaVersion).Scan(&secondUpdatedAt); err != nil {
			t.Fatal(err)
		}
		if secondUpdatedAt != firstUpdatedAt {
			t.Fatalf("expected fast path to skip rewriting schema_migrations (updated_at %d -> %d)", firstUpdatedAt, secondUpdatedAt)
		}
		val, ok, err := s2.KV.Get(ctx, "fastpath-probe")
		if err != nil || !ok || val != "ok" {
			t.Fatalf("reopened fast-path KV get = (%q, %v, %v)", val, ok, err)
		}
	})

	for name, open := range backendsEmpty(t) {
		t.Run(name, func(t *testing.T) {
			s := open(t)
			if s.Driver == DriverPostgres {
				lock := s.Lock.(pgLocker)
				lock.db.SetMaxOpenConns(1)
			}

			var firstUpdatedAt int64
			if err := s.DB.QueryRowContext(ctx, `SELECT updated_at FROM schema_migrations WHERE version=$1`, SchemaVersion).Scan(&firstUpdatedAt); err != nil {
				t.Fatal(err)
			}
			// 同版本 complete/applied 二次迁移直接走快路径，不改写 schema_migrations。
			if err := s.migrate(ctx, ""); err != nil {
				t.Fatal(err)
			}
			var secondUpdatedAt int64
			if err := s.DB.QueryRowContext(ctx, `SELECT updated_at FROM schema_migrations WHERE version=$1`, SchemaVersion).Scan(&secondUpdatedAt); err != nil {
				t.Fatal(err)
			}
			if secondUpdatedAt != firstUpdatedAt {
				t.Fatalf("fast path unexpectedly rewrote schema_migrations: %d -> %d", firstUpdatedAt, secondUpdatedAt)
			}

			// 同版本 status='running' 不得命中快路径，必须完整跑通并恢复为 applied。
			if _, err := s.DB.ExecContext(ctx, `UPDATE schema_migrations SET stage='workers',status='running',updated_at=0 WHERE version=$1`, SchemaVersion); err != nil {
				t.Fatal(err)
			}
			if err := s.migrate(ctx, ""); err != nil {
				t.Fatal(err)
			}
			var stage, status string
			var recoveredAt int64
			if err := s.DB.QueryRowContext(ctx, `SELECT stage, status, updated_at FROM schema_migrations WHERE version=$1`, SchemaVersion).Scan(&stage, &status, &recoveredAt); err != nil {
				t.Fatal(err)
			}
			if stage != "complete" || status != "applied" || recoveredAt <= 0 {
				t.Fatalf("running stage did not recover via full migration: stage=%s status=%s updated_at=%d", stage, status, recoveredAt)
			}

			// 即使 schema_migrations 为 complete/applied，快路径前仍须执行 checkExitConstraints。
			g := s.Ent.Gate.Create().SetName("fp-dup-gate").SetPublicKey("pk-fp-dup").SaveX(ctx)
			directExit := s.Ent.Exit.Create().SetGateID(g.ID).SetKind("freedom").SetTag("direct").SaveX(ctx)
			targetNode := s.Ent.Node.Create().SetGateID(g.ID).SetName("fp-target").SetKernel("sing-box").SetProtocol("vless").SetPort(22019).SetExitID(directExit.ID).SaveX(ctx)
			if _, err := s.DB.ExecContext(ctx, `DROP INDEX IF EXISTS exits_node_global_unique`); err != nil {
				t.Fatal(err)
			}
			if _, err := s.DB.ExecContext(ctx, `DROP INDEX IF EXISTS exits_node_owner_unique`); err != nil {
				t.Fatal(err)
			}
			s.Ent.Exit.Create().SetKind("node").SetExitNodeID(targetNode.ID).SetTag("fp-dup-1").SaveX(ctx)
			s.Ent.Exit.Create().SetKind("node").SetExitNodeID(targetNode.ID).SetTag("fp-dup-2").SaveX(ctx)
			err := s.migrate(ctx, "")
			if err == nil || !strings.Contains(err.Error(), "duplicate kind='node' exits") {
				t.Fatalf("expected fast-path pre-check to reject duplicate exits, got %v", err)
			}

			// 同版本校验和不匹配必须拒绝。
			if _, err := s.DB.ExecContext(ctx, `UPDATE schema_migrations SET checksum='stale-checksum' WHERE version=$1`, SchemaVersion); err != nil {
				t.Fatal(err)
			}
			if err := s.migrate(ctx, ""); err == nil || !strings.Contains(err.Error(), "incompatible with this binary") {
				t.Fatalf("expected checksum mismatch error, got %v", err)
			}
		})
	}
}
