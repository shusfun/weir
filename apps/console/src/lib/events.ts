// 控制台事件流（/api/v1/me/events）：每个标签页一条连接，推后台任务、全站 nudge 失效提示与 VPS 实时遥测，代替高频轮询。
// 中心每 15 秒推一次 ping、每条连接最多 2 分钟；浏览器重连时带上最后的事件编号，只补发之后的变化。
// 服务端（或反代）回了非 200 时 EventSource 会永久关闭，这里按退避自己重建；35 秒没收到任何消息就当作断开（半开的连接不会报错）。
// 断开期间页面退回保底轮询（见 live.ts）；重连后 hello 说要重新读取（中心重启过）时，关键状态重新读取；切回可见标签页时立刻核查连接并补拉。
import type { Gate, GateHost, GateTrafficView } from "./core";
import { isAwaited, putJob, type Job } from "./jobs";
import { setLastLiveEventAt, setLive } from "./live";
import { queryClient } from "./query";
import { parseEventJson } from "./sse";

type OrphanHandler = (j: Job) => void;

type TelemetryItem = {
  gate_id: number;
  online: boolean;
  last_seen_at?: string | null;
  cpu?: number | null;
  mem_used?: number | null;
  mem_total?: number | null;
  swap_used?: number | null;
  swap_total?: number | null;
  disk_used?: number | null;
  disk_total?: number | null;
  load1?: number | null;
  cpu_steal?: number | null;
  net_rx_bps?: number | null;
  net_tx_bps?: number | null;
  tcp_conns?: number | null;
  udp_conns?: number | null;
  traffic_used?: number | null;
};

let es: EventSource | null = null;
let lastId = "";
let heardAt = 0;
let wait = 2000;
let retry: ReturnType<typeof setTimeout> | undefined;
let watchdog: ReturnType<typeof setInterval> | undefined;
let nudgeTimer: ReturnType<typeof setTimeout> | undefined;
let me = 0;
let orphan: OrphanHandler | null = null;
// 本标签页见过在运行的任务：结束时没人在等（刷新过页面、关掉了窗口），由 onOrphan 提示结果
const seenRunning = new Set<string>();
const pendingNudgeKeys = new Map<string, readonly unknown[]>();

const NUDGE_DEBOUNCE_MS = 300;

const NUDGE_TARGETS: Record<string, readonly (readonly unknown[])[]> = {
  gate: [["gates"], ["observe-gates"], ["gate"], ["gate-archives"], ["gate-history"], ["gate-rates"], ["assets", "summary"], ["nodes"], ["node"], ["node-choices"], ["local-gate"], ["center-origin"], ["gate-traffic"], ["topology"], ["linkmap"], ["ops-hotspots"], ["observe-system-health"], ["browser-test-config"]],
  sync: [["sync-status"], ["gates"], ["nodes"], ["node"], ["node-choices"], ["links"], ["link-stats"], ["proxy"]],
  exits: [["exits"], ["nodes"], ["node"], ["proxy"], ["routes"], ["chains"], ["pending-exits"], ["assets", "summary"]],
  "pending-exits": [["pending-exits"], ["exits"], ["nodes"], ["proxy"], ["chains"]],
  retention: [["retention-policy"]],
  notices: [["notices"], ["global-announcement"], ["traffic-leaks"], ["assets", "summary"]],
  defense: [["defense-events"], ["defense-blocks"], ["protection-actions"], ["protection-policy"], ["observe-observations"], ["observe-analyses"]],
  laya: [["laya"], ["laya-hosting"], ["laya-targets"], ["gate-laya"], ["observe-observations"], ["observe-analyses"], ["observe-observation-days"]],
  rollout: [["rollout-gate"], ["rollout-kernel"], ["gates"]],
  update: [["self-update-status"]],
  dsh: [["dsh"], ["ai-drafts"]],
  drafts: [["ai-drafts"], ["ops-records"]],
  pairing: [["pairing"], ["gates"], ["nodes"], ["node"], ["local-gate"]],
  "ops-records": [["ops-records"], ["observe-tasks"], ["observe-task-statistics"], ["observe-subscription-runs"], ["observe-system-health"], ["ops-hotspots"]],
  redemptions: [["me-redemptions"], ["access-codes"], ["me-subscription"], ["me-nodes"], ["me-links"], ["links"]],
  me: [["me"], ["self-account"], ["me-subscription"], ["me-nodes"], ["me-links"], ["links"], ["link-stats"], ["proxy"], ["self-sessions"], ["node-choices"]],
};

function queueNudgeKeys(keys: readonly (readonly unknown[])[]) {
  for (const key of keys) {
    pendingNudgeKeys.set(JSON.stringify(key), key);
  }
  if (nudgeTimer) clearTimeout(nudgeTimer);
  nudgeTimer = setTimeout(() => {
    nudgeTimer = undefined;
    const batch = [...pendingNudgeKeys.values()];
    pendingNudgeKeys.clear();
    for (const queryKey of batch) {
      void queryClient.invalidateQueries({ queryKey });
    }
  }, NUDGE_DEBOUNCE_MS);
}

