export const regularOperationNames = {
  "worker.maintenance": "后台任务维护",
  "worker.tasks.list": "后台任务列表",
  "worker.tasks.statistics": "后台任务统计",
  "traffic.domains.country-data": "GeoIP 网段分发",
  maintenance: "中心周期维护",
  "admin.notices": "管理员通知汇总",
} as const;
export const deadLetterOperation = "worker.projection.dead_letter" as const;
export const operationNames = {
  ...regularOperationNames,
  [deadLetterOperation]: "任务结果投影死信",
} as const;
export type RegularHotspotOperation = keyof typeof regularOperationNames;
export type HotspotOperation = keyof typeof operationNames;
export type Health = "ok" | "bad" | "warn" | "unknown";

export const regularOperations = Object.keys(regularOperationNames) as RegularHotspotOperation[];
export const operations = Object.keys(operationNames) as HotspotOperation[];

const failedStepNames: Record<string, string> = {
  "retention-policy": "读取保留策略",
  "worker-retention": "清理历史任务记录",
  "observation-analysis-retention": "清理历史观察与分析",
  "audit-retention": "清理历史审计记录",
  "subscription-cache-retention": "清理订阅缓存占位",
  "laya-host-retention": "维护 Laya 托管状态",
  "asset-relay-retention": "清理中转会话",
  "kernel-archive-retention": "清理内核归档缓存",
  "observation-text-retention": "清理文本观测记录",
  "worker-communication": "写入通信统计",
  "legacy-action-expiry": "清理过期旧动作",
  "legacy-running-orphan-reconcile": "核对超期残留动作",
  "worker-leases": "回收任务租约",
  "worker-projection": "回写任务结果投影",
  "expired-kv": "清理过期键值",
  "reset-usage": "重置到期用量",
  "admin-all-nodes": "同步管理员节点权限",
  "account-grant-sync": "对账账号授权",
  "credential-reconcile": "对账节点凭据",
  "internal-test-credentials": "清理测试内部凭据",
  "refresh-sources": "刷新订阅源",
  "auto-backup": "自动备份",
  "check-alerts": "检查告警规则",
  "gate-presence-checkpoint": "记录离线 VPS 检查点",
  "observe-security": "采集安全观测",
  "automatic-protection-notify": "重试安全护栏通知",
  "reclaim-budgets": "回收过期任务预算",
  "renew-certs": "续签证书",
  "prune-samples": "清理历史采样",
};

export function formatFailedStep(step: string): string {
  const key = step.trim();
  return failedStepNames[key] ?? key;
}

export type Hotspot = {
  operation: HotspotOperation | (string & {});
  calls: number;
  slow: number;
  failures: number;
  p95_ms: number | null;
  max_ms: number | null;
  last_anomaly_at: string | null;
  trace_id?: string;
  failed_steps?: string[];
};
export type Hotspots = { coverage_start: string; sampled_at: string; items: Hotspot[] };

export const isRegularNoteworthy = (item: Hotspot) => item.slow > 0 || item.failures >= 3;
export const isDeadLetterAlarm = (item: Hotspot) => item.calls > 0 || item.failures > 0;

export function hotspotRowState(operation: HotspotOperation, item: Hotspot | undefined, hasData: boolean) {
  if (!hasData) return { status: "未知", tone: "neutral" as const, noteworthy: false, observed: false };
  if (operation === deadLetterOperation) {
    if (!item) return { status: "未知", tone: "neutral" as const, noteworthy: false, observed: false };
    if (isDeadLetterAlarm(item)) return { status: "出现死信", tone: "bad" as const, noteworthy: true, observed: true };
    return { status: "无死信", tone: "ok" as const, noteworthy: false, observed: true };
  }
  if (!item || item.calls === 0) return { status: "未采样", tone: "neutral" as const, noteworthy: false, observed: false };
  const isFail = item.failures >= 3;
  const isSlow = item.slow > 0;
  const noteworthy = isFail || isSlow;
  const status = isFail ? (isSlow ? "重复失败、慢调用" : "重复失败") : isSlow ? "慢调用" : item.calls < 5 ? "样本不足" : "未达告警阈值";
  return { status, tone: noteworthy ? ("warn" as const) : ("neutral" as const), noteworthy, observed: true };
}

export function summarizeHotspots(data?: Hotspots) {
  if (!data) {
    return {
      health: "unknown" as Health,
      observedCount: 0,
      totalCount: operations.length,
      alarms: 0,
      missingRegularCount: regularOperations.length,
      deadLetterMissing: false,
      legendDetail: undefined as string | undefined,
      coverageNote: undefined as string | undefined,
      metricValue: null as string | null,
      metricCaption: undefined as string | undefined,
    };
  }
  const items = data.items ?? [];
  const deadLetterItem = items.find((item) => item.operation === deadLetterOperation);
  const deadLetterObserved = Boolean(deadLetterItem);
  const deadLetterAlarm = Boolean(deadLetterItem && isDeadLetterAlarm(deadLetterItem));
  const regularSampled = regularOperations
    .map((op) => items.find((item) => item.operation === op))
    .filter((item): item is Hotspot => Boolean(item && item.calls > 0));
  const regularAlarms = regularSampled.filter(isRegularNoteworthy).length;
  const missingRegularCount = regularOperations.length - regularSampled.length;
  const deadLetterMissing = !deadLetterObserved;
  const observedCount = regularSampled.length + (deadLetterObserved ? 1 : 0);
  const alarms = regularAlarms + (deadLetterAlarm ? 1 : 0);

  const health: Health = deadLetterAlarm
    ? "bad"
    : regularAlarms > 0
      ? "warn"
      : regularSampled.length === regularOperations.length && regularSampled.every((item) => item.calls >= 5) && deadLetterObserved
        ? "ok"
        : "unknown";

  const legendDetail = health === "unknown" ? (regularSampled.length === 0 ? "未采样" : "覆盖不全或样本不足") : undefined;
  const coverageNote = [
    missingRegularCount > 0 ? `${missingRegularCount} 项常规热点未采样` : "",
    deadLetterMissing ? "投影死信观测缺失" : "",
  ].filter(Boolean).join(" · ") || undefined;
  const metricValue = observedCount === 0 ? "未知 / 0" : `${alarms} / ${observedCount}`;
  const metricCaption = observedCount < operations.length ? `${observedCount} / ${operations.length} 项已观测` : "近 15 分钟";

  return {
    health,
    observedCount,
    totalCount: operations.length,
    alarms,
    missingRegularCount,
    deadLetterMissing,
    legendDetail,
    coverageNote,
    metricValue,
    metricCaption,
  };
}
