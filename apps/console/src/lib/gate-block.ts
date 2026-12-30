// 节点继承 Gate 阻断各档位文案与色调的唯一真源（零运行时依赖）。
import type { LampTone } from "@weir/ui";
import type { GateBlock } from "./objects-core.ts";

export interface GateBlockBadgeSpec {
  variant: "soft" | "outline";
  tone: "neutral" | "ok" | "warn" | "bad" | "info";
  className?: string;
}

export interface GateBlockMeta {
  label: string;
  tone: Exclude<LampTone, "active">;
  controlLabel: string;
  defaultReason: string;
  showReason: boolean;
  attention: boolean;
  badge: GateBlockBadgeSpec;
  lampClassName?: string;
}

// 未知阻断档必须可辨且进入「需要注意」，绝不与正常节点混同。
const UNKNOWN_GATE_BLOCK_BADGE: GateBlockBadgeSpec = {
  variant: "outline",
  tone: "neutral",
  className: "border-dashed border-[var(--weir-warn)] text-[var(--weir-ink-2)]",
};

// pending / restart_window 属进行中中性态（info），绝不标成离线。
// 七档徽标与引用灯分别共用「浅底/实心圆点、实线描边/空心实线环、虚线描边/空心虚线环 + 语义色」，确保同类含义不同档位均可区分。
export const GATE_BLOCK_META: Record<GateBlock, GateBlockMeta> = {
  offline: {
    label: "VPS 离线",
    tone: "warn",
    controlLabel: "所属 VPS 离线",
    defaultReason: "暂无法连接或实测",
    showReason: true,
    attention: true,
    badge: { variant: "soft", tone: "warn" },
  },
  unreported: {
    label: "VPS 未上报",
    tone: "warn",
    controlLabel: "所属 VPS 未上报",
    defaultReason: "尚未上报心跳，暂无法确认状态",
    showReason: true,
    attention: true,
    badge: {
      variant: "outline",
      tone: "neutral",
      className: "border-dashed border-[var(--weir-warn)] text-[var(--weir-warn-ink)]",
    },
    lampClassName: "border border-dashed border-[var(--weir-warn)] bg-transparent",
  },
  revoked: {
    label: "VPS 已撤销",
    tone: "off",
    controlLabel: "所属 VPS 已撤销",
    defaultReason: "身份失效，不能再获取配置",
    showReason: true,
    attention: true,
    badge: {
      variant: "outline",
      tone: "neutral",
      className: "border-[var(--weir-bad)] text-[var(--weir-bad-ink)]",
    },
    lampClassName: "border-[var(--weir-bad)]",
  },
  deleted: {
    label: "VPS 已删除",
    tone: "off",
    controlLabel: "所属 VPS 已删除",
    defaultReason: "所属 VPS 已删除",
    showReason: true,
    attention: true,
    badge: {
      variant: "outline",
      tone: "neutral",
      className: "border-dashed border-[var(--weir-line)] text-[var(--weir-ink-2)]",
    },
    lampClassName: "border-dashed border-[var(--weir-line)]",
  },
  failed: {
    label: "VPS 应用失败",
    tone: "bad",
    controlLabel: "所属 VPS 应用失败",
    defaultReason: "最新配置未生效，请查看回执原因",
    showReason: true,
    attention: true,
    badge: { variant: "soft", tone: "bad" },
  },
  pending: {
    label: "VPS 待生效",
    tone: "info",
    controlLabel: "所属 VPS 待生效",
    defaultReason: "配置已更新，等待应用回执",
    showReason: true,
    attention: false,
    badge: { variant: "soft", tone: "info" },
  },
  restart_window: {
    label: "VPS 待低峰生效",
    tone: "info",
    controlLabel: "所属 VPS 待低峰生效",
    defaultReason: "正在等待低峰维护窗口重启生效",
    showReason: true,
    attention: false,
    badge: {
      variant: "outline",
      tone: "neutral",
      className: "border-dashed border-[var(--weir-info)] text-[var(--weir-info-ink)]",
    },
    lampClassName: "border border-dashed border-[var(--weir-info)] bg-transparent",
  },
};