function mergeTelemetryHost(prev: GateHost | null | undefined, item: TelemetryItem): GateHost {
  const base: GateHost = prev ? { ...prev } : {};
  const health = base.health ? { ...base.health } : {};
  if (typeof item.last_seen_at === "string" && item.last_seen_at) base.observed_at = item.last_seen_at;
  if (item.cpu !== undefined) base.cpu_percent = item.cpu ?? undefined;
  if (item.mem_used !== undefined) base.mem_used = item.mem_used ?? undefined;
  if (item.mem_total !== undefined) base.mem_total = item.mem_total ?? undefined;
  if (item.swap_used !== undefined) base.swap_used = item.swap_used;
  if (item.swap_total !== undefined) base.swap_total = item.swap_total;
  if (item.disk_used !== undefined) base.disk_used = item.disk_used ?? undefined;
  if (item.disk_total !== undefined) base.disk_total = item.disk_total ?? undefined;
  if (item.load1 !== undefined) base.load1 = item.load1 ?? undefined;
  if (item.net_rx_bps !== undefined) base.net_rx_bps = item.net_rx_bps;
  if (item.net_tx_bps !== undefined) base.net_tx_bps = item.net_tx_bps;
  if (item.tcp_conns !== undefined) base.tcp_conns = item.tcp_conns;
  if (item.udp_conns !== undefined) base.udp_conns = item.udp_conns;
  if (item.cpu_steal !== undefined) health.cpu_steal = item.cpu_steal ?? undefined;
  if (Object.keys(health).length > 0 || base.health !== undefined) {
    base.health = health;
  }
  return base;
}

const GATE_OFFLINE_THRESHOLD_MS = 90_000;

function mergeGateTelemetry(gate: Gate, item: TelemetryItem): Gate {
  const itemSeenMs = typeof item.last_seen_at === "string" && item.last_seen_at ? Date.parse(item.last_seen_at) : NaN;
  const gateSeenMs = typeof gate.last_seen_at === "string" && gate.last_seen_at ? Date.parse(gate.last_seen_at) : NaN;
  // 丢弃比当前快照更旧的遥测帧（如 SSE 重连重放的历史缓存），避免把离线状态误覆盖为在线。
  if (Number.isFinite(itemSeenMs) && Number.isFinite(gateSeenMs) && itemSeenMs < gateSeenMs) {
    return gate;
  }
  const effectiveOnline = item.online && (!Number.isFinite(itemSeenMs) || Date.now() - itemSeenMs < GATE_OFFLINE_THRESHOLD_MS);
  const next: Gate = {
    ...gate,
    online: effectiveOnline,
    host: mergeTelemetryHost(gate.host, item),
  };
  if (typeof item.last_seen_at === "string" && item.last_seen_at) {
    next.last_seen_at = item.last_seen_at;
  }
  if (item.traffic_used !== undefined) {
    next.traffic_used = item.traffic_used;
  }
  if (gate.object_state) {
    if (!effectiveOnline && gate.object_state.status !== "revoked" && gate.object_state.status !== "unavailable") {
      next.object_state = {
        ...gate.object_state,
        status: "stale",
        label: "离线",
        observed_at: next.last_seen_at ?? gate.object_state.observed_at,
      };
    } else if (effectiveOnline && gate.object_state.status === "stale") {
      // 在线遥测刚恢复时不同步臆造业务态（待生效/应用失败/在线），保留 object_state 等待 nudge 拉取权威结果，避免同屏口径分裂。
      next.online = false;
    }
  }
  return next;
}

function applyTelemetry(items: TelemetryItem[]) {
  const byId = new Map<number, TelemetryItem>();
  for (const item of items) {
    if (typeof item.gate_id === "number" && item.gate_id > 0) {
      byId.set(item.gate_id, item);
    }
  }
  if (byId.size === 0) return;

  const updateList = (old: Gate[] | undefined) =>
    old ? old.map((g) => (byId.has(g.id) ? mergeGateTelemetry(g, byId.get(g.id)!) : g)) : old;

  queryClient.setQueryData<Gate[]>(["gates"], updateList);
  queryClient.setQueryData<Gate[]>(["observe-gates"], updateList);

  for (const [gateId, item] of byId) {
    queryClient.setQueryData<Gate>(["gate", gateId], (old) => (old ? mergeGateTelemetry(old, item) : old));
    queryClient.setQueryData<Gate>(["gate", String(gateId)], (old) => (old ? mergeGateTelemetry(old, item) : old));
    if (typeof item.traffic_used === "number") {
      queryClient.setQueriesData<GateTrafficView>({ queryKey: ["gate-traffic", gateId] }, (old) =>
        old ? { ...old, used: item.traffic_used ?? old.used, billed: item.traffic_used ?? old.billed } : old,
      );
    }
  }
}

