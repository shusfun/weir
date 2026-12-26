package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"time"
)

type NodeProbeHistory struct{ ent.Schema }

func (NodeProbeHistory) Fields() []ent.Field {
	return []ent.Field{
		field.Int("gate_id"), field.Int("node_id"), field.String("node_name").Default(""), field.Time("at"), field.String("status"),
		field.Float("tcp_ms").Optional().Nillable(), field.String("udp_status").Default(""), field.Float("probe_bps").Optional().Nillable(), field.String("location").Default(""),
		field.Int("execution_gate_id").Optional().Nillable(), field.String("why").Default(""), field.Time("created_at").Default(time.Now).Immutable(),
	}
}
func (NodeProbeHistory) Indexes() []ent.Index {
	return []ent.Index{index.Fields("gate_id", "at"), index.Fields("node_id", "at"), index.Fields("at")}
}
