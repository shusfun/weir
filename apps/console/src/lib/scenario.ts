// 智能场景编排、代理模式与落地 IP 纯净度的类型与纯函数。
// 零运行时外部依赖，供 node --test 直接导入验证。

export type ProxyMode = "global_owner" | "inherit" | "custom";
export type ScenarioChecklistStatus = "ready" | "missing" | "warn";
export type ScenarioAssetKind = "gate" | "exit";
export type ScenarioAssetRole =
  | "ai_fixed_exit"
  | "primary_entry"
  | "high_bandwidth"
  | "center_only"
  | "quota_protected"
  | "idle_cleanup";
export type ScenarioAssetActionKind = "optimize_network" | "benchmark" | "open_detail";
export type ScenarioAdviceSeverity = "critical" | "warn" | "info";
export type ScenarioAdviceTargetKind = "gate" | "exit" | "node" | "group";
export type ScenarioAdviceActionKind = "optimize_network" | "apply_scenario" | "open_detail";

export interface ScenarioChecklistItem {
  id: string;
  title: string;
  status: ScenarioChecklistStatus;
  requirement?: string;
  detail?: string;
}

export interface ScenarioAssetAction {
  id: string;
  label: string;
  kind: ScenarioAssetActionKind;
}

export interface ScenarioAsset {
  kind: ScenarioAssetKind;
  id: number;
  name: string;
  role: ScenarioAssetRole | string;
  badges?: string[];
  summary?: string;
  reasons?: string[];
  warnings?: string[];
  actions?: ScenarioAssetAction[];
}

export interface ScenarioAdvice {
  id: string;
  severity: ScenarioAdviceSeverity;
  target_kind: ScenarioAdviceTargetKind;
  target_id: number;
  title: string;
  reason?: string;
  action_label?: string;
  action_kind?: ScenarioAdviceActionKind;
}

export interface ScenarioRecommendedPlan {
  ai_exit_id: number | null;
  ai_exit_name?: string;
  ai_entry_gate_ids: number[];
  daily_gate_ids: number[];
  excluded_gate_ids?: number[];
  direct_domains: string[];
  direct_bypass?: boolean;
  include_cloudflare_challenge?: boolean;
  summary_lines?: string[];
  changes_preview?: string[];
}

export interface ScenarioAdvisorResponse {
  scope?: string;
  user_id?: number;
  user_name?: string;
  override_mode?: ProxyMode | string;
  followers_count?: number;
  checklist?: ScenarioChecklistItem[];
  assets?: ScenarioAsset[];
  advice?: ScenarioAdvice[];
  recommended_plan?: ScenarioRecommendedPlan;
}

export interface ScenarioApplyRequest {
  ai_exit_id: number | null;
  ai_entry_gate_ids: number[];
  daily_gate_ids: number[];
  direct_domains: string[];
  direct_bypass?: boolean;
  include_cloudflare_challenge: boolean;
}

export interface ScenarioApplyResponse {
  ok: boolean;
  applied_changes?: string[];
}

export interface ScenarioDraft {
  aiExitId: number | null;
  aiEntryGateIds: number[];
  dailyGateIds: number[];
  directDomainsText: string;
  directBypass: boolean;
  includeCloudflareChallenge: boolean;
}

export function dedupeAssetBadges(
  roleLabel: string,
  badges?: readonly string[] | null,
): string[] {
  if (!Array.isArray(badges) || badges.length === 0) return [];
  const norm = (s: string) => s.replace(/\s+/g, "").toLowerCase();
  const normRole = norm(roleLabel);
  const seen = new Set<string>();
  const out: string[] = [];
  for (const raw of badges) {
    const label = asNonEmptyString(raw);
    if (!label) continue;
    const normLabel = norm(label);
    if (seen.has(normLabel)) continue;
    if (
      normRole &&
      (normLabel === normRole ||
        (normLabel.length >= 2 && normRole.includes(normLabel)) ||
        (normRole.length >= 2 && normLabel.includes(normRole)))
    ) {
      continue;
    }
    seen.add(normLabel);
    out.push(label);
  }
  return out;
}

export function formatScenarioBannerProgress({
  uid,
  scopeLabel,
  data,
  adviceCount,
}: {
  uid: number | null;
  scopeLabel: string;
  data: Pick<ScenarioAdvisorResponse, "user_name" | "override_mode" | "followers_count">;
  adviceCount: number;
}): string {
  const isSingleUser = typeof uid === "number" && Number.isInteger(uid) && uid > 0;
  const targetName = asNonEmptyString(data.user_name) ?? (asNonEmptyString(scopeLabel) || `用户 #${uid}`);
  const parts = isSingleUser
    ? [
        `正在为 ${targetName} 单独编排`,
        adviceCount > 0 ? `${adviceCount} 条建议` : null,
      ]
    : [
        data.override_mode ? `模式：${proxyModeLabel(data.override_mode)}` : null,
        typeof data.followers_count === "number" ? `${data.followers_count} 位跟随用户` : null,
        adviceCount > 0 ? `${adviceCount} 条建议` : null,
      ];
  const filtered = parts.filter(Boolean);
  return filtered.length > 0 ? filtered.join(" · ") : "推荐方案就绪，按需应用";
}

