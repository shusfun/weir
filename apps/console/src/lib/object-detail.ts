// 对象详情与旧链接重定向纯函数：供组件复用并可直接用 node --test 校验边界与脏值。
import type { ObjectContextData, ObjectContextRouteChain } from "./objects-core";

export function formatByteRate(bps: number | null | undefined): string | null {
  if (typeof bps !== "number" || !Number.isFinite(bps) || bps < 0) return null;
  if (bps === 0) return "0 B/s";
  const units = ["B/s", "KiB/s", "MiB/s", "GiB/s", "TiB/s"];
  const power = Math.min(units.length - 1, Math.max(0, Math.floor(Math.log(Math.max(1, bps)) / Math.log(1024))));
  const value = bps / 1024 ** power;
  return `${value >= 100 || power === 0 ? Math.round(value) : value.toFixed(1)} ${units[power]}`;
}

export interface UserLiveUsageRow {
  key: string;
  client: string;
  route: ObjectContextRouteChain;
  conns: number | null;
  rateBps: number | null;
  rateLabel: string;
}

export interface UserLiveUsageSummary {
  state: "unknown" | "idle" | "active";
  conns: number | null;
  totalRateBps: number | null;
  summaryText: string;
  rows: UserLiveUsageRow[];
}

export function summarizeUserLiveUsage(ctx: ObjectContextData | null | undefined): UserLiveUsageSummary {
  if (!ctx) {
    return {
      state: "unknown",
      conns: null,
      totalRateBps: null,
      summaryText: "连接数未知 · 速率未知",
      rows: [],
    };
  }

  const rawConns = ctx.live?.conns;
  const conns = typeof rawConns === "number" && Number.isFinite(rawConns) && rawConns >= 0 ? Math.floor(rawConns) : null;
  const rawUp = ctx.live?.rate_up;
  const rawDown = ctx.live?.rate_down;
  const up = typeof rawUp === "number" && Number.isFinite(rawUp) && rawUp >= 0 ? rawUp : null;
  const down = typeof rawDown === "number" && Number.isFinite(rawDown) && rawDown >= 0 ? rawDown : null;

  const routeChain = Array.isArray(ctx.route_chain) ? ctx.route_chain : [];
  const allRows: UserLiveUsageRow[] = routeChain.map((rc, idx) => {
    const rawRowConns = (rc as ObjectContextRouteChain & { conns?: number | null }).conns;
    const rowConns = typeof rawRowConns === "number" && Number.isFinite(rawRowConns) && rawRowConns >= 0 ? Math.floor(rawRowConns) : null;
    const rateBps = typeof rc.rate === "number" && Number.isFinite(rc.rate) && rc.rate >= 0 ? rc.rate : null;
    const rateLabel = formatByteRate(rateBps) ?? "速率未知";
    const key = `${rc.client || "client"}:${rc.node?.key ?? rc.node?.id ?? idx}:${rc.exit?.key ?? rc.exit?.id ?? "direct"}:${idx}`;
    return {
      key,
      client: rc.client || "客户端未知",
      route: rc,
      conns: rowConns,
      rateBps,
      rateLabel,
    };
  });

  // 只列真实活跃链路（conns > 0 或 rate > 0；无连接数且速率未知时仅在整体未明确为 0 连接下保留，兼容中心 geo 快照口径）
  const rows = allRows.filter((r) => {
    if (r.conns !== null && r.conns > 0) return true;
    if (r.rateBps !== null && r.rateBps > 0) return true;
    if (r.conns === null && r.rateBps === null && conns !== 0) return true;
    return false;
  });

  let totalRateBps: number | null = null;
  if (up !== null || down !== null) {
    totalRateBps = (up ?? 0) + (down ?? 0);
  } else {
    const knownRates = allRows.map((r) => r.rateBps).filter((v): v is number => v !== null);
    if (knownRates.length > 0) {
      totalRateBps = knownRates.reduce((acc, v) => acc + v, 0);
    }
  }

  const effectiveConns = conns ?? (rows.length > 0 ? rows.length : null);
  const rateText = formatByteRate(totalRateBps);
  const connPart = effectiveConns === null ? "连接数未知" : `${effectiveConns} 条连接`;
  const ratePart = rateText ?? "速率未知";
  const summaryText = `${connPart} · ${ratePart}`;

  if (rows.length > 0 || (effectiveConns !== null && effectiveConns > 0) || (totalRateBps !== null && totalRateBps > 0)) {
    return { state: "active", conns: effectiveConns, totalRateBps, summaryText, rows };
  }
  if (effectiveConns === 0 || totalRateBps === 0) {
    return { state: "idle", conns: effectiveConns, totalRateBps, summaryText, rows };
  }
  return { state: "unknown", conns: null, totalRateBps, summaryText, rows };
}

export function buildObjectRedirectSearch(
  search: string | URLSearchParams,
  id: string | null | undefined,
  param: string,
  section?: string,
): string {
  const next = new URLSearchParams(typeof search === "string" ? search : search.toString());
  const oldTab = next.get("tab");
  if (oldTab && !next.has("detail_tab")) {
    next.set("detail_tab", oldTab);
  }
  next.delete("tab");
  if (section) {
    next.set("tab", section);
  }
  const cleanId = (id ?? "").trim();
  if (cleanId) {
    next.set(param, cleanId);
  } else {
    next.delete(param);
  }
  return next.toString();
}

export interface CatalogReachSummary {
  controlText: string;
  probeText: string;
  probeTone: "ok" | "bad" | "unknown";
}

// 诚实区分「控制通道状态」与「实测可达」，绝不根据在线/已启用推断实测可达。
export function classifyCatalogReach(item: {
  kind: string;
  state: { status: string; blocked_by_gate?: boolean };
}): CatalogReachSummary {
  const st = item.state?.status ?? "unknown";
  const controlText = item.state?.blocked_by_gate
    ? "所属入口离线"
    : st === "disabled"
      ? "已停用"
      : st === "offline"
        ? "控制通道离线"
        : st === "ok" || st === "idle" || st === "pending"
          ? "已授权 · 查看实时通道"
          : "控制通道未知";
  if (st === "failed" || st === "bad" || st === "down") {
    return { controlText, probeText: "实测异常", probeTone: "bad" };
  }
  return { controlText, probeText: "打开详情查看实测", probeTone: "unknown" };
}
