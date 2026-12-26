package schema

import (
	"time"

	"entgo.io/ent"
	"entgo.io/ent/schema/field"
)

type EdgePool struct{ ent.Schema }

func (EdgePool) Fields() []ent.Field {
	return []ent.Field{
		field.String("name").NotEmpty().MaxLen(100).Unique(),
		field.Int("revision").Default(1),
		field.Int("position").Default(0),
		field.Int("top_k").Default(3),
		field.Int("explore_ratio_pct").Default(10),
		field.Int("min_users").Default(3),
		field.Int64("min_goodput_bps").Default(0),
		field.Bool("auto_adopt_probed").Default(false),
		field.Bool("auto_promote").Default(true),
		field.Bool("auto_quarantine").Default(true),
		field.Time("created_at").Default(time.Now).Immutable(),
		field.Time("updated_at").Default(time.Now).UpdateDefault(time.Now),
	}
}
