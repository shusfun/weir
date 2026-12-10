package schema

import (
	"time"

	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"github.com/shusfun/weir/packages/contracts"
)

type EdgePool struct{ ent.Schema }

func (EdgePool) Fields() []ent.Field {
	return []ent.Field{
		field.String("name").NotEmpty().MaxLen(100).Unique(),
		field.JSON("entries", []contracts.EdgePoolEntry{}),
		field.Int("revision").Default(1),
		field.Int("position").Default(0),
		field.Time("created_at").Default(time.Now).Immutable(),
		field.Time("updated_at").Default(time.Now).UpdateDefault(time.Now),
	}
}
