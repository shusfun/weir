// VPS 玻璃文件夹（设计稿 .fd）：背板是带色调的渐变，夹里露出纸面色的节点文件（微微错开倾斜），
// 前板是磨砂玻璃，写名称、地址、状态标签，底部是 CPU 点阵与国内延迟。整块可点进详情。
// 省电档前板改实底，不做 backdrop-filter。色调按 hue 在两套稿子配色之间取，同一台 VPS 每次一样。
import { type CSSProperties, type ReactNode } from "react";
import { cn } from "cn";
import { Plus } from "lucide-react";
import { Badge } from "./badge";
import { StatusLamp, type LampTone } from "./lamp";

type FolderFile = {
  id: string;
  /** 小标题（稿子是「节点」） */
  kind?: ReactNode;
  title: ReactNode | null;
  /** 端口等等宽小字 */
  meta?: ReactNode | null;
  tone?: LampTone | null;
  /** 链式 / 中转出口标记：使用强调描边与标题色区分直连节点 */
  chained?: boolean;
};

type FolderStatus = { tone: "ok" | "warn" | "bad" | "neutral"; text: ReactNode };

type FolderTraffic = {
  percent: number | null;
  text?: ReactNode;
  tone?: "ok" | "warn" | "bad" | "neutral";
  caption?: ReactNode;
};

const tilts = [-7, -1, 5];

