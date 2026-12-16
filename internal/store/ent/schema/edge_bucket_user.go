package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// EdgeBucketUser 记录分桶活跃与命中用户小时去重标志（零 IP 存储，仅供边缘评分聚合使用）。
type EdgeBucketUser struct{ ent.Schema }

func (EdgeBucketUser) Fields() []ent.Field {
	return []ent.Field{
		field.Int("node_id"),
		field.String("candidate_code").NotEmpty().MaxLen(16),
		field.String("bucket_id").NotEmpty().MaxLen(64),
		field.Time("hour_at"),
		field.Int("user_id"),
		field.Bool("offered").Default(false),
		field.Bool("hit").Default(false),
	}
}

func (EdgeBucketUser) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("node_id", "candidate_code", "bucket_id", "hour_at", "user_id").Unique().StorageKey("edgebucketuser_node_cand_bucket_hour_user"),
		index.Fields("hour_at"),
		index.Fields("user_id"),
	}
}
