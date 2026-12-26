package store

import (
	"fmt"
	"strings"

	entsql "entgo.io/ent/dialect/sql"
)

// 本文件集中存放 Ent 无法直接表达的跨方言聚合原语（UTC 小时桶 / UTC 日桶、条件状态计数、
// 按 DISTINCT 列计数、参数化 UA 归类 CASE 表达式），供业务包调用，避免方言 SQL 散落在业务代码里。
//
// 为什么 Ent 表达不了：
// 1. Ent 内置 sql.Selector 不提供跨方言的时间截断函数（SQLite 与 PostgreSQL 语法完全不同）。
// 2. SQLite 驱动 modernc.org/sqlite 会把 Go time.Time 存成 "2026-12-21 17:00:00 +0000 UTC"、
//    "2026-12-21 17:00:00.123456+00:00" 或 RFC3339 "2026-12-21T17:00:00Z"；
//    SQLite 的 strftime('%Y-%m-%d %H', at) 在 "+0000 UTC" 格式上会返回 NULL，
//    因此必须用 REPLACE(SUBSTR(col, 1, 13), 'T', ' ')（小时桶）和 SUBSTR(col, 1, 10)（日桶）。
//    本仓写入 SubPull.At / NodeProbeHistory.At 时均统一为 UTC。
// 3. PostgreSQL 的 timestamp/timestamptz 列不能用 SUBSTR，等价写法为
//    TO_CHAR((col AT TIME ZONE 'UTC'), 'YYYY-MM-DD HH24') / 'YYYY-MM-DD'。
// 4. 条件计数 SUM(CASE WHEN col IN (?, ...) THEN 1 ELSE 0 END) 与 UA 归类 CASE 表达式
//    通过 b.Arg 参数绑定传递全部值，绝不直接拼接任意字符串。

// UTCHourBucketExpr 返回按 UTC 小时（"YYYY-MM-DD HH"）分桶的方言 SQL 表达式。
// 仅接受已由 sel.C(...) 生成的列名与 DriverSQLite / DriverPostgres 方言。
func UTCHourBucketExpr(driver string, sel *entsql.Selector, col string) string {
	c := sel.C(col)
	switch driver {
	case DriverSQLite:
		return "REPLACE(SUBSTR(" + c + ", 1, 13), 'T', ' ')"
	case DriverPostgres:
		return "TO_CHAR((" + c + " AT TIME ZONE 'UTC'), 'YYYY-MM-DD HH24')"
	default:
		panic(fmt.Sprintf("store: unsupported driver for UTCHourBucketExpr: %q", driver))
	}
}

// UTCDayBucketExpr 返回按 UTC 自然日（"YYYY-MM-DD"）分桶的方言 SQL 表达式。
// 仅接受已由 sel.C(...) 生成的列名与 DriverSQLite / DriverPostgres 方言。
func UTCDayBucketExpr(driver string, sel *entsql.Selector, col string) string {
	c := sel.C(col)
	switch driver {
	case DriverSQLite:
		return "SUBSTR(" + c + ", 1, 10)"
	case DriverPostgres:
		return "TO_CHAR((" + c + " AT TIME ZONE 'UTC'), 'YYYY-MM-DD')"
	default:
		panic(fmt.Sprintf("store: unsupported driver for UTCDayBucketExpr: %q", driver))
	}
}

// CountStatusInExpr 生成参数绑定的 SUM(CASE WHEN col IN (?, ...) THEN 1 ELSE 0 END)。
// statuses 为空时返回字面量 0；所有状态值均经 b.Arg 绑定，不做字符串拼接。
func CountStatusInExpr(col string, statuses ...string) entsql.Querier {
	return entsql.ExprFunc(func(b *entsql.Builder) {
		if len(statuses) == 0 {
			b.WriteString("0")
			return
		}
		b.WriteString("SUM(CASE WHEN ")
		b.Ident(col)
		b.WriteString(" IN (")
		for i, st := range statuses {
			if i > 0 {
				b.WriteString(", ")
			}
			b.Arg(st)
		}
		b.WriteString(") THEN 1 ELSE 0 END)")
	})
}

// CountStatusNotExpr 生成参数绑定的 SUM(CASE WHEN col <> ? THEN 1 ELSE 0 END)。
// 状态值经 b.Arg 绑定，不做字符串拼接。
func CountStatusNotExpr(col string, status string) entsql.Querier {
	return entsql.ExprFunc(func(b *entsql.Builder) {
		b.WriteString("SUM(CASE WHEN ")
		b.Ident(col)
		b.WriteString(" <> ")
		b.Arg(status)
		b.WriteString(" THEN 1 ELSE 0 END)")
	})
}

// CountDistinctExpr 生成 COUNT(DISTINCT col)。
func CountDistinctExpr(col string) entsql.Querier {
	return entsql.ExprFunc(func(b *entsql.Builder) {
		b.WriteString("COUNT(DISTINCT ")
		b.Ident(col)
		b.WriteString(")")
	})
}

// CaseContainsExpr 生成按顺序匹配子串（不区分大小写）的 CASE 表达式，全部模式与标签经 b.Arg 绑定。
// 用于按 User-Agent 规则在数据库端完成客户端名称归类，避免拉取全量原始行。
func CaseContainsExpr(col string, pairs [][2]string, fallback string) entsql.Querier {
	return entsql.ExprFunc(func(b *entsql.Builder) {
		if len(pairs) == 0 {
			b.Arg(fallback)
			return
		}
		b.WriteString("CASE")
		for _, pair := range pairs {
			b.WriteString(" WHEN LOWER(")
			b.Ident(col)
			b.WriteString(") LIKE ")
			b.Arg("%" + strings.ToLower(pair[0]) + "%")
			b.WriteString(" THEN ")
			b.Arg(pair[1])
		}
		b.WriteString(" ELSE ")
		b.Arg(fallback)
		b.WriteString(" END")
	})
}
