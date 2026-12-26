package schema

import (
	"time"

	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// EdgeObsRollup 保存 14 天滚动的边缘连接/吞吐小时聚合观测（按节点 × 候选 × 网络桶 × Colo × 小时）。
type EdgeObsRollup struct{ ent.Schema }

func (EdgeObsRollup) Fields() []ent.Field {
	return []ent.Field{
		field.Int("node_id"),
		field.String("candidate_code").NotEmpty().MaxLen(16),
		field.String("bucket_id").NotEmpty().MaxLen(64),
		field.String("colo").MaxLen(32).Default(""),
		field.Time("hour_at"),
		field.Int64("hc_hits").Default(0),
		field.Int64("traffic_conns").Default(0),
		field.Int64("low_goodput_conns").Default(0),
		field.Int64("bytes_down").Default(0),
		field.Int64("duration_ms").Default(0),
		field.Int64("err_count").Default(0),
		field.Time("updated_at").Default(time.Now).UpdateDefault(time.Now),
	}
}

func (EdgeObsRollup) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("node_id", "candidate_code", "bucket_id", "colo", "hour_at").Unique().StorageKey("edgeobsrollup_node_cand_bucket_colo_hour"),
		index.Fields("hour_at"),
		index.Fields("node_id", "hour_at"),
	}
}