function GlassFolder({
  name,
  address,
  status,
  files,
  cpu,
  traffic,
  caption,
  metric,
  metricUnit,
  metricLabel,
  hue = 0,
  headEnd,
  href,
  onClick,
  className,
  expanded,
  controls,
  observations = true,
}: {
  name: ReactNode;
  /** 不传就不显示地址行；传 null 显示未知 */
  address?: ReactNode | null;
  /** 右上角状态标签；不传就不显示 */
  status?: FolderStatus | null;
  files: FolderFile[];
  /** CPU 占用百分比（0–100）；缺失时点阵画成未知 */
  cpu?: number | null;
  /** 可选周期流量微进度条；不传时不占高度、保持原版面 */
  traffic?: FolderTraffic | null;
  /** 点阵下的一行说明，如「CPU 22% · 3 个节点」 */
  caption?: ReactNode;
  /** 右下角读数（如国内延迟）；缺失显示未知 */
  metric?: ReactNode | null;
  metricUnit?: ReactNode;
  metricLabel?: ReactNode;
  /** 0 = 蓝调，1 = 紫调；多台 VPS 交替 */
  hue?: 0 | 1;
  /** 标题行右侧的等宽读数（详情页写「CPU 22% · 151 ms」） */
  headEnd?: ReactNode;
  href?: string;
  onClick?: () => void;
  className?: string;
  expanded?: boolean;
  controls?: string;
  observations?: boolean;
}) {
  const shown = files.slice(0, 3);
  const known = typeof cpu === "number" && Number.isFinite(cpu);
  const on = known ? Math.max(0, Math.min(42, Math.round((cpu / 100) * 42))) : 0;
  const trafficKnown = traffic != null && typeof traffic.percent === "number" && Number.isFinite(traffic.percent);
  const trafficPct = trafficKnown ? Math.max(0, Math.min(100, traffic!.percent as number)) : 0;
  const trafficTone = traffic?.tone ?? (trafficKnown ? (trafficPct >= 95 ? "bad" : trafficPct >= 80 ? "warn" : "ok") : "neutral");
  const body = (
    <>
      <span className="weir-folder-back" data-hue={hue} aria-hidden />
      {shown.map((file, i) => (
        <span key={file.id} className="weir-folder-file" data-chained={file.chained || undefined} style={{ "--i": String(i), "--tilt": `${tilts[i]}deg` } as CSSProperties} aria-hidden>
          <span className="weir-folder-file-kind">
            {file.tone && <StatusLamp tone={file.tone} size="sm" />}
            <span>{file.kind ?? "节点"}</span>
          </span>
          <span className="weir-folder-file-title">{file.title == null || file.title === "" ? "未知" : file.title}</span>
          {file.meta != null && file.meta !== "" && <span className="weir-folder-file-meta">{file.meta}</span>}
        </span>
      ))}
      <span className="weir-folder-front">
        <span className="weir-folder-head">
          <span className="min-w-0 flex-1 basis-[min(100%,11rem)]">
            <span className="weir-folder-name truncate">{name}</span>
            {address !== undefined && <span className="weir-folder-addr truncate">{address == null || address === "" ? "未知" : address}</span>}
          </span>
          {(headEnd || status) && (
            <span className="flex max-w-full flex-wrap items-center gap-[var(--weir-gap-5)]">
              {headEnd}
              {status && (
                <Badge variant="soft" tone={status.tone === "neutral" ? "neutral" : status.tone}>
                  <StatusLamp tone={status.tone === "neutral" ? "off" : status.tone} size="sm" />
                  {status.text}
                </Badge>
              )}
            </span>
          )}
        </span>
        <span className="weir-folder-bottom">
          {traffic && (
            <span className="weir-folder-traffic">
              {(traffic.caption != null || traffic.text != null || !trafficKnown) && (
                <span className="weir-folder-traffic-head">
                  <span className="weir-folder-traffic-caption">{traffic.caption}</span>
                  <span className="weir-folder-traffic-text weir-digits">
                    {traffic.text ?? (trafficKnown ? `${Math.round(trafficPct)}%` : "未知")}
                  </span>
                </span>
              )}
              <span
                className="weir-folder-traffic-bar"
                role="img"
                aria-label={trafficKnown ? `周期流量 ${Math.round(trafficPct)}%` : "周期流量：未知"}
                data-tone={trafficTone}
                data-unknown={!trafficKnown || undefined}
              >
                {trafficKnown && <span className="weir-folder-traffic-fill" style={{ width: `${trafficPct}%` }} />}
              </span>
            </span>
          )}
          <span className="weir-folder-foot">
            <span className="min-w-0">
              {observations && <span className="weir-folder-dots" role="img" aria-label={known ? `CPU ${Math.round(cpu)}%` : "CPU：未知"}>
                {Array.from({ length: 42 }, (_, i) => (
                  <i key={i} data-on={known && i < on ? (cpu >= 80 ? "warn" : "accent") : undefined} data-unknown={!known || undefined} />
                ))}
              </span>}
              {caption && <span className="weir-folder-caption">{caption}</span>}
            </span>
            {metricLabel && (
              <span className="weir-folder-metric shrink-0 whitespace-nowrap">
                <span className="weir-digits">
                  {metric == null || metric === "" ? "未知" : metric}
                  {metric != null && metric !== "" && metricUnit && <small> {metricUnit}</small>}
                </span>
                <span className="weir-folder-caption">{metricLabel}</span>
              </span>
            )}
          </span>
        </span>
      </span>
    </>
  );
  const cls = cn("weir-folder", className);
  if (href) {
    return (
      <a data-slot="glass-folder" className={cls} href={href}>
        {body}
      </a>
    );
  }
  if (onClick) {
    return (
      <button type="button" data-slot="glass-folder" className={cls} onClick={onClick} aria-expanded={expanded} aria-controls={controls}>
        {body}
      </button>
    );
  }
  return (
    <div data-slot="glass-folder" className={cls}>
      {body}
    </div>
  );
}

// 空位（稿子「添加 VPS · 用 SSH 一次装好」）：虚线框，与文件夹同高。
function FolderSlot({ title, caption, onClick, className }: { title: ReactNode; caption?: ReactNode; onClick: () => void; className?: string }) {
  return (
    <button type="button" data-slot="folder-slot" className={cn("weir-folder-slot", className)} onClick={onClick}>
      <Plus className="weir-folder-slot-plus" aria-hidden />
      <b>{title}</b>
      {caption && <span>{caption}</span>}
    </button>
  );
}

export { GlassFolder, FolderSlot };
export type { FolderFile, FolderStatus, FolderTraffic };
