package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// 变更类型：契约型数据迁移（删除 sub_grants 表，将其推算的节点授权一次性并入 resources.kind='catalog-grants'；
// 删除订阅组匿名分享列 sub_profiles.share_token / share_expires_at 及其索引；去掉公开页数据里的订阅卡片 cards 键）。
// 权威来源：迁移前 sub_grants 与 sub_profiles；迁移后唯一权威为 resources(kind='catalog-grants', key=<uid>).data.refs。
// 查询方式：按 kind='catalog-grants' 与 key=<uid> 唯一索引读写，无新增索引；删除 subprofile_share_token 索引。
// 保留期限：一次性迁移，sub_grants 迁移完成后即 DROP TABLE；分享列与卡片随 D3 删除，不保留；catalog-grants 随用户生命周期保留。
// 旧数据：Ent 已删除 SubGrant 表与分享字段定义，只能用原生 SQL 读旧表、删旧列；Atlas 默认不删列与索引，故在这里删。
// 表、列或键不存在时跳过（幂等）。公开页按严格解码读取，留着 cards 键会让旧页面打不开。
// 关联决策：A2-G 授权单一写入点与移除旧订阅组链接；D3 订阅组匿名分享随订阅组链接一起删除。

const (
	subGrantCatalogSourceKind = "catalog-source-node"
	subGrantCatalogGrantKind  = "catalog-grants"
	publicPageKind            = "public-page"
)

type legacySubProfileRow struct {
	id         int
	enabled    bool
	expiresAt  *time.Time
	allSources bool
	sourceIDs  []int
	nodeIDs    []int
	members    []legacyProfileMember
	hasMembers bool
}

type legacyProfileMember struct {
	Kind string `json:"kind"`
	ID   int    `json:"id"`
}

// migrateSubGrantsToCatalogGrants 在 Atlas 改表前将旧 sub_grants 按 legacyCatalogGrants 规则
// 推算出的 refs 并集写入 catalog-grants，随后 DROP TABLE sub_grants；同一事务里删除订阅组分享列与公开页卡片。
// PostgreSQL 仅在 current_schema() 内操作。
func migrateSubGrantsToCatalogGrants(ctx context.Context, db *sql.DB, driver string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if driver == DriverPostgres {
		if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(7195202411)"); err != nil {
			return err
		}
	}

	hasGrants, err := tableExists(ctx, tx, driver, "sub_grants")
	if err != nil {
		return err
	}
	if hasGrants {
		hasProfiles, err := tableExists(ctx, tx, driver, "sub_profiles")
		if err != nil {
			return err
		}
		hasResources, err := tableExists(ctx, tx, driver, "resources")
		if err != nil {
			return err
		}
		if hasProfiles && hasResources {
			if err = backfillCatalogGrantsFromSubGrants(ctx, tx, driver); err != nil {
				return err
			}
		}
		if _, err = tx.ExecContext(ctx, "DROP TABLE sub_grants"); err != nil {
			return fmt.Errorf("drop sub_grants: %w", err)
		}
	}
	if err = dropSubProfileShare(ctx, tx, driver); err != nil {
		return err
	}
	if err = dropPublicPageCards(ctx, tx, driver); err != nil {
		return err
	}
	return tx.Commit()
}

// dropSubProfileShare 删除订阅组匿名分享的索引与列；SQLite 删除带索引的列会失败，先删索引。
func dropSubProfileShare(ctx context.Context, tx *sql.Tx, driver string) error {
	hasProfiles, err := tableExists(ctx, tx, driver, "sub_profiles")
	if err != nil || !hasProfiles {
		return err
	}
	if _, err = tx.ExecContext(ctx, "DROP INDEX IF EXISTS subprofile_share_token"); err != nil {
		return fmt.Errorf("drop subprofile_share_token: %w", err)
	}
	for _, column := range []string{"share_token", "share_expires_at"} {
		has, err := columnExists(ctx, tx, driver, "sub_profiles", column)
		if err != nil {
			return err
		}
		if !has {
			continue
		}
		if _, err = tx.ExecContext(ctx, "ALTER TABLE sub_profiles DROP COLUMN "+column); err != nil {
			return fmt.Errorf("drop sub_profiles.%s: %w", column, err)
		}
	}
	return nil
}

