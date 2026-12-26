package schema

import (
	"time"

	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// 变更类型：expand（仅新增表）
// 权威来源：事件驱动记录 exit / chain 真实下发回执变化与实测结果，不复制 Gate/Node/SubPull 已有历史。
// 查询方式：唯一索引 (object_type, object_key, hour_at) + 清理索引 (hour_at)。
// 保留期限：跟随保留策略 HourlyDays（默认 30 天），挂 worker_channel.go 现有 10 分钟 retention 循环按 RecordBatch 分批删除。
// 旧数据：缺失小时查询时返回 unknown，禁填 ok/0。
// 关联决策：ADR 0068。
// 写入与锁边界：仅事件驱动（状态变化/实测完成）时 upsert，空闲零写入；同小时状态经 mergeHealthState 合并后最多 2 次写/小时/对象。
type ObjectHealthHourly struct{ ent.Schema }

func (ObjectHealthHourly) Fields() []ent.Field {
	return []ent.Field{
		field.String("object_type").NotEmpty().MaxLen(16),
		field.String("object_key").NotEmpty().MaxLen(80),
		field.Time("hour_at"),
		field.String("state").NotEmpty().MaxLen(16),
		field.Time("updated_at").Default(time.Now).UpdateDefault(time.Now),
	}
}

func (ObjectHealthHourly) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("object_type", "object_key", "hour_at").Unique().StorageKey("objecthealthhourly_type_key_hour"),
		index.Fields("hour_at"),
	}
}
