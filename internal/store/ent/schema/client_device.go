package schema

import (
	"time"

	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// ClientDevice is a paired client application authenticated by an Ed25519 keypair.
// last_seen_at / last_asn are coarse-grained (updated at most every 10 minutes or on ASN change) to keep idle traffic zero-write.
type ClientDevice struct{ ent.Schema }

func (ClientDevice) Fields() []ent.Field {
	return []ent.Field{
		field.Int("user_id"),
		field.Int("link_id"),
		field.String("public_key").NotEmpty().Unique().MaxLen(64),
		field.String("name").MaxLen(64),
		field.String("platform").MaxLen(16),
		field.Time("created_at").Default(time.Now).Immutable(),
		field.Time("revoked_at").Optional().Nillable(),
		field.Time("last_seen_at").Optional().Nillable(),
		field.Int64("last_asn").Optional().Nillable(),
		field.String("last_org").Default("").MaxLen(128),
		field.String("format").Default("").MaxLen(16),
		field.String("delivered_digest").Default(""),
		field.Time("delivered_at").Optional().Nillable(),
		field.String("pushed_digest").Default(""),
		field.Time("pushed_at").Optional().Nillable(),
		field.String("center_digest").Default(""),
		field.Time("center_digest_at").Optional().Nillable(),
	}
}

func (ClientDevice) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("user_id"),
		index.Fields("link_id"),
	}
}