// dropPublicPageCards 去掉公开页数据里的 cards 键（含值为 null 的键）；页面其余内容与留言板不变。
func dropPublicPageCards(ctx context.Context, tx *sql.Tx, driver string) error {
	hasResources, err := tableExists(ctx, tx, driver, "resources")
	if err != nil || !hasResources {
		return err
	}
	query := `UPDATE resources SET data = json_remove(data, '$.cards') WHERE kind = ? AND json_type(data, '$.cards') IS NOT NULL`
	if driver == DriverPostgres {
		query = `UPDATE resources SET data = data - 'cards' WHERE kind = $1 AND jsonb_exists(data, 'cards')`
	}
	if _, err = tx.ExecContext(ctx, query, publicPageKind); err != nil {
		return fmt.Errorf("drop public page cards: %w", err)
	}
	return nil
}

func backfillCatalogGrantsFromSubGrants(ctx context.Context, tx *sql.Tx, driver string) error {
	// 1. 读取全部 sub_grants (user_id -> profile_ids)
	userProfiles := map[int][]int{}
	grantRows, err := tx.QueryContext(ctx, "SELECT profile_id, user_id FROM sub_grants ORDER BY user_id, profile_id")
	if err != nil {
		return fmt.Errorf("read sub_grants: %w", err)
	}
	for grantRows.Next() {
		var pid, uid int
		if scanErr := grantRows.Scan(&pid, &uid); scanErr != nil {
			grantRows.Close()
			return fmt.Errorf("scan sub_grants: %w", scanErr)
		}
		if uid > 0 && pid > 0 {
			userProfiles[uid] = append(userProfiles[uid], pid)
		}
	}
	if err = grantRows.Err(); err != nil {
		grantRows.Close()
		return err
	}
	grantRows.Close()
	if len(userProfiles) == 0 {
		return nil
	}

	// 2. 读取 sub_profiles
	hasMembersCol, err := columnExists(ctx, tx, driver, "sub_profiles", "members")
	if err != nil {
		return err
	}
	hasSourceIDsCol, err := columnExists(ctx, tx, driver, "sub_profiles", "source_ids")
	if err != nil {
		return err
	}
	hasNodeIDsCol, err := columnExists(ctx, tx, driver, "sub_profiles", "node_ids")
	if err != nil {
		return err
	}
	profileCols := []string{"id", "enabled", "expires_at", "all_sources"}
	if hasSourceIDsCol {
		profileCols = append(profileCols, "source_ids")
	}
	if hasNodeIDsCol {
		profileCols = append(profileCols, "node_ids")
	}
	if hasMembersCol {
		profileCols = append(profileCols, "members")
	}
	profiles := map[int]*legacySubProfileRow{}
	pRows, err := tx.QueryContext(ctx, "SELECT "+strings.Join(profileCols, ", ")+" FROM sub_profiles")
	if err != nil {
		return fmt.Errorf("read sub_profiles: %w", err)
	}
	for pRows.Next() {
		var p legacySubProfileRow
		var expRaw any
		var srcRaw, nodeRaw, memRaw any
		targets := []any{&p.id, &p.enabled, &expRaw, &p.allSources}
		if hasSourceIDsCol {
			targets = append(targets, &srcRaw)
		}
		if hasNodeIDsCol {
			targets = append(targets, &nodeRaw)
		}
		if hasMembersCol {
			targets = append(targets, &memRaw)
		}
		if scanErr := pRows.Scan(targets...); scanErr != nil {
			pRows.Close()
			return fmt.Errorf("scan sub_profiles: %w", scanErr)
		}
		if t, ok := parseLegacyTime(expRaw); ok {
			p.expiresAt = &t
		}
		if hasSourceIDsCol {
			if err = decodeLegacyJSON(srcRaw, &p.sourceIDs); err != nil {
				pRows.Close()
				return fmt.Errorf("decode sub_profiles.source_ids (id=%d): %w", p.id, err)
			}
		}
		if hasNodeIDsCol {
			if err = decodeLegacyJSON(nodeRaw, &p.nodeIDs); err != nil {
				pRows.Close()
				return fmt.Errorf("decode sub_profiles.node_ids (id=%d): %w", p.id, err)
			}
		}
		if hasMembersCol && memRaw != nil {
			if text, ok := rawJSONBytes(memRaw); ok && len(text) > 0 && string(text) != "null" {
				if err = json.Unmarshal(text, &p.members); err != nil {
					pRows.Close()
					return fmt.Errorf("decode sub_profiles.members (id=%d): %w", p.id, err)
				}
				p.hasMembers = true
			}
		}
		profiles[p.id] = &p
	}
	if err = pRows.Err(); err != nil {
		pRows.Close()
		return err
	}
	pRows.Close()

	// 3. 读取 catalog-source-node 资源 (id, owner_id)
	type catalogSrc struct {
		id      int
		ownerID int
	}
	var catalogSources []catalogSrc
	srcQuery := "SELECT id, owner_id FROM resources WHERE kind = " + sqlPlaceholder(driver, 1)
	srcRows, err := tx.QueryContext(ctx, srcQuery, subGrantCatalogSourceKind)
	if err != nil {
		return fmt.Errorf("read catalog sources: %w", err)
	}
	for srcRows.Next() {
		var cs catalogSrc
		if scanErr := srcRows.Scan(&cs.id, &cs.ownerID); scanErr != nil {
			srcRows.Close()
			return fmt.Errorf("scan catalog sources: %w", scanErr)
		}
		catalogSources = append(catalogSources, cs)
	}
	if err = srcRows.Err(); err != nil {
		srcRows.Close()
		return err
	}
	srcRows.Close()

	// 4. 仅在有可达 profile 启用 all_sources 时读取 sub_nodes
	var allSubNodeIDs []int
	loadedSubNodes := false
	hasSubNodes, err := tableExists(ctx, tx, driver, "sub_nodes")
	if err != nil {
		return err
	}
	loadSubNodes := func() ([]int, error) {
		if loadedSubNodes || !hasSubNodes {
			return allSubNodeIDs, nil
		}
		loadedSubNodes = true
		nRows, qErr := tx.QueryContext(ctx, "SELECT id FROM sub_nodes")
		if qErr != nil {
			return nil, fmt.Errorf("read sub_nodes: %w", qErr)
		}
		defer nRows.Close()
		for nRows.Next() {
			var id int
			if sErr := nRows.Scan(&id); sErr != nil {
				return nil, fmt.Errorf("scan sub_nodes: %w", sErr)
			}
			if id > 0 {
				allSubNodeIDs = append(allSubNodeIDs, id)
			}
		}
		return allSubNodeIDs, nRows.Err()
	}

	now := time.Now()
	uids := make([]int, 0, len(userProfiles))
	for uid := range userProfiles {
		uids = append(uids, uid)
	}
	sort.Ints(uids)

	for _, uid := range uids {
		sources, manuals, visited := map[int]bool{}, map[int]bool{}, map[int]bool{}
		all := false
		var visit func(id int)
		visit = func(id int) {
			if visited[id] {
				return
			}
			visited[id] = true
			p := profiles[id]
			if p == nil || !p.enabled || (p.expiresAt != nil && !now.Before(*p.expiresAt)) {
				return
			}
			all = all || p.allSources
			members := p.members
			if !p.hasMembers {
				members = make([]legacyProfileMember, 0, len(p.nodeIDs)+len(p.sourceIDs))
				for _, nid := range p.nodeIDs {
					members = append(members, legacyProfileMember{Kind: "node", ID: nid})
				}
				for _, sid := range p.sourceIDs {
					members = append(members, legacyProfileMember{Kind: "source", ID: sid})
				}
			}
			for _, m := range members {
				switch m.Kind {
				case "source":
					sources[m.ID] = true
				case "node":
					manuals[m.ID] = true
				case "profile":
					visit(m.ID)
				}
			}
		}
		for _, pid := range userProfiles[uid] {
			visit(pid)
		}
		refSet := map[string]bool{}
		for _, cs := range catalogSources {
			if all || sources[cs.ownerID] {
				refSet["source:"+strconv.Itoa(cs.id)] = true
			}
		}
		if all {
			nodeIDs, lErr := loadSubNodes()
			if lErr != nil {
				return lErr
			}
			for _, nid := range nodeIDs {
				manuals[nid] = true
			}
		}
		for nid := range manuals {
			refSet["manual:"+strconv.Itoa(nid)] = true
		}
		if len(refSet) == 0 {
			continue
		}
		if err = mergeCatalogGrantRefsTx(ctx, tx, driver, uid, refSet, now); err != nil {
			return fmt.Errorf("merge catalog grants for user %d: %w", uid, err)
		}
	}
	return nil
}

