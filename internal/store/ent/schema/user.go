package schema

import (
	"time"

	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// User 是登录账号，同时承载套餐（额度、期限、每月重置）与节点分配方式。
type User struct{ ent.Schema }

func (User) Fields() []ent.Field {
	return []ent.Field{
		field.String("email").MaxLen(254).Unique(),
		// Alias identity at registration time; delivery and login keep email.
		field.String("normalized_email").MaxLen(254).Optional().Nillable().Sensitive(),
		field.String("name").MaxLen(100).Default(""),
		field.String("password_hash").Sensitive(),
		// password_weak 为空表示升级前尚未在登录或改密时评估，避免误判老账号；仅用于提醒，不拦截登录。
		field.Bool("password_weak").Optional().Nillable(),
		field.String("password_weak_reason").MaxLen(64).Default(""),
		field.Enum("role").Values("admin", "user").Default("user"),
		field.Bool("enabled").Default(true),
		field.Time("sessions_valid_after").Optional().Nillable(),
		field.JSON("code_issuer_plan_ids", []int{}).Optional(),
		field.Int("code_issuer_daily_limit").Default(0),
		// 额度与不限标记独立；零额度不授予流量。expires_at 为空表示不限期限。
		field.Int64("quota").NonNegative().Default(0),
		field.Bool("unlimited").Default(false),
		field.Int64("used").NonNegative().Default(0),
		field.Time("expires_at").Optional().Nillable(),
		field.Bool("monthly_reset").Default(false),
		// usage_reset_at 是本周期开始时间；按月重置时以它为锚点。
		field.Time("usage_reset_at").Default(time.Now),
		// all_nodes 为真时自动包含以后新加的节点。
		field.Bool("all_nodes").Default(false),
		field.JSON("node_ids", []int{}).Optional(),
		field.Bool("allow_chain").Default(true),
		// proxy_policy：代理页的设置（按类型开关、分流规则、自动选择），结构见 contracts.ProxyPolicy；空表示默认。
		field.JSON("proxy_policy", map[string]any{}).Optional(),
		field.String("totp_secret").Sensitive().Default(""),
		field.Int64("totp_step").Default(0),
		field.Time("created_at").Default(time.Now).Immutable(),
		field.Time("updated_at").Default(time.Now).UpdateDefault(time.Now),
	}
}

func (User) Indexes() []ent.Index {
	return []ent.Index{index.Fields("role")}
}