export interface FollowerStats {
  count: number;
  unknownCount: number;
  totalNonAdmin: number;
  known: boolean;
}

export const SCENARIO_AI_GROUP_NAME = "AI 专线";

function isPositiveInt(value: unknown): value is number {
  return typeof value === "number" && Number.isInteger(value) && value > 0;
}

/**
 * 归一化动态选择器出口 ID：仅保留正整数，去重并升序排列。
 */
export function normalizeSelectorExitIds(ids: readonly unknown[]): number[] {
  const unique = new Set<number>();
  for (const id of ids) {
    if (isPositiveInt(id)) unique.add(id);
  }
  return [...unique].sort((a, b) => a - b);
}

/**
 * 提取动态选择器组绑定的出口 ID（去重、升序）；非选择器对象或无合法 exit_ids 时返回空数组。
 */
export function selectorExitIds(
  group?: { selector?: { exit_ids?: unknown } | null } | null,
): number[] {
  const sel = group?.selector;
  if (!sel || typeof sel !== "object" || Array.isArray(sel)) return [];
  if (!Array.isArray(sel.exit_ids)) return [];
  return normalizeSelectorExitIds(sel.exit_ids);
}

/**
 * 判定分组是否为动态选择器组：仅当 selector 为非数组对象、exit_ids 为非空数组且全部元素为正整数时返回 true。
 */
export function isSelectorGroup(
  group?: { selector?: { exit_ids?: unknown } | null } | null,
): boolean {
  const sel = group?.selector;
  if (!sel || typeof sel !== "object" || Array.isArray(sel)) return false;
  if (!Array.isArray(sel.exit_ids) || sel.exit_ids.length === 0) return false;
  return sel.exit_ids.every(isPositiveInt);
}

export const PROXY_MODE_LABELS: Record<ProxyMode, string> = {
  global_owner: "全局共享",
  inherit: "跟随全局",
  custom: "已特调",
};

export const SCENARIO_ROLE_LABELS: Record<ScenarioAssetRole, string> = {
  ai_fixed_exit: "AI 固定落地",
  primary_entry: "主力入口",
  high_bandwidth: "大带宽线路",
  center_only: "仅中心接入",
  quota_protected: "流量保护",
  idle_cleanup: "闲置待清理",
};

export function normalizeProxyMode(mode?: string | null): ProxyMode | null {
  if (mode === "global_owner" || mode === "inherit" || mode === "custom") return mode;
  return null;
}

export function proxyModeLabel(mode?: string | null): string {
  const normalized = normalizeProxyMode(mode);
  return normalized ? PROXY_MODE_LABELS[normalized] : "未知";
}

export function proxyModeBadgeTone(mode?: string | null): "neutral" | "info" | "ok" {
  const normalized = normalizeProxyMode(mode);
  if (normalized === "custom") return "info";
  if (normalized === "global_owner") return "ok";
  return "neutral";
}

export function scenarioRoleLabel(role?: string | null): string {
  if (!role) return "未知角色";
  return (SCENARIO_ROLE_LABELS as Record<string, string>)[role] ?? role;
}

export function scenarioRoleTone(role?: string | null): "neutral" | "info" | "ok" | "warn" {
  if (role === "ai_fixed_exit" || role === "primary_entry") return "info";
  if (role === "high_bandwidth") return "ok";
  if (role === "quota_protected" || role === "idle_cleanup") return "warn";
  return "neutral";
}

export function countFollowers(
  users?: readonly { role?: string; proxy_mode?: string | null }[] | null,
): FollowerStats {
  if (!Array.isArray(users)) {
    return { count: 0, unknownCount: 0, totalNonAdmin: 0, known: false };
  }
  const nonAdmins = users.filter((u) => u && u.role !== "admin");
  if (nonAdmins.length === 0) {
    return { count: 0, unknownCount: 0, totalNonAdmin: 0, known: true };
  }
  let count = 0;
  let unknownCount = 0;
  for (const u of nonAdmins) {
    const mode = normalizeProxyMode(u.proxy_mode);
    if (mode === "inherit") count += 1;
    else if (mode === null) unknownCount += 1;
  }
  const known = unknownCount < nonAdmins.length;
  return { count, unknownCount, totalNonAdmin: nonAdmins.length, known };
}

export function formatGlobalScopeLabel(
  users?: readonly { role?: string; proxy_mode?: string | null }[] | null,
): string {
  const stats = countFollowers(users);
  if (!stats.known) return "全局共享（跟随人数未知）";
  return `全局共享（管理员 + ${stats.count} 位跟随用户）`;
}