func mergeCatalogGrantRefsTx(ctx context.Context, tx *sql.Tx, driver string, uid int, added map[string]bool, now time.Time) error {
	key := strconv.Itoa(uid)
	var existingID int64
	var rawData any
	selQuery := "SELECT id, data FROM resources WHERE kind = " + sqlPlaceholder(driver, 1) + " AND key = " + sqlPlaceholder(driver, 2)
	err := tx.QueryRowContext(ctx, selQuery, subGrantCatalogGrantKind, key).Scan(&existingID, &rawData)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	if err == sql.ErrNoRows {
		refs := sortedKeys(added)
		payload, mErr := json.Marshal(map[string]any{"refs": refs})
		if mErr != nil {
			return mErr
		}
		insQuery := "INSERT INTO resources (kind, key, owner_id, data, created_at) VALUES (" + sqlPlaceholders(driver, 1, 5) + ")"
		var createdVal any = now.UTC()
		if driver != DriverPostgres {
			createdVal = now.UTC().Format(time.RFC3339Nano)
		}
		_, err = tx.ExecContext(ctx, insQuery, subGrantCatalogGrantKind, key, uid, string(payload), createdVal)
		return err
	}

	doc := map[string]any{}
	if b, ok := rawJSONBytes(rawData); ok && len(b) > 0 && string(b) != "null" {
		if uErr := json.Unmarshal(b, &doc); uErr != nil {
			return uErr
		}
	}
	merged := map[string]bool{}
	if rawRefs, ok := doc["refs"]; ok && rawRefs != nil {
		rb, mErr := json.Marshal(rawRefs)
		if mErr != nil {
			return mErr
		}
		var existingRefs []string
		if uErr := json.Unmarshal(rb, &existingRefs); uErr != nil {
			return uErr
		}
		for _, r := range existingRefs {
			if r != "" {
				merged[r] = true
			}
		}
	}
	changed := false
	for r := range added {
		if r != "" && !merged[r] {
			merged[r] = true
			changed = true
		}
	}
	if !changed {
		return nil
	}
	doc["refs"] = sortedKeys(merged)
	payload, mErr := json.Marshal(doc)
	if mErr != nil {
		return mErr
	}
	updQuery := "UPDATE resources SET data = " + sqlPlaceholder(driver, 1) + " WHERE id = " + sqlPlaceholder(driver, 2)
	_, err = tx.ExecContext(ctx, updQuery, string(payload), existingID)
	return err
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func rawJSONBytes(v any) ([]byte, bool) {
	switch x := v.(type) {
	case nil:
		return nil, false
	case []byte:
		return x, true
	case string:
		return []byte(x), true
	default:
		return nil, false
	}
}

func decodeLegacyJSON(v any, dst any) error {
	b, ok := rawJSONBytes(v)
	if !ok || len(b) == 0 || string(b) == "null" {
		return nil
	}
	return json.Unmarshal(b, dst)
}

func parseLegacyTime(v any) (time.Time, bool) {
	switch x := v.(type) {
	case nil:
		return time.Time{}, false
	case time.Time:
		return x, true
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return time.Time{}, false
		}
		for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05.999999999-07:00", "2006-01-02 15:04:05-07:00", "2006-01-02 15:04:05.999999999", "2006-01-02 15:04:05"} {
			if t, err := time.Parse(layout, s); err == nil {
				return t, true
			}
		}
		return time.Time{}, false
	case []byte:
		return parseLegacyTime(string(x))
	default:
		return time.Time{}, false
	}
}
