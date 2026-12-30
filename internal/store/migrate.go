package store

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	atlas "ariga.io/atlas/sql/schema"
	entschema "entgo.io/ent/dialect/sql/schema"

	"github.com/shusfun/weir/internal/lockfile"
)

// Atlas remains responsible for schema planning and application. This metadata
// joins its startup entry with the existing data backfill and raw schemas;
// it is not a downgrade authorization or a replacement SQL migration engine.
const SchemaVersion = "2026123001"

//go:embed ent/migrate/schema.go raw_user_quota.go raw_subscription_cache.go raw_worker_schema.go exit_binding_migration.go uot_migration.go raw_exit_constraints.go raw_edge_link_tag.go raw_edge_upgrade.go raw_edge_salt.go raw_release_query_cleanup.go raw_subgrant_migration.go raw_selector_exit_ids_migration.go
var schemaInputs embed.FS

func schemaChecksum() string {
	h := sha256.New()
	for _, path := range []string{"ent/migrate/schema.go", "raw_user_quota.go", "raw_subscription_cache.go", "raw_worker_schema.go", "exit_binding_migration.go", "uot_migration.go", "raw_exit_constraints.go", "raw_edge_link_tag.go", "raw_edge_upgrade.go", "raw_edge_salt.go", "raw_release_query_cleanup.go", "raw_subgrant_migration.go", "raw_selector_exit_ids_migration.go"} {
		b, _ := schemaInputs.ReadFile(path)
		h.Write([]byte(path))
		h.Write([]byte(strings.ReplaceAll(string(b), "\r\n", "\n")))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// entAtlasMu 串行化同一进程内的 ent Atlas 迁移：Atlas 会就地改写 migrate 包的包级表定义，
// 库级的 schema-migration 锁只隔离同一个库，挡不住多个 Store 同时迁移不同的库。
var entAtlasMu sync.Mutex

func (s *Store) migrate(ctx context.Context, sqlitePath string) error {
	if sqlitePath != "" {
		release, err := lockfile.TryAcquire(sqlitePath + ".migration.lock")
		if err != nil {
			return fmt.Errorf("schema migration lock: %w", err)
		}
		defer release()
	}
	return s.Lock.Do(ctx, "schema-migration", func(ctx context.Context) error {
		version, checksum, stage, status, err := s.appliedSchema(ctx)
		if err != nil {
			return err
		}
		if version > SchemaVersion || version == SchemaVersion && checksum != schemaChecksum() {
			return errors.New("database migration version or checksum is incompatible with this binary")
		}
		// 必须在写入 schema_migrations 或执行任何 DDL 前阻断重复 kind='node' exits，避免拒绝启动后污染版本记录锁死回滚。
		if err = s.checkExitConstraints(ctx); err != nil {
			return fmt.Errorf("check exit-constraints: %w", err)
		}
		if version == SchemaVersion && checksum == schemaChecksum() && stage == "complete" && status == "applied" {
			if s.Driver == DriverSQLite && s.KV == nil {
				kv, err := newSQLiteKV(ctx, s.Ent, s.DB)
				if err != nil {
					return fmt.Errorf("migrate kv: %w", err)
				}
				s.KV = kv
			}
			return nil
		}
		options := []entschema.MigrateOption{entschema.WithDiffHook(keepWorkerIdemConstraint), entschema.WithDiffHook(keepRawPartialIndexes)}
		if s.Driver == DriverSQLite {
			options = append(options,
				entschema.WithDiffHook(ignoreSQLitePrimaryKeyNull),
				entschema.WithDiffHook(keepSQLiteLegacyEdgePoolEntries),
				entschema.WithDiffHook(keepSQLiteLegacyEdgePoolMinUsers),
			)
		}
		stages := []struct {
			name string
			run  func(context.Context) error
		}{
			{"user-allowance", func(ctx context.Context) error { return migrateUserQuota(ctx, s.DB, s.Driver) }},
			{"subgrant-to-catalog", func(ctx context.Context) error { return migrateSubGrantsToCatalogGrants(ctx, s.DB, s.Driver) }},
			{"rate-sample-dedup", s.migrateRateSampleDedup},
			{"credential-edge-dedup", s.migrateLegacyEdgeCredentials},
			{"edge-candidate-port-index", s.migrateEdgeCandidatePortIndex},
			{"ent-atlas", func(ctx context.Context) error {
				entAtlasMu.Lock()
				defer entAtlasMu.Unlock()
				return s.Ent.Schema.Create(ctx, options...)
			}},
			{"selector-exit-ids", func(ctx context.Context) error { return migrateSelectorExitIDs(ctx, s.DB, s.Driver) }},
			{"kv", func(ctx context.Context) error {
				if s.Driver != DriverSQLite {
					return nil
				}
				kv, err := newSQLiteKV(ctx, s.Ent, s.DB)
				if err == nil {
					s.KV = kv
				}
				return err
			}},
			{"workers", func(ctx context.Context) error { return migrateWorkerTables(ctx, s.DB, s.Driver) }},
			{"release-query-cleanup", s.migrateCleanupReleaseQueryTasks},
			{"subscription-cache", s.migrateSubscriptionCache},
			{"exit-bindings", s.migrateExitBindings},
			{"uot-endpoints", s.migrateUoTEndpoints},
			{"exit-constraints", s.migrateExitConstraints},
			{"edge-link-tag", s.migrateEdgeLinkTags},
			{"edge-legacy-cleanup", s.migrateLegacyEdgePoolEntriesAndDropCols},
			{"edge-v0148-upgrade", s.migrateEdgeV0148Upgrade},
		}
		for _, stage := range stages {
			if err = s.recordSchemaStage(ctx, stage.name, "running"); err != nil {
				return err
			}
			if err = stage.run(ctx); err != nil {
				cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
				recordErr := s.recordSchemaStage(cleanup, stage.name, "failed")
				cancel()
				return errors.Join(fmt.Errorf("migrate %s: %w", stage.name, err), recordErr)
			}
		}
		return s.recordSchemaStage(ctx, "complete", "applied")
	})
}

func keepWorkerIdemConstraint(next entschema.Differ) entschema.Differ {
	return entschema.DiffFunc(func(current, desired *atlas.Schema) ([]atlas.Change, error) {
		changes, err := next.Diff(current, desired)
		table, ok := current.Table("worker_tasks")
		if err != nil || !ok {
			return changes, err
		}
		equivalent := func(index *atlas.Index) bool {
			return index.Unique && len(index.Parts) == 1 && index.Parts[0].C != nil && index.Parts[0].C.Name == "idem"
		}
		var existing map[string]bool
		for _, index := range table.Indexes {
			if equivalent(index) && (index.Name == "worker_tasks_idem_key" || index.Name == "sqlite_autoindex_worker_tasks_2") {
				if existing == nil {
					existing = make(map[string]bool)
				}
				existing[index.Name] = true
			}
		}
		if len(existing) == 0 {
			return changes, nil
		}
		kept := changes[:0]
		for _, change := range changes {
			if modify, ok := change.(*atlas.ModifyTable); ok && modify.T.Name == table.Name {
				inner := modify.Changes[:0]
				for _, item := range modify.Changes {
					switch index := item.(type) {
					case *atlas.AddIndex:
						if equivalent(index.I) {
							continue
						}
					case *atlas.DropIndex:
						if existing[index.I.Name] {
							continue
						}
					}
					inner = append(inner, item)
				}
				modify.Changes = inner
				if len(inner) == 0 {
					continue
				}
			}
			kept = append(kept, change)
		}
		return kept, nil
	})
}

// ignoreSQLitePrimaryKeyNull 丢弃 SQLite 主键列「可空 → 非空」的差异。SQLite 允许非整数主键列为 NULL，
// 早期手写 DDL 建的 TEXT / BIGINT 主键因此被 Atlas 读成可空；Atlas 要修正它只能重建整张表。
// 主键列实际上从未写入 NULL，这个差异不需要迁移。Ent 自己建的主键都带 NOT NULL，不受影响。
func ignoreSQLitePrimaryKeyNull(next entschema.Differ) entschema.Differ {
	return entschema.DiffFunc(func(current, desired *atlas.Schema) ([]atlas.Change, error) {
		changes, err := next.Diff(current, desired)
		if err != nil {
			return nil, err
		}
		kept := changes[:0]
		for _, change := range changes {
			if modify, ok := change.(*atlas.ModifyTable); ok {
				inner := modify.Changes[:0]
				for _, c := range modify.Changes {
					if column, ok := c.(*atlas.ModifyColumn); ok && column.Change == atlas.ChangeNull && primaryKeyColumn(current, modify.T.Name, column.From.Name) {
						continue
					}
					inner = append(inner, c)
				}
				modify.Changes = inner
				if len(inner) == 0 {
					continue
				}
			}
			kept = append(kept, change)
		}
		return kept, nil
	})
}

func keepRawPartialIndexes(next entschema.Differ) entschema.Differ {
	protected := map[string]bool{
		"exits_node_global_unique":   true,
		"exits_node_owner_unique":    true,
		"links_edge_link_tag_unique": true,
		"worker_tasks_projection":    true,
	}
	return entschema.DiffFunc(func(current, desired *atlas.Schema) ([]atlas.Change, error) {
		changes, err := next.Diff(current, desired)
		if err != nil {
			return nil, err
		}
		kept := changes[:0]
		for _, change := range changes {
			if modify, ok := change.(*atlas.ModifyTable); ok {
				inner := modify.Changes[:0]
				for _, item := range modify.Changes {
					switch idx := item.(type) {
					case *atlas.DropIndex:
						if protected[idx.I.Name] {
							continue
						}
					case *atlas.ModifyIndex:
						if (idx.To != nil && protected[idx.To.Name]) || (idx.From != nil && protected[idx.From.Name]) {
							continue
						}
					}
					inner = append(inner, item)
				}
				modify.Changes = inner
				if len(inner) == 0 {
					continue
				}
			}
			kept = append(kept, change)
		}
		return kept, nil
	})
}

func primaryKeyColumn(s *atlas.Schema, table, column string) bool {
	t, ok := s.Table(table)
	if !ok || t.PrimaryKey == nil {
		return false
	}
	for _, part := range t.PrimaryKey.Parts {
		if part.C != nil && part.C.Name == column {
			return true
		}
	}
	return false
}

// keepSQLiteLegacyEdgePoolEntries 防止 SQLite 在 ent-atlas 阶段因新增带默认值的列触发表重建时
// 提前丢弃 edge_pools.entries 列，确保后续 edge-legacy-cleanup 阶段能完整回填 edge_candidates
// 并统一执行 DROP COLUMN entries（崩溃重启亦可恢复）。
func keepSQLiteLegacyEdgePoolEntries(next entschema.Differ) entschema.Differ {
	return keepSQLiteLegacyEdgePoolColumn(next, "entries")
}

// keepSQLiteLegacyEdgePoolMinUsers 防止 SQLite 在 ent-atlas 阶段因新增带默认值的列触发表重建时
// 提前丢弃 edge_pools.shadow_min_users 列，确保后续 edge-v0148-upgrade 阶段能无损复制合法值至 min_users。
func keepSQLiteLegacyEdgePoolMinUsers(next entschema.Differ) entschema.Differ {
	return keepSQLiteLegacyEdgePoolColumn(next, "shadow_min_users")
}

func keepSQLiteLegacyEdgePoolColumn(next entschema.Differ, colName string) entschema.Differ {
	return entschema.DiffFunc(func(current, desired *atlas.Schema) ([]atlas.Change, error) {
		if curT, ok := current.Table("edge_pools"); ok {
			if curCol, ok := curT.Column(colName); ok {
				if desT, ok := desired.Table("edge_pools"); ok {
					if _, has := desT.Column(colName); !has {
						colCopy := *curCol
						colCopy.Indexes = nil
						colCopy.ForeignKeys = nil
						desT.AddColumns(&colCopy)
					}
				}
			}
		}
		return next.Diff(current, desired)
	})
}
