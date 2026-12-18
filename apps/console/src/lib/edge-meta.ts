// CF 优选候选元数据唯一真源：统一收口候选五态中文标签与色调、状态迁移原因、来源枚举及探活原因摘要，
// 避免在 edge-pools、node-detail-page、node-test 中重复定义或向界面外露原始英文枚举。
import type { EdgeCandidateState, EdgeFeedFormat } from "./models";

export const EDGE_CANDIDATE_STATES: readonly EdgeCandidateState[] = [
  "proposed",
  "shadow",
  "active",
  "quarantined",
  "retired",
] as const;

export interface CandidateStateMeta {
  label: string;
  tone: "ok" | "info" | "warn" | "bad" | "neutral";
  lamp: "ok" | "info" | "warn" | "bad" | "off";
}

export const candidateStateMeta: Record<EdgeCandidateState, CandidateStateMeta> = {
  proposed: { label: "待验证", tone: "neutral", lamp: "off" },
  shadow: { label: "灰度", tone: "info", lamp: "info" },
  active: { label: "启用", tone: "ok", lamp: "ok" },
  quarantined: { label: "已隔离", tone: "warn", lamp: "warn" },
  retired: { label: "已退役", tone: "neutral", lamp: "off" },
};

const UNKNOWN_STATE_META: CandidateStateMeta = {
  label: "未知",
  tone: "neutral",
  lamp: "off",
};

export function getCandidateStateMeta(state?: string | null): CandidateStateMeta {
  if (!state) return UNKNOWN_STATE_META;
  return Object.prototype.hasOwnProperty.call(candidateStateMeta, state)
    ? candidateStateMeta[state as EdgeCandidateState]
    : UNKNOWN_STATE_META;
}

export const allowedCandidateTransitions: Record<EdgeCandidateState, readonly EdgeCandidateState[]> = {
  proposed: ["shadow", "active", "retired"],
  shadow: ["active", "quarantined", "retired"],
  active: ["shadow", "quarantined", "retired"],
  quarantined: ["shadow", "active", "retired"],
  retired: ["shadow"],
};

export const transitionActionLabel: Record<EdgeCandidateState, string> = {
  proposed: "待验证",
  shadow: "转灰度",
  active: "启用",
  quarantined: "隔离",
  retired: "退役",
};

const EDGE_SOURCE_LABELS: Record<string, string> = {
  manual: "手动添加",
  draft: "AI 草稿",
  migration: "迁移导入",
  feed: "优选源同步",
  import: "批量导入",
};

export function formatEdgeSource(source?: string | null): string {
  const key = (source ?? "").trim().toLowerCase();
  if (!key) return "未知";
  return Object.prototype.hasOwnProperty.call(EDGE_SOURCE_LABELS, key)
    ? EDGE_SOURCE_LABELS[key]
    : "未知";
}

const EDGE_STATE_REASON_LABELS: Record<string, string> = {
  auto_promote_healthy: "自动晋升（观测健康）",
  auto_promote_replacement: "自动晋升（替补空缺）",
  auto_quarantine_low_reachability: "自动隔离（可达率过低）",
  auto_quarantine_high_err_rate: "自动隔离（错误率过高）",
  auto_quarantine_low_goodput: "自动隔离（有效吞吐过低）",
  auto_adopt_probed: "自动采纳（探活通过）",
  feed_stale_retired: "优选源过期退役",
  import: "批量导入",
  route_pending: "等待路由就绪",
  created: "初始创建",
  rollback: "回滚恢复",
};

const DRAFT_ACTION_LABELS: Record<string, string> = {
  promote: "AI 草稿晋升为启用",
  active: "AI 草稿晋升为启用",
  shadow: "AI 草稿转入灰度",
  quarantine: "AI 草稿隔离",
  quarantined: "AI 草稿隔离",
  retire: "AI 草稿退役",
  retired: "AI 草稿退役",
  add: "AI 草稿新增",
  create: "AI 草稿新增",
  rollback: "AI 草稿回滚",
};

export function formatEdgeStateReason(reason?: string | null): string {
  const raw = (reason ?? "").trim();
  if (!raw) return "未知";
  if (Object.prototype.hasOwnProperty.call(EDGE_STATE_REASON_LABELS, raw)) {
    return EDGE_STATE_REASON_LABELS[raw];
  }
  if (raw.startsWith("console:")) {
    const target = raw.slice("console:".length).trim();
    if (target && Object.prototype.hasOwnProperty.call(candidateStateMeta, target)) {
      return `控制台切换为${candidateStateMeta[target as EdgeCandidateState].label}`;
    }
    return "控制台手动调整";
  }
  if (raw.startsWith("draft:")) {
    const action = raw.slice("draft:".length).trim().toLowerCase();
    if (action && Object.prototype.hasOwnProperty.call(DRAFT_ACTION_LABELS, action)) {
      return DRAFT_ACTION_LABELS[action];
    }
    return "AI 草稿变更";
  }
  if (raw.startsWith("feed:")) {
    const feedName = raw.slice("feed:".length).trim();
    return feedName ? `优选源：${feedName}` : "优选源同步";
  }
  return "未知";
}

export const EDGE_FEED_FORMAT_LABELS: Record<EdgeFeedFormat, string> = {
  auto: "自动识别",
  text: "纯文本列表",
  cfst_csv: "CFST CSV",
  json: "JSON 列表",
};

export function formatEdgeFeedStatus(status?: string | null): {
  label: string;
  tone: "ok" | "bad" | "neutral";
  lamp: "ok" | "bad" | "unknown";
} {
  const s = (status ?? "").trim().toLowerCase();
  if (s === "ok") return { label: "同步成功", tone: "ok", lamp: "ok" };
  if (s === "error") return { label: "同步失败", tone: "bad", lamp: "bad" };
  return { label: "未知", tone: "neutral", lamp: "unknown" };
}

// 对原始探活原因（probe_why）做可读收敛与截断：保留完整原因到 title，表格与行内只展示紧凑可读的一句结论。
export function summarizeProbeWhy(raw?: string | null): { short: string; full: string } {
  const full = (raw ?? "").replace(/\s+/g, " ").trim();
  if (!full) return { short: "", full: "" };
  const firstLine = full.split(/[;\n]/)[0]?.trim() || full;
  let readable = firstLine
    .replace(/^dial tcp [^:]+:\d+:\s*/i, "TCP 建连失败：")
    .replace(/i\/o timeout/i, "连接超时")
    .replace(/connection refused/i, "目标端口拒绝连接")
    .replace(/connection reset by peer/i, "连接被对端重置")
    .replace(/context deadline exceeded/i, "探测超时")
    .replace(/unexpected EOF/i, "连接意外断开");
  const chars = Array.from(readable);
  if (chars.length > 56) {
    readable = chars.slice(0, 55).join("") + "…";
  }
  return { short: readable, full };
}

const EDGE_DIRECT_WARNING_LABELS: Record<string, string> = {
  edge_direct_root_path_skipped:
    "当前节点原路径为 /，已在节点粒度跳过 Edge+Direct 直连路由以避免与伪装站点冲突；请改为非根路径，不影响同 VPS 其他节点。",
};

export function formatEdgeDirectWarning(code?: string | null): string {
  const raw = (code ?? "").trim();
  if (!raw) return "";
  if (Object.prototype.hasOwnProperty.call(EDGE_DIRECT_WARNING_LABELS, raw)) {
    return EDGE_DIRECT_WARNING_LABELS[raw];
  }
  return raw;
}
