package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// ClientGeoMinute 保存 48 小时滚动的全球客户端位置分钟级聚合（零 IP 存储，支撑 1h / 24h 回看）。
// 全部参与唯一索引的 string 列非空并设 Default("")，防止 SQLite / PostgreSQL 中 NULL != NULL 破坏 ON CONFLICT。
type ClientGeoMinute struct{ ent.Schema }

func (ClientGeoMinute) Fields() []ent.Field {
	return []ent.Field{
		field.Int("gate_id"),
		field.Int("node_id"),
		field.String("source").NotEmpty().MaxLen(16),
		field.String("via").NotEmpty().MaxLen(16),
		field.String("stats_key").Default("").MaxLen(200),
		field.String("link_tag").Default("").MaxLen(64),
		field.String("geo_key").NotEmpty().MaxLen(256),
		field.String("country").Default("").MaxLen(8),
		field.String("subdivision").Default("").MaxLen(48),
		field.String("city").Default("").MaxLen(64),
		field.String("city_name").Default("").MaxLen(96),
		field.Float("lat").Optional().Nillable(),
		field.Float("lon").Optional().Nillable(),
		field.Int64("asn").Default(0),
		field.String("org").Default("").MaxLen(128),
		field.String("province").Default("").MaxLen(32),
		field.String("carrier").Default("").MaxLen(16),
		field.String("colo").Default("").MaxLen(16),
		field.Time("bucket_at"),
		field.Int64("clients_max").Default(0),
		field.Bool("bytes_known").Default(false),
		field.Int64("up").Default(0),
		field.Int64("down").Default(0),
		field.Int64("errors").Default(0),
		field.Int64("low_goodput").Default(0),
		field.Time("last_seen_at"),
	}
}

func (ClientGeoMinute) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("gate_id", "node_id", "source", "via", "stats_key", "link_tag", "geo_key", "colo", "bucket_at").Unique().StorageKey("clientgeominute_key_bucket"),
		index.Fields("bucket_at"),
		index.Fields("stats_key", "bucket_at"),
		index.Fields("link_tag", "bucket_at"),
	}
}
