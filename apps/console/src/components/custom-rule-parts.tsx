import { Badge, Collapsible, Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@weir/ui";
import type { CustomEntry, CustomMatch, CustomResult, CustomRuleKind } from "../lib/core";

export const kinds: Record<CustomRuleKind, string> = {
  domain: "完整域名",
  domain_suffix: "域名后缀",
  domain_keyword: "域名关键词",
  ip_cidr: "IP 段",
};
const matchKinds: Record<string, string> = { ...kinds, rule_set: "域名规则集", geoip: "IP 归属地" };

export type TestResult = {
  target: string;
  match: CustomMatch;
  entry_matches?: boolean;
  entry_enabled?: boolean;
  entry_id?: string;
  revision?: number;
};
export type Target = [string, string];

export function TargetSelect({ value, onChange, targets, disabled }: { value: string; onChange: (v: string) => void; targets: Target[]; disabled?: boolean }) {
  return <Select value={value} onValueChange={(v) => onChange(String(v))} disabled={disabled}>
    <SelectTrigger aria-label="规则走向"><SelectValue>{targets.find(([key]) => key === value)?.[1] ?? "请选择新走向"}</SelectValue></SelectTrigger>
    <SelectContent>{targets.map(([key, label]) => <SelectItem key={key} value={key}>{label}</SelectItem>)}</SelectContent>
  </Select>;
}

export function ProtectionBadge({ entry }: { entry: CustomEntry }) {
  const protection = entry.protection;
  if (!protection) return null;
  if (protection.state === "ignored") {
    return (
      <Badge variant="soft" tone="bad" title={protection.reason}>
        已被系统忽略
      </Badge>
    );
  }
  if (protection.state === "covered") {
    return (
      <Badge variant="soft" tone="warn" title={protection.reason}>
        中心域名已单独保护
      </Badge>
    );
  }
  return null;
}

export function ShadowBadge({ entry }: { entry: CustomEntry }) {
  if (entry.shadow_status === "redundant") {
    const ref = entry.shadowed_by_line
      ? `同第 ${entry.shadowed_by_line} 条${entry.shadowed_by_value ? `「${entry.shadowed_by_value}」` : ""}`
      : "与前序规则重复";
    return (
      <Badge variant="soft" tone="warn" title="本条规则与前序规则走向相同且已被包含">
        冗余（{ref}）
      </Badge>
    );
  }
  if (entry.shadow_status === "shadowed") {
    const ref = entry.shadowed_by_line
      ? `第 ${entry.shadowed_by_line} 条${entry.shadowed_by_value ? `「${entry.shadowed_by_value}」` : ""}`
      : "前序规则";
    return (
      <Badge variant="soft" tone="warn" title={`本条规则已被${ref}覆盖，按顺序不会命中`}>
        被{ref}覆盖
      </Badge>
    );
  }
  if (entry.shadow_status === "unknown") {
    return (
      <Badge variant="soft" tone="neutral" title="无法判断本条规则的遮蔽关系">
        遮蔽未知
      </Badge>
    );
  }
  return null;
}

export function ParseOutput({ result: r }: { result: CustomResult }) {
  return <div className="stack gap-1 text-meta" role="status"><p>识别 {r.rules.length} 条，跳过重复 {r.reduced} 条，未识别 {r.unused.length} 行。</p>{r.warnings.map((w) => <p key={w} className="text-[var(--weir-warn-ink)]">{w}</p>)}{r.unused.length > 0 && <Collapsible title="查看未识别的行"><ul>{r.unused.map((u) => <li key={u.line} className="break-all">第 {u.line} 行：{u.text} — {u.reason}</li>)}</ul></Collapsible>}</div>;
}

export function TestOutput({ result: r }: { result: TestResult }) {
  const m = r.match;
  const policy = m.policy === "DIRECT" ? (m.bypass ? "直连（彻底绕过代理：免 FakeIP / 排除 TUN）" : "直连") : m.policy === "REJECT" ? "拒绝" : `走「${m.policy}」`;
  return <div className="stack gap-1 text-meta" role="status">
    {r.entry_id && <p>本条{r.entry_matches ? "匹配" : "不匹配"}{r.entry_enabled === false ? "，但已停用" : ""}{r.entry_matches && r.entry_enabled && m.entry_id !== r.entry_id ? "，实际由更靠前的规则处理" : ""}。</p>}
    <p className="break-all"><strong>{r.target}</strong>：{policy}</p>
    <p className="break-all">最终命中「{m.label}」{m.value && <>，{m.kind === "rule_set" ? "匹配后缀" : "规则"} <code>{m.value}</code></>}</p>
    {!!m.maybe?.length && <p className="text-[var(--weir-ink-3)]">客户端解析后可能先命中：{m.maybe.map((v) => v.label + "（" + (matchKinds[v.kind] ?? v.kind) + "）").join("、")}</p>}
  </div>;
}
