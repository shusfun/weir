package schema

import (
	"time"

	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

type GateHourlyRollup struct{ ent.Schema }

func (GateHourlyRollup) Fields() []ent.Field {
	return []ent.Field{
		field.Int("gate_id"), field.Time("bucket_at"),
		field.Float("cpu_avg").Optional().Nillable(), field.Float("cpu_max").Optional().Nillable(),
		field.Float("mem_avg").Optional().Nillable(), field.Float("mem_max").Optional().Nillable(),
		field.Float("disk_max").Optional().Nillable(), field.Float("load1_avg").Optional().Nillable(),
		field.Float("steal_avg").Optional().Nillable(), field.Float("rx_bps_avg").Optional().Nillable(), field.Float("tx_bps_avg").Optional().Nillable(),
		field.Int("sample_count").Default(0), field.Int("online_minutes").Default(0), field.Time("created_at").Default(time.Now).Immutable(),
	}
}

func (GateHourlyRollup) Indexes() []ent.Index {
	return []ent.Index{index.Fields("gate_id", "bucket_at").Unique(), index.Fields("bucket_at")}
}
