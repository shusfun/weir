package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

type GateArchive struct{ ent.Schema }

func (GateArchive) Fields() []ent.Field {
	return []ent.Field{
		field.Int("gate_id").Unique(), field.String("name"), field.String("role"), field.String("hostname").Default(""), field.String("public_host").Default(""), field.String("arch").Default(""), field.String("version").Default(""),
		field.JSON("place_json", map[string]any{}).Optional(), field.JSON("node_names_json", map[string]string{}).Optional(), field.JSON("asset_json", map[string]any{}).Optional(), field.Time("created_at"), field.Time("deleted_at"),
	}
}
func (GateArchive) Indexes() []ent.Index { return []ent.Index{index.Fields("deleted_at")} }
