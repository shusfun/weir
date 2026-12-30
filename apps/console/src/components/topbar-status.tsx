// 顶栏状态区（D9 / V21）：
// 1. LiveStatusPill：快照新鲜度（<30s 实时 / 过期「n 分钟前」/ 失败「未知」），不伪造在线。
// 2. AiStatusCapsules（仅管理员）：判断模型 / dsh 在线胶囊（遵循 ADR 0038，未启用时静音隐藏）。
import { useEffect, useState, type ReactNode } from "react";
import { useNavigate } from "react-router-dom";
import { Button, StatusLamp, Tooltip, type LampTone } from "@weir/ui";
import { useQuery } from "../lib/query";
import { api } from "../api";
import { useLastLiveEventAt, useLive } from "../lib/live";
import { useConsoleAttention } from "../lib/console-attention";
import { openDsh, type DshView } from "./dsh";
import { judgeHealthCapsuleMeta, type JudgeSettings } from "../features/ai/judge-model";

const FRESH_MS = 30_000;

export function useTopbarPendingCount(): number {
  return useConsoleAttention().topbarCount;
}

export function LiveStatusPill({
  dataUpdatedAt = 0,
  isError = false,
}: {
  dataUpdatedAt?: number;
  isError?: boolean;
}) {
  const live = useLive();
  const lastEventAt = useLastLiveEventAt();
  const freshAt = Math.max(dataUpdatedAt, lastEventAt);
  const [now, setNow] = useState(() => Date.now());

  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), 15_000);
    return () => window.clearInterval(timer);
  }, []);

  let tone: LampTone;
  let label: string;
  let tooltip: string;
  let tooltipContent: ReactNode;

  if (isError && lastEventAt <= 0) {
    tone = "unknown";
    label = "未知";
    tooltip = "控制台事件流连接或快照读取失败，请检查网络连接";
    tooltipContent = tooltip;
  } else if (freshAt > 0 && now - freshAt >= FRESH_MS) {
    const mins = Math.max(1, Math.floor((now - freshAt) / 60_000));
    tone = "warn";
    label = `${mins} 分钟前`;
    tooltip = live ? `控制台事件流已连接，最近同步 ${mins} 分钟前` : `控制台事件流未连接，最近同步 ${mins} 分钟前`;
    tooltipContent = tooltip;
  } else if (live) {
    tone = "ok";
    label = "实时";
    tooltip = "控制台事件流已连接，数据实时同步中（<30 秒）";
    tooltipContent = (
      <>
        控制台事件流已连接，数据实时同步中
        <span className="whitespace-nowrap">（&lt;30 秒）</span>
      </>
    );
  } else if (freshAt > 0) {
    tone = "warn";
    label = "轮询";
    tooltip = "控制台事件流未连接，正在保底轮询（<30 秒）";
    tooltipContent = (
      <>
        控制台事件流未连接，正在保底轮询
        <span className="whitespace-nowrap">（&lt;30 秒）</span>
      </>
    );
  } else {
    tone = "unknown";
    label = "未知";
    tooltip = "尚未取得控制台事件流连接状态";
    tooltipContent = tooltip;
  }

  return (
    <Tooltip content={tooltipContent} side="bottom" align="end" className="max-w-[333px]">
      <span
        data-slot="live-status"
        className="topbar-status-pill shrink-0 whitespace-nowrap"
        role="status"
        title={tooltip}
        aria-label={`控制台事件流：${label}`}
      >
        <StatusLamp tone={tone} label={label} />
        <span className="max-[640px]:hidden">{label}</span>
      </span>
    </Tooltip>
  );
}

export function AiStatusCapsules() {
  const navigate = useNavigate();
  const health = useQuery({
    queryKey: ["judge"],
    queryFn: () => api("/admin/defense/judge") as Promise<JudgeSettings>,
    staleTime: 60_000,
    retry: false,
    refetchInterval: false,
  });
  const dsh = useQuery({
    queryKey: ["dsh"],
    queryFn: () => api("/admin/dsh") as Promise<DshView>,
    staleTime: 60_000,
    retry: false,
  });

  const judgeCapsule = judgeHealthCapsuleMeta(health.isError ? null : health.data?.health);
  const showJudge = !health.isPending && judgeCapsule.visible;
  const showDsh = Boolean(dsh.data?.settings?.enabled);
  if (!showJudge && !showDsh) return null;

  const dshState = dsh.data?.status?.state;
  const dshTone: LampTone =
    dsh.isError ? "unknown" : dshState === "running" ? "ok" : dshState === "starting" ? "warn" : dshState === "failed" ? "bad" : "off";
  const dshText =
    dsh.isError ? "dsh 未知" : dshState === "running" ? "dsh 运行中" : dshState === "starting" ? "dsh 启动中" : dshState === "failed" ? "dsh 异常" : "dsh 已停止";

  return (
    <div className="hidden items-center gap-[var(--weir-gap-5)] lg:flex" data-slot="ai-status-capsules">
      {showJudge && (
        <Tooltip content={judgeCapsule.detail} side="bottom" align="end">
          <Button
            type="button"
            variant="ghost"
            size="xs"
            className="topbar-status-pill shrink-0 whitespace-nowrap"
            onClick={() => navigate("/ops/observe?tab=ai")}
            aria-label={judgeCapsule.text}
          >
            <StatusLamp tone={judgeCapsule.tone} label={judgeCapsule.text} />
            <span>{judgeCapsule.text}</span>
          </Button>
        </Tooltip>
      )}
      {showDsh && (
        <Button
          type="button"
          variant="ghost"
          size="xs"
          className="topbar-status-pill shrink-0 whitespace-nowrap"
          onClick={() => openDsh()}
          aria-label={dshText}
        >
          <StatusLamp tone={dshTone} label={dshText} />
          <span>{dshText}</span>
        </Button>
      )}
    </div>
  );
}
