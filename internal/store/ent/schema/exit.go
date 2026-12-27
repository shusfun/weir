package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"time"
)

// Exit 是出口资料。系统直连仍属于某一台 VPS；其余出口不绑定入口，由引用它的 VPS 各自保存生效快照。
type Exit struct{ ent.Schema }

func (Exit) Fields() []ent.Field {
	return []ent.Field{
		field.Int("gate_id").Optional().Nillable(),
		field.Int("owner_user_id").Optional().Nillable(),
		field.String("remark").MaxLen(100).Default(""),
		field.Enum("kind").Values("socks5", "http", "https", "link", "node", "source", "freedom", "blackhole"),
		field.String("address").MaxLen(255).Default(""),
		field.Int("port").Default(0),
		field.String("username").MaxLen(255).Default(""),
		field.String("password").Sensitive().Default(""),
		field.String("link").Sensitive().Default(""),
		field.Int("exit_node_id").Optional().Nillable(),
		field.JSON("source", map[string]any{}).Optional(),
		field.Bool("enabled").Default(true),
		field.String("tag").MaxLen(64),
		field.String("policy_type").MaxLen(64).Default(""),
		field.Enum("pin_mode").Values("unrestricted", "pinned", "pending_rebind").Default("unrestricted"),
		field.Int("pinned_gate_id").Optional().Nillable(),
		field.String("pinned_gate_name").MaxLen(100).Default(""),
		field.Int64("policy_version").Default(1),
		field.Time("expires_at").Optional().Nillable(),
		field.String("billing_note").MaxRuneLen(200).Default(""),
		field.String("provider_name").Optional().Default("").MaxLen(120),
		field.String("provider_url").Optional().Default("").MaxLen(500),
		field.String("renewal_cycle").Optional().Default("").MaxLen(20),
		field.Int64("renewal_amount_minor").Optional().Nillable(),
		field.String("renewal_currency").Optional().Default("").MaxLen(8),
		// max_concurrency > 0 时，引用它的 Gate 经回环准入器连这个 SOCKS5 出口：超上限先驱逐空闲 TCP，再排队 queue_ms。
		field.Int("max_concurrency").Default(0),
		field.Int("queue_ms").Default(1500),
		field.Int("idle_evict_sec").Default(120),
		field.Time("created_at").Default(time.Now).Immutable(),
	}
}

func (Exit) Edges() []ent.Edge {
	return []ent.Edge{edge.To("nodes", Node.Type), edge.To("chains", Chain.Type), edge.To("routes", Route.Type), edge.To("bindings", ExitBinding.Type)}
}

func (Exit) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("gate_id", "tag").Unique(),
		index.Fields("owner_user_id", "policy_type"),
		index.Fields("pinned_gate_id"),
		index.Fields("expires_at"),
	}
}
