package store

import (
	"context"
	"fmt"
	"time"
)

// 本文件在 SQLite / PostgreSQL 上原子合并 ClientGeoMinute 分钟聚合行：
// Ent 的 OnConflict 无法跨方言表达 “clients_max 取 MAX(旧, 新)、last_seen_at 取较新值、
// up/down/errors/low_goodput 累加、非空元数据按需补全”，因此按仓库约定以 raw SQL 封装。

// ClientGeoMinuteRow 描述一条待合并写入 client_geo_minutes 表的聚合增量。
type ClientGeoMinuteRow struct {
	GateID      int
	NodeID      int
	Source      string
	Via         string
	StatsKey    string
	LinkTag     string
	GeoKey      string
	Country     string
	Subdivision string
	City        string
	CityName    string
	Lat         *float64
	Lon         *float64
	ASN         int64
	Org         string
	Province    string
	Carrier     string
	Colo        string
	BucketAt    time.Time
	ClientsMax  int64
	BytesKnown  bool
	Up          int64
	Down        int64
	Errors      int64
	LowGoodput  int64
	LastSeenAt  time.Time
}

// UpsertClientGeoMinutes 在单事务内批量合并写入 client_geo_minutes。
// clients_max 严格取 MAX 绝不 SUM；up/down/errors/low_goodput 累加；last_seen_at 取较新。
func (s *Store) UpsertClientGeoMinutes(ctx context.Context, rows []ClientGeoMinuteRow) error {
	if len(rows) == 0 {
		return nil
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin client_geo_minutes tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	clientsExpr := `MAX(client_geo_minutes.clients_max, excluded.clients_max)`
	lastSeenExpr := `CASE WHEN excluded.last_seen_at > client_geo_minutes.last_seen_at THEN excluded.last_seen_at ELSE client_geo_minutes.last_seen_at END`
	if s.Driver == DriverPostgres {
		clientsExpr = `GREATEST(client_geo_minutes.clients_max, excluded.clients_max)`
		lastSeenExpr = `GREATEST(client_geo_minutes.last_seen_at, excluded.last_seen_at)`
	}

	query := `INSERT INTO client_geo_minutes (
		gate_id, node_id, source, via, stats_key, link_tag, geo_key,
		country, subdivision, city, city_name, lat, lon, asn, org, province, carrier, colo,
		bucket_at, clients_max, bytes_known, up, down, errors, low_goodput, last_seen_at
	) VALUES (` + sqlPlaceholders(s.Driver, 1, 26) + `)
	ON CONFLICT (gate_id, node_id, source, via, stats_key, link_tag, geo_key, colo, bucket_at) DO UPDATE SET
		country = CASE WHEN excluded.country <> '' THEN excluded.country ELSE client_geo_minutes.country END,
		subdivision = CASE WHEN excluded.subdivision <> '' THEN excluded.subdivision ELSE client_geo_minutes.subdivision END,
		city = CASE WHEN excluded.city <> '' THEN excluded.city ELSE client_geo_minutes.city END,
		city_name = CASE WHEN excluded.city_name <> '' THEN excluded.city_name ELSE client_geo_minutes.city_name END,
		lat = CASE WHEN excluded.lat IS NOT NULL THEN excluded.lat ELSE client_geo_minutes.lat END,
		lon = CASE WHEN excluded.lon IS NOT NULL THEN excluded.lon ELSE client_geo_minutes.lon END,
		asn = CASE WHEN excluded.asn > 0 THEN excluded.asn ELSE client_geo_minutes.asn END,
		org = CASE WHEN excluded.org <> '' THEN excluded.org ELSE client_geo_minutes.org END,
		province = CASE WHEN excluded.province <> '' THEN excluded.province ELSE client_geo_minutes.province END,
		carrier = CASE WHEN excluded.carrier <> '' THEN excluded.carrier ELSE client_geo_minutes.carrier END,
		clients_max = ` + clientsExpr + `,
		bytes_known = client_geo_minutes.bytes_known OR excluded.bytes_known,
		up = client_geo_minutes.up + excluded.up,
		down = client_geo_minutes.down + excluded.down,
		errors = client_geo_minutes.errors + excluded.errors,
		low_goodput = client_geo_minutes.low_goodput + excluded.low_goodput,
		last_seen_at = ` + lastSeenExpr

	stmt, err := tx.PrepareContext(ctx, query)
	if err != nil {
		return fmt.Errorf("prepare client_geo_minutes upsert: %w", err)
	}
	defer func() { _ = stmt.Close() }()

	for _, r := range rows {
		var lat, lon any
		if r.Lat != nil {
			lat = *r.Lat
		}
		if r.Lon != nil {
			lon = *r.Lon
		}
		if _, err := stmt.ExecContext(
			ctx,
			r.GateID,
			r.NodeID,
			r.Source,
			r.Via,
			r.StatsKey,
			r.LinkTag,
			r.GeoKey,
			r.Country,
			r.Subdivision,
			r.City,
			r.CityName,
			lat,
			lon,
			r.ASN,
			r.Org,
			r.Province,
			r.Carrier,
			r.Colo,
			r.BucketAt.UTC(),
			r.ClientsMax,
			r.BytesKnown,
			r.Up,
			r.Down,
			r.Errors,
			r.LowGoodput,
			r.LastSeenAt.UTC(),
		); err != nil {
			return fmt.Errorf("upsert client_geo_minutes: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit client_geo_minutes tx: %w", err)
	}
	return nil
}
