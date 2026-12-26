// 24 小时健康条（HealthStrip）：用 24 个紧凑细格展示对象逐小时健康状态，缺样本一律画成「未知」灰格，不冒充正常或 0。
import { cn } from "cn";

type HealthBucket = "ok" | "degraded" | "down" | "unknown";

type HealthStripProps = {
  buckets: readonly (HealthBucket | null | undefined)[] | null | undefined;
  /** 格数，默认 24（近 24 小时） */
  count?: number;
  /** 无障碍名称前缀，默认「近 24 小时健康」 */
  label?: string;
  /** 起始整点时间（ISO/RFC3339），用于每格悬停说明 */
  bucketsFrom?: string | null;
  className?: string;
};

const bucketLabel: Record<HealthBucket, string> = {
  ok: "正常",
  degraded: "降级",
  down: "故障",
  unknown: "未知",
};

function formatHourAt(fromMs: number | null, offsetHours: number): string {
  if (fromMs == null || !Number.isFinite(fromMs)) return "";
  const d = new Date(fromMs + offsetHours * 3600_000);
  if (Number.isNaN(d.getTime())) return "";
  const m = d.getMonth() + 1;
  const day = d.getDate();
  const h = String(d.getHours()).padStart(2, "0");
  return `${m}/${day} ${h}:00`;
}

function HealthStrip({
  buckets,
  count = 24,
  label = "近 24 小时健康",
  bucketsFrom,
  className,
}: HealthStripProps) {
  const n = Math.max(1, Math.floor(count));
  const items: HealthBucket[] = Array.from({ length: n }, (_, i) => {
    const raw = buckets?.[i];
    return raw === "ok" || raw === "degraded" || raw === "down" ? raw : "unknown";
  });
  const counts = { ok: 0, degraded: 0, down: 0, unknown: 0 };
  for (const b of items) counts[b] += 1;

  const allUnknown = counts.unknown === n;
  const summary = allUnknown
    ? `${label}：全部未知`
    : `${label}：正常 ${counts.ok}，降级 ${counts.degraded}，故障 ${counts.down}，未知 ${counts.unknown}`;

  const parsedFrom = bucketsFrom ? Date.parse(bucketsFrom) : Number.NaN;
  const fromMs = Number.isFinite(parsedFrom) ? parsedFrom : null;

  return (
    <span
      data-slot="health-strip"
      data-all-unknown={allUnknown ? "true" : undefined}
      className={cn("weir-health-strip", className)}
      role="img"
      aria-label={summary}
      title={summary}
    >
      {items.map((b, i) => {
        const hour = formatHourAt(fromMs, i);
        const title = hour ? `${hour} · ${bucketLabel[b]}` : bucketLabel[b];
        return <i key={i} data-bucket={b} title={title} />;
      })}
      {allUnknown && (
        <span className="weir-health-strip-note" aria-hidden="true">
          未知
        </span>
      )}
    </span>
  );
}

export { HealthStrip };
export type { HealthBucket, HealthStripProps };
