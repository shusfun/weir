// IP 定位库与国家数据分发包状态、刷新结果分类与常驻状态入口。
import { useEffect } from "react";
import { Button, Notice, StatusLamp } from "@weir/ui";
import { RefreshCw } from "lucide-react";
import { SEARCH_ANCHOR_ATTR, observeSearchAnchor } from "../lib/search-anchor";

const GEO_DATA_ANCHOR = "geoip";

export interface GeoDataInfo {
  ready: boolean;
  manifest_ready: boolean;
  manifest_error?: string;
  error?: string;
  built?: string;
  fetched?: string;
}

export interface GeoRefreshReply {
  ready: boolean;
  manifest_ready: boolean;
  manifest_error?: string;
  built?: string;
  fetched?: string;
  error: string;
  in_progress: boolean;
}

export interface GeoDataEvaluation {
  state: "ready" | "unready" | "unknown";
  label: string;
  tone: "ok" | "warn" | "unknown";
  dbReady: boolean;
  manifestReady: boolean;
  alertNeeded: boolean;
  dbAlert: string;
  manifestAlert: string;
  timeText: string;
}

export interface GeoRefreshOutcome {
  tone: "ok" | "warn" | "bad";
  title: string;
  description?: string;
  shouldReload: boolean;
}

export function canRefreshGeoData(admin: boolean, isDemo: boolean): boolean {
  return admin && !isDemo;
}

function formatGeoTime(raw?: string): string {
  if (!raw || !raw.trim()) return "";
  const ts = Date.parse(raw);
  if (!Number.isFinite(ts)) return "";
  return new Date(ts).toLocaleString("zh-CN", {
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
    hour12: false,
  });
}

export function evaluateGeoDataStatus(geo?: GeoDataInfo | null): GeoDataEvaluation {
  if (!geo) {
    return {
      state: "unknown",
      label: "未知",
      tone: "unknown",
      dbReady: false,
      manifestReady: false,
      alertNeeded: true,
      dbAlert: "IP 定位库状态未知",
      manifestAlert: "",
      timeText: "",
    };
  }
  const dbReady = geo.ready === true;
  const manifestReady = geo.manifest_ready === true;
  const dbErr = geo.error?.trim() || "未知原因";
  const manifestErr = geo.manifest_error?.trim() || "未知原因";
  const built = formatGeoTime(geo.built);
  const fetched = formatGeoTime(geo.fetched);
  const timeText = [built ? `构建 ${built}` : "", fetched ? `拉取 ${fetched}` : ""]
    .filter(Boolean)
    .join(" · ");
  const dbAlert = dbReady ? "" : `IP 定位库未就绪：${dbErr}`;
  const manifestAlert = manifestReady
    ? ""
    : `国家数据分发包未就绪：${manifestErr}，VPS 侧国家规则会受影响`;
  const alertNeeded = !dbReady || !manifestReady;
  return {
    state: alertNeeded ? "unready" : "ready",
    label: alertNeeded ? "未就绪" : "已就绪",
    tone: alertNeeded ? "warn" : "ok",
    dbReady,
    manifestReady,
    alertNeeded,
    dbAlert,
    manifestAlert,
    timeText,
  };
}

export function classifyGeoRefreshOutcome(res: GeoRefreshReply): GeoRefreshOutcome {
  if (res.in_progress) {
    return {
      tone: "warn",
      title: "正在刷新国家数据",
      description: "后台正在更新 IP 定位库与分发包，请稍候再看。",
      shouldReload: false,
    };
  }
  const ev = evaluateGeoDataStatus(res);
  if (!ev.alertNeeded) {
    return {
      tone: "ok",
      title: "国家数据已就绪",
      description: ev.timeText || undefined,
      shouldReload: true,
    };
  }
  const details = [ev.dbAlert, ev.manifestAlert].filter(Boolean);
  return {
    tone: "bad",
    title: "刷新国家数据失败",
    description: details.join("；") || res.error?.trim() || "国家数据仍未就绪",
    shouldReload: true,
  };
}

export function GeoDataStatus({
  geo,
  admin,
  isDemo,
  refreshing,
  onRefresh,
}: {
  geo?: GeoDataInfo | null;
  admin: boolean;
  isDemo: boolean;
  refreshing: boolean;
  onRefresh: () => void;
}) {
  useEffect(() => {
    if (!admin) return;
    return observeSearchAnchor(GEO_DATA_ANCHOR);
  }, [admin]);
  if (!admin) return null;
  const ev = evaluateGeoDataStatus(geo);
  const canRefresh = canRefreshGeoData(admin, isDemo);
  return (
    <div
      id={GEO_DATA_ANCHOR}
      {...{ [SEARCH_ANCHOR_ATTR]: GEO_DATA_ANCHOR }}
      className="flex min-w-0 max-w-full flex-wrap items-center gap-x-[var(--weir-gap-7)] gap-y-[var(--weir-gap-5)] text-fine text-[var(--weir-ink-2)]"
      aria-label="IP 定位 / 国家数据状态"
    >
      <span className="inline-flex min-w-0 items-center gap-[var(--weir-gap-5)]">
        <StatusLamp size="sm" tone={ev.tone} label={`国家数据${ev.label}`} />
        <span className="whitespace-nowrap">IP 定位 / 国家数据</span>
        <span
          className={
            ev.state === "ready"
              ? "whitespace-nowrap text-[var(--weir-ink-2)]"
              : "whitespace-nowrap font-medium text-[var(--weir-ink)]"
          }
        >
          {ev.label}
        </span>
      </span>
      {ev.timeText && (
        <span className="min-w-0 truncate font-[family-name:var(--weir-mono)] text-[var(--weir-ink-2)] tabular-nums">
          {ev.timeText}
        </span>
      )}
      {canRefresh && (
        <Button
          size="xs"
          variant="outline"
          busy={refreshing}
          busyText="刷新中…"
          disabled={refreshing}
          onClick={onRefresh}
        >
          <RefreshCw aria-hidden />
          刷新
        </Button>
      )}
    </div>
  );
}

export function GeoDataAlert({
  geo,
  admin,
  isDemo,
  refreshing,
  onRefresh,
}: {
  geo?: GeoDataInfo | null;
  admin: boolean;
  isDemo: boolean;
  refreshing: boolean;
  onRefresh: () => void;
}) {
  const ev = evaluateGeoDataStatus(geo);
  if (!ev.alertNeeded) return null;
  if (!admin) {
    return (
      <Notice tone="warn">
        <div className="flex flex-wrap items-center gap-[var(--weir-gap-7)]">
          <StatusLamp size="sm" tone="unknown" label="国家数据状态未知" />
          <span>国家数据暂不可用（状态未知）</span>
        </div>
      </Notice>
    );
  }
  const canRefresh = canRefreshGeoData(admin, isDemo);
  return (
    <Notice tone="warn">
      <div className="flex flex-wrap items-center justify-between gap-[var(--weir-gap-9)]">
        <div className="stack-tight min-w-0 flex-1">
          {ev.dbAlert && <span className="break-keep [overflow-wrap:anywhere]">{ev.dbAlert}</span>}
          {ev.manifestAlert && <span className="break-keep [overflow-wrap:anywhere]">{ev.manifestAlert}</span>}
        </div>
        {canRefresh && (
          <Button
            size="sm"
            variant="outline"
            busy={refreshing}
            busyText="正在刷新…"
            disabled={refreshing}
            onClick={onRefresh}
          >
            <RefreshCw aria-hidden />
            刷新国家数据
          </Button>
        )}
      </div>
    </Notice>
  );
}
