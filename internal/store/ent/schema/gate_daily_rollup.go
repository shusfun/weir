package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"time"
)

type GateDailyRollup struct{ ent.Schema }

func (GateDailyRollup) Fields() []ent.Field {
	return []ent.Field{
		field.Int("gate_id"), field.String("day").MaxLen(10),
		field.Float("cpu_avg").Optional().Nillable(), field.Float("cpu_max").Optional().Nillable(),
		field.Float("mem_avg").Optional().Nillable(), field.Float("mem_max").Optional().Nillable(),
		field.Float("disk_max").Optional().Nillable(), field.Float("load1_avg").Optional().Nillable(),
		field.Float("steal_avg").Optional().Nillable(), field.Float("rx_bps_avg").Optional().Nillable(), field.Float("tx_bps_avg").Optional().Nillable(),
		field.Int("sample_count").Default(0), field.Int("online_minutes").Default(0), field.Float("uptime_pct").Optional().Nillable(),
		field.Int64("rx_bytes").Default(0), field.Int64("tx_bytes").Default(0), field.Time("created_at").Default(time.Now).Immutable(),
	}
}

func (GateDailyRollup) Indexes() []ent.Index {
	return []ent.Index{index.Fields("gate_id", "day").Unique(), index.Fields("day")}
}
