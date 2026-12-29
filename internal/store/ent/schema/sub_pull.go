package schema

import (
	"time"

	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// SubPull 是一次拉取订阅的记录，供「订阅管理」统计：时间、格式、客户端、来源地址与结果。保留 30 天。
// 只有链接的主人与管理员能看到；来源地址是这条链接被谁拉取的业务数据，不写进服务日志。
//
// 变更类型：expand（仅新增列 expected_interval_sec / path / via_gate_id，不删改旧列）
// 权威来源：本表 sub_pulls
// 查询方式：沿用现有 (link_id, at)、(user_id, at)、(at) 索引，不新增索引
// 保留期限：沿用 prunePulls 的 PullDays（默认 30 天）
// 旧数据：新增三列取默认值（expected_interval_sec=0、path=""、via_gate_id=NULL），展示时显示「未知」
// 关联决策：ADR 0091（proposed）
type SubPull struct{ ent.Schema }

func (SubPull) Fields() []ent.Field {
	return []ent.Field{
		field.Int("link_id"),
		field.Int("user_id"),
		field.Time("at").Default(time.Now),
		field.String("target").MaxLen(16).Default(""),
		field.String("client").MaxLen(64).Default(""), // 按 User-Agent 认出的客户端名称；认不出为空
		field.String("user_agent").MaxLen(256).Default(""),
		field.String("ip").MaxLen(64).Default(""),
		field.String("trace_id").MaxLen(32).Default(""),
		// status：ok 正常返回；not_started / expired 不在生效时间内；failed 生成失败
		field.String("status").MaxLen(16).Default("ok"),
		// expected_interval_sec：本次响应下发的刷新间隔（秒，按小时向上取整）；0 表示未知（旧数据或失败响应）
		field.Int("expected_interval_sec").Default(0),
		// path：拉取路径，取值 proxy | direct | ""（未知）
		field.String("path").MaxLen(16).Default(""),
		// via_gate_id：path=proxy 时命中的 Gate ID
		field.Int("via_gate_id").Optional().Nillable(),
	}
}

func (SubPull) Indexes() []ent.Index {
	return []ent.Index{index.Fields("link_id", "at"), index.Fields("user_id", "at"), index.Fields("at")}
}
