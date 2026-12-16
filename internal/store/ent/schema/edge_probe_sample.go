package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// EdgeProbeSample 记录按执行视角（local_scout / overseas_gate / center）隔离的主动探测样本（14 天滚动清理）。
type EdgeProbeSample struct{ ent.Schema }

func (EdgeProbeSample) Fields() []ent.Field {
	return []ent.Field{
		field.Int("node_id"),
		field.String("candidate_code").NotEmpty().MaxLen(16),
		field.Enum("vantage").Values("local_scout", "overseas_gate", "center"),
		field.Int("executor_gate_id").Default(0),
		field.String("executor_bucket_id").MaxLen(64).Default(""),
		field.String("stage").MaxLen(32).Default(""),
		field.Int("http_status").Default(0),
		field.Int64("bytes").Default(0),
		field.Int64("duration_ms").Default(0),
		field.Bool("ok").Default(false),
		field.String("why").MaxLen(255).Default(""),
		field.Time("at"),
	}
}

func (EdgeProbeSample) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("node_id", "candidate_code", "vantage", "at").StorageKey("edgeprobesample_node_cand_vantage_at"),
		index.Fields("at"),
	}
}