export function getGateBlockMeta(block?: string): GateBlockMeta | undefined {
  if (!block) return undefined;
  return Object.prototype.hasOwnProperty.call(GATE_BLOCK_META, block)
    ? GATE_BLOCK_META[block as GateBlock]
    : undefined;
}

export function getGateBlockBadge(block?: string): GateBlockBadgeSpec | undefined {
  if (!block) return undefined;
  const meta = getGateBlockMeta(block);
  return meta ? meta.badge : UNKNOWN_GATE_BLOCK_BADGE;
}

export function getGateBlockLampClass(block?: string): string | undefined {
  return getGateBlockMeta(block)?.lampClassName;
}

function gateBlockTierWord(block?: string): string | undefined {
  const meta = getGateBlockMeta(block);
  if (!meta) return undefined;
  return meta.label.replace(/^VPS\s+/, "").trim();
}

function stripRedundantGateBlockPrefix(text: string): string {
  return text.trim().replace(/^(?:所属\s*)?VPS\s+/, "").trim();
}

/** 判断文本是否仅重复了该阻断档位的标签（如「已删除」「VPS 已删除」「已删除 VPS」）。 */
export function isRedundantGateBlockText(block: string | undefined, text: string | undefined): boolean {
  const tierWord = gateBlockTierWord(block);
  if (!tierWord || !text) return false;
  const stripped = stripRedundantGateBlockPrefix(text);
  return stripped === "" || stripped === tierWord || stripped === `${tierWord} VPS`;
}

export function isGateBlockAttention(block?: string): boolean {
  if (!block) return false;
  const meta = getGateBlockMeta(block);
  // 未知阻断档必须进入「需要注意」，避免被静默归入正常组。
  return meta ? meta.attention : true;
}

export function resolveNodeGateBlock(
  n: { enabled: boolean; object_state?: { gate_block?: string } },
  g?: {
    status?: string;
    online?: boolean;
    last_seen_at?: string | null;
    object_state?: { gate_block?: string };
  },
): string | undefined {
  if (!n.enabled) return undefined;
  if (g && g.status === "revoked") return "revoked";
  if (n.object_state?.gate_block) return n.object_state.gate_block;
  if (g?.object_state?.gate_block === "unreported") return "unreported";
  if (g && !g.online) {
    if (g.last_seen_at === null || (typeof g.last_seen_at === "string" && g.last_seen_at.trim() === "")) {
      return "unreported";
    }
    return "offline";
  }
  return undefined;
}

export function shouldShowGateBlockReason(block?: string): boolean {
  if (!block) return false;
  const meta = getGateBlockMeta(block);
  // 未知阻断档必须显示原因（含原文）并标为未知，不得静默隐藏。
  return meta ? meta.showReason : true;
}

export function formatGateBlockReason(block: string, reason?: string): string {
  const meta = getGateBlockMeta(block);
  const trimmedReason = reason?.trim() || "";
  if (meta) {
    const candidate = stripRedundantGateBlockPrefix(trimmedReason || meta.defaultReason);
    if (isRedundantGateBlockText(block, candidate)) return "";
    return candidate;
  }
  const raw = block.trim() || "空";
  if (!trimmedReason) return `未知阻断状态：${raw}`;
  return trimmedReason.includes(raw) ? trimmedReason : `${trimmedReason}（${raw}）`;
}

export function gateBlockStatus(block: string, reason?: string): [string, Exclude<LampTone, "active">, string] {
  const meta = getGateBlockMeta(block);
  if (!meta) {
    return ["VPS 状态未知", "unknown", reason || "所属 VPS 返回了未知阻断状态"];
  }
  return [meta.label, meta.tone, reason || meta.defaultReason];
}
