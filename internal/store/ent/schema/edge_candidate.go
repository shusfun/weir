package schema

import (
	"time"

	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// EdgeCandidate 表示优选入口池中的单个候选边缘地址及其生命周期状态。
type EdgeCandidate struct{ ent.Schema }

func (EdgeCandidate) Fields() []ent.Field {
	return []ent.Field{
		field.Int("pool_id"),
		field.String("code").NotEmpty().MaxLen(16),
		field.String("addr").NotEmpty().MaxLen(255),
		field.Int("port").Default(0),
		field.String("label").MaxLen(100).Default(""),
		field.Enum("state").Values("proposed", "shadow", "active", "quarantined", "retired").Default("proposed"),
		field.String("source").MaxLen(64).Default("manual"),
		field.Int("feed_id").Optional().Nillable(),
		field.String("colo_hint").MaxLen(32).Default(""),
		field.Int("priority").Default(0),
		field.Int("quarantine_count").Default(0),
		field.Time("last_state_at").Optional().Nillable(),
		field.Time("last_seen_at").Optional().Nillable(),
		field.String("state_reason").MaxLen(255).Default(""),
		field.Time("created_at").Default(time.Now).Immutable(),
		field.Time("updated_at").Default(time.Now).UpdateDefault(time.Now),
	}
}

func (EdgeCandidate) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("pool_id", "code").Unique(),
		index.Fields("pool_id", "addr", "port").Unique(),
		index.Fields("pool_id", "state"),
		index.Fields("pool_id", "feed_id"),
	}
}
