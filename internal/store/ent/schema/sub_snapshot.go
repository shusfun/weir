package schema

import (
	"time"

	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// SubSnapshot 存储用户级订阅编排输入的规范快照与临时覆盖状态。
//
// 变更类型：新增表
// 权威来源：本表（覆盖状态只存这里）
// 查询方式：按用户取最近 5 份/取覆盖行
// 保留期限：每用户 5 份 + 用户删除后由清理任务回收
// 旧数据：无（新表）
// 关联决策：ADR 0091（待写）
type SubSnapshot struct{ ent.Schema }

func (SubSnapshot) Fields() []ent.Field {
	return []ent.Field{
		field.Int("user_id"),
		field.String("digest").MaxLen(64),
		field.JSON("inputs", map[string]any{}),
		field.Time("created_at").Default(time.Now).Immutable(),
		field.Time("override_at").Optional().Nillable(),
		field.Int("override_by").Optional(),
		field.String("trace_id").MaxLen(32).Default(""),
	}
}

func (SubSnapshot) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("user_id"),
		index.Fields("user_id", "created_at"),
	}
}
