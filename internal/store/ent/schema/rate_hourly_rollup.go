package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"time"
)

type RateHourlyRollup struct{ ent.Schema }

func (RateHourlyRollup) Fields() []ent.Field {
	return []ent.Field{
		field.Int("gate_id"), field.Int("node_id"), field.Int("chain_id").Default(0), field.Time("bucket_at"), field.String("node_name").Default(""),
		field.Float("p50_bps").Optional().Nillable(), field.Float("p90_bps").Optional().Nillable(), field.Float("max_bps").Optional().Nillable(),
		field.Int("valid_minutes").Default(0), field.Int64("total_bytes").Default(0), field.Time("created_at").Default(time.Now).Immutable(),
	}
}
func (RateHourlyRollup) Indexes() []ent.Index {
	return []ent.Index{index.Fields("gate_id", "node_id", "chain_id", "bucket_at").Unique(), index.Fields("bucket_at"), index.Fields("gate_id", "bucket_at")}
}
