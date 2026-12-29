// 订阅处理链类型（与服务端 internal/sub 的处理链结构一致）。
// 勾选类筛选：启用后只保留 values 中的协议 / 地区
export type ChoiceParams = { enabled?: boolean; values?: string[] };
// 正则规则：旧数据可能是纯字符串（只有 pattern）
export type PatternRule = string | { pattern?: string; flags?: string; replacement?: string };
export type SortKey = { key: string; order?: "asc" | "desc"; customOrder?: string[] };
export type SortParams = { nameIgnoreEmoji?: boolean; keys?: SortKey[]; [extra: string]: unknown };

type Rules = { enabled?: boolean; rules?: PatternRule[] | string };
// 各类步骤的参数；未列出的兼容字段原样保留（高级参数里可见）
export type OperatorParams = {
  include?: Rules;
  exclude?: Rules;
  protocols?: ChoiceParams;
  regions?: ChoiceParams;
  regex?: Rules;
  template?: { enabled?: boolean; template?: string; indexScope?: string; scope?: string; offset?: number; indexStart?: number };
  keys?: SortKey[];
  nameIgnoreEmoji?: boolean;
  includeProtocol?: boolean;
  dsl?: unknown[];
  [extra: string]: unknown;
};

export interface Operator {
  type: string;
  enabled?: boolean;
  params: OperatorParams;
}