function refreshAll() {
  void queryClient.invalidateQueries({ queryKey: ["gates"] });
  void queryClient.invalidateQueries({ queryKey: ["observe-gates"] });
  void queryClient.invalidateQueries({ queryKey: ["nodes"] });
  void queryClient.invalidateQueries({ queryKey: ["node"] });
  void queryClient.invalidateQueries({ queryKey: ["job"] });
  void queryClient.invalidateQueries({ queryKey: ["jobs"] });
  void queryClient.invalidateQueries({ queryKey: ["ai-drafts"] });
  void queryClient.invalidateQueries({ queryKey: ["pairing"] });
  void queryClient.invalidateQueries({ queryKey: ["sync-status"] });
  void queryClient.invalidateQueries({ queryKey: ["notices"] });
}

function live(on: boolean) {
  setLive(on);
  // 轮询间隔取决于是否连着：变了就让相关查询重新算一次
  void queryClient.invalidateQueries({ queryKey: ["job"] });
  void queryClient.invalidateQueries({ queryKey: ["jobs"] });
  void queryClient.invalidateQueries({ queryKey: ["ai-drafts"] });
  void queryClient.invalidateQueries({ queryKey: ["pairing"] });
}

function onJob(j: Job) {
  putJob(j);
  if (j.status === "running") {
    seenRunning.add(j.id);
    return;
  }
  if (!seenRunning.delete(j.id) || j.kind !== "action" || j.owner !== me) return;
  // 202 的响应可能比事件晚到：等一会再看是不是有人在等
  setTimeout(() => {
    if (!isAwaited(j.id)) orphan?.(j);
  }, 3000);
}

function markHeard() {
  heardAt = Date.now();
  setLastLiveEventAt(heardAt);
}

function connect() {
  markHeard();
  es = new EventSource("/api/v1/me/events" + (lastId ? "?since=" + encodeURIComponent(lastId) : ""));
  es.addEventListener("hello", (e) => {
    markHeard();
    const h = parseEventJson<{ reset?: boolean; uid?: number }>((e as MessageEvent).data);
    if (!h || typeof h.uid !== "number") return;
    me = h.uid;
    wait = 2000;
    if (h.reset) refreshAll();
    live(true);
  });
  es.addEventListener("job", (e) => {
    markHeard();
    const job = parseEventJson<Job>((e as MessageEvent).data);
    if (!job || typeof job.id !== "string") return;
    onJob(job);
  });
  es.addEventListener("telemetry", (e) => {
    markHeard();
    const payload = parseEventJson<{ items?: TelemetryItem[] }>((e as MessageEvent).data);
    if (Array.isArray(payload?.items) && payload.items.length > 0) {
      applyTelemetry(payload.items);
    }
  });
  es.addEventListener("nudge", (e) => {
    markHeard();
    const n = parseEventJson<{ kind?: string; key?: string }>((e as MessageEvent).data);
    if (!n || typeof n.kind !== "string") return;
    const targets = NUDGE_TARGETS[n.kind];
    if (targets) {
      queueNudgeKeys(targets);
    }
  });
  es.addEventListener("ping", () => markHeard());
  es.addEventListener("sync", (e) => {
    markHeard();
    lastId = (e as MessageEvent).lastEventId || lastId;
  });
  es.onerror = () => {
    // CONNECTING：浏览器自己在重连（每条连接 2 分钟后正常结束），不算断开；CLOSED 才自己重建
    if (es?.readyState === EventSource.CLOSED) reconnect();
  };
}

function reconnect() {
  if (retry) return;
  es?.close();
  es = null;
  live(false);
  retry = setTimeout(() => {
    retry = undefined;
    connect();
  }, wait);
  wait = Math.min(wait * 2, 30_000);
}

// startEvents 在登录后的控制台里调用一次；返回停止函数（退出登录时）。
export function startEvents(onOrphan: OrphanHandler) {
  orphan = onOrphan;
  if (!es && !retry) connect();
  watchdog ??= setInterval(() => {
    if (es && Date.now() - heardAt > 35_000) reconnect();
  }, 5000);

  const onVisibilityChange = () => {
    if (document.visibilityState !== "visible") return;
    const stale = !es || es.readyState === EventSource.CLOSED || Date.now() - heardAt > 25_000;
    if (stale) {
      clearTimeout(retry);
      retry = undefined;
      wait = 2000;
      es?.close();
      es = null;
      connect();
      refreshAll();
    } else {
      void queryClient.invalidateQueries({
        predicate: (query) => query.getObserversCount() > 0 && query.isStale(),
      });
    }
  };
  document.addEventListener("visibilitychange", onVisibilityChange);

  return () => {
    orphan = null;
    document.removeEventListener("visibilitychange", onVisibilityChange);
    es?.close();
    es = null;
    clearTimeout(retry);
    retry = undefined;
    clearInterval(watchdog);
    watchdog = undefined;
    clearTimeout(nudgeTimer);
    nudgeTimer = undefined;
    pendingNudgeKeys.clear();
    seenRunning.clear();
    me = 0;
    lastId = "";
    setLive(false);
  };
}
