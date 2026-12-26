package schema

import (
	"time"

	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// EdgeScore 存储按 5 分钟周期物化后的（节点 × 候选 × 桶）评分与上卷来源。
type EdgeScore struct{ ent.Schema }

func (EdgeScore) Fields() []ent.Field {
	return []ent.Field{
		field.Int("node_id"),
		field.String("candidate_code").NotEmpty().MaxLen(16),
		field.String("bucket_id").NotEmpty().MaxLen(64),
		field.String("source_bucket_id").MaxLen(64).Default(""),
		field.Int("distinct_users").Default(0),
		field.Bool("k_anon_ready").Default(false),
		field.Int("active_client_hours").Default(0),
		field.Int("hit_client_hours").Default(0),
		field.Int64("traffic_conns").Default(0),
		field.Float("reachability").Optional().Nillable(),
		// 单位为 bytes/s（非 bits/s）
		field.Float("goodput_p50_bps").Optional().Nillable(),
		field.Float("low_goodput_ratio").Optional().Nillable(),
		field.Float("err_rate").Optional().Nillable(),
		field.Float("local_probe_ok_rate").Optional().Nillable(),
		// 单位为 bytes/s（非 bits/s）
		field.Float("local_probe_goodput_bps").Optional().Nillable(),
		field.Bool("origin_check_ok").Optional().Nillable(),
		field.Float("composite_score").Optional().Nillable(),
		field.Time("computed_at").Default(time.Now),
	}
}

func (EdgeScore) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("node_id", "candidate_code", "bucket_id").Unique().StorageKey("edgescore_node_cand_bucket"),
		index.Fields("node_id", "bucket_id"),
	}
}
