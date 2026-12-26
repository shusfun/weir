package schema

import (
	"time"

	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// EdgeFeed 定义优选入口池自动同步的外部或开源优选 IP / 域名订阅源配置与最近同步状态。
type EdgeFeed struct{ ent.Schema }

func (EdgeFeed) Fields() []ent.Field {
	return []ent.Field{
		field.Int("pool_id"),
		field.String("name").NotEmpty().MaxLen(100),
		field.String("url").NotEmpty().MaxLen(1000),
		field.Enum("format").Values("auto", "text", "cfst_csv", "json").Default("auto"),
		field.Bool("enabled").Default(true),
		field.Int("interval_minutes").Default(60),
		field.Int("max_candidates").Default(20),
		field.Int("default_port").Default(0),
		field.Enum("target_state").Values("proposed", "shadow").Default("proposed"),
		field.Int("fetch_gate_id").Optional().Nillable(),
		field.Bool("auto_retire_stale").Default(false),
		field.Int("prune_after_hours").Default(24),
		field.Time("last_sync_at").Optional().Nillable(),
		field.String("last_status").MaxLen(32).Default("unknown"),
		field.String("last_error").MaxLen(500).Default(""),
		field.Int("last_count").Optional().Nillable(),
		field.Time("created_at").Default(time.Now).Immutable(),
		field.Time("updated_at").Default(time.Now).UpdateDefault(time.Now),
	}
}

func (EdgeFeed) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("pool_id", "name").Unique(),
		index.Fields("pool_id", "enabled"),
	}
}