export function checklistReadiness(
  checklist?: readonly ScenarioChecklistItem[] | null,
): { ready: number; total: number; missing: number; warn: number; known: boolean } {
  if (!Array.isArray(checklist) || checklist.length === 0) {
    return { ready: 0, total: 0, missing: 0, warn: 0, known: false };
  }
  let ready = 0;
  let missing = 0;
  let warn = 0;
  for (const item of checklist) {
    if (item.status === "ready") ready += 1;
    else if (item.status === "missing") missing += 1;
    else if (item.status === "warn") warn += 1;
  }
  return { ready, total: checklist.length, missing, warn, known: true };
}

export function scenarioAdvisorUrl(uid?: number | null): string {
  if (typeof uid === "number" && Number.isInteger(uid) && uid > 0) {
    return `/admin/scenario/advisor?user=${uid}`;
  }
  return "/admin/scenario/advisor";
}

export function scenarioApplyUrl(uid?: number | null): string {
  if (typeof uid === "number" && Number.isInteger(uid) && uid > 0) {
    return `/admin/scenario/apply?user=${uid}`;
  }
  return "/admin/scenario/apply";
}

// 域名标签遵循 RFC 1035/1123 常见规则，不允许协议、路径、端口、通配符或空白字符。
const DOMAIN_LABEL_RE = /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/;

export function isValidDomain(raw: string): boolean {
  const d = raw.trim().toLowerCase();
  if (!d || d.length > 253) return false;
  if (d.includes("://") || d.includes("/") || d.includes(":") || d.includes("*") || /\s/.test(d)) {
    return false;
  }
  const labels = d.split(".");
  if (labels.length < 2) return false;
  const tld = labels[labels.length - 1];
  if (!/^[a-z]{2,63}$/.test(tld)) return false;
  return labels.every((label) => DOMAIN_LABEL_RE.test(label));
}

export function parseAndValidateDomains(text: string): {
  domains: string[];
  invalid: string[];
  duplicates: string[];
} {
  const seen = new Set<string>();
  const duplicateSet = new Set<string>();
  const domains: string[] = [];
  const invalid: string[] = [];
  const tokens = text.split(/[\r\n,]+/);
  for (const raw of tokens) {
    const cleaned = raw.trim();
    if (!cleaned) continue;
    const normalized = cleaned.toLowerCase();
    if (!isValidDomain(normalized)) {
      invalid.push(cleaned);
      continue;
    }
    if (seen.has(normalized)) {
      duplicateSet.add(normalized);
      continue;
    }
    seen.add(normalized);
    domains.push(normalized);
  }
  return { domains, invalid, duplicates: [...duplicateSet] };
}

function normalizePositiveIds(ids?: readonly (number | null | undefined)[] | null): number[] {
  if (!Array.isArray(ids)) return [];
  const seen = new Set<number>();
  const out: number[] = [];
  for (const id of ids) {
    if (typeof id === "number" && Number.isInteger(id) && id > 0 && !seen.has(id)) {
      seen.add(id);
      out.push(id);
    }
  }
  return out;
}

export function planToDraft(plan?: Partial<ScenarioRecommendedPlan> | null): ScenarioDraft {
  const exitId =
    typeof plan?.ai_exit_id === "number" && Number.isInteger(plan.ai_exit_id) && plan.ai_exit_id > 0
      ? plan.ai_exit_id
      : null;
  const domains = Array.isArray(plan?.direct_domains)
    ? plan.direct_domains.map((d) => String(d).trim()).filter(Boolean)
    : [];
  return {
    aiExitId: exitId,
    aiEntryGateIds: normalizePositiveIds(plan?.ai_entry_gate_ids),
    dailyGateIds: normalizePositiveIds(plan?.daily_gate_ids),
    directDomainsText: domains.join("\n"),
    directBypass: Boolean(plan?.direct_bypass),
    includeCloudflareChallenge:
      typeof plan?.include_cloudflare_challenge === "boolean"
        ? plan.include_cloudflare_challenge
        : true,
  };
}

export function buildScenarioApplyPayload(draft: ScenarioDraft): {
  payload: ScenarioApplyRequest;
  invalid: string[];
  duplicates: string[];
} {
  const { domains, invalid, duplicates } = parseAndValidateDomains(draft.directDomainsText);
  const aiExitId =
    typeof draft.aiExitId === "number" && Number.isInteger(draft.aiExitId) && draft.aiExitId > 0
      ? draft.aiExitId
      : null;
  return {
    payload: {
      ai_exit_id: aiExitId,
      ai_entry_gate_ids: normalizePositiveIds(draft.aiEntryGateIds),
      daily_gate_ids: normalizePositiveIds(draft.dailyGateIds),
      direct_domains: domains,
      direct_bypass: Boolean(draft.directBypass),
      include_cloudflare_challenge:
        typeof draft.includeCloudflareChallenge === "boolean"
          ? draft.includeCloudflareChallenge
          : true,
    },
    invalid,
    duplicates,
  };
}


function asNonEmptyString(value: unknown): string | null {
  return typeof value === "string" && value.trim() !== "" ? value.trim() : null;
}
