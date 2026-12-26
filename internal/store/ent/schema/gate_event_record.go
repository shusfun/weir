package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"time"
)

type GateEventRecord struct{ ent.Schema }

func (GateEventRecord) Fields() []ent.Field {
	return []ent.Field{
		field.Int("gate_id"), field.Time("at"), field.String("kernel"), field.String("event"), field.Int64("revision").Default(0),
		field.Int("pid").Optional().Nillable(), field.Int("disconnects").Optional().Nillable(), field.String("reason").Default(""), field.String("trace_id").Default(""), field.String("detail").Default(""), field.Time("created_at").Default(time.Now).Immutable(),
	}
}
func (GateEventRecord) Indexes() []ent.Index {
	return []ent.Index{index.Fields("gate_id", "at"), index.Fields("at")}
}
