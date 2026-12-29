package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// ClientLineStat stores hourly aggregated per-device, per-line telemetry (no domains or connection logs).
type ClientLineStat struct{ ent.Schema }

func (ClientLineStat) Fields() []ent.Field {
	return []ent.Field{
		field.Int("device_id"),
		field.Int("user_id"),
		field.Time("bucket_at"),
		field.String("line").NotEmpty().MaxLen(64),
		field.Int64("asn").Default(0),
		field.String("org").Default("").MaxLen(128),
		field.Int64("attempts").Default(0),
		field.Int64("successes").Default(0),
		field.Int64("drops").Default(0),
		field.JSON("latency_hist", []int64{}),
	}
}

func (ClientLineStat) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("device_id", "bucket_at", "line").Unique(),
		index.Fields("bucket_at"),
		index.Fields("user_id", "bucket_at"),
	}
}
