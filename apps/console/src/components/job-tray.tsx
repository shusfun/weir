// 顶栏「任务 n」后台任务托盘（D9 / V17）：仅管理员挂载，复用 useJobs("all") 与 JobWatcher 共享缓存。
// 没有进行中任务时自动收起（不占位）；点开用 Popover 展示运行中与最近完成的任务，支持直接取消。
import { useState } from "react";
import { Link } from "react-router-dom";
import { useQueryClient } from "@tanstack/react-query";
import {
  Button,
  Popover,
  PopoverContent,
  PopoverTrigger,
  ScrollArea,
  StatusLamp,
  TextLink,
} from "@weir/ui";
import { LoaderCircle } from "lucide-react";
import { api } from "../api";
import { useRowAction } from "../lib/action";
import { relativeTime } from "../lib/core";
import { JobLine, useJobs, type Job } from "./job";

const RECENT_MS = 30 * 60_000;

function trayStatusLabel(j: Job): string {
  if (j.status === "running") return "执行中";
  if (j.status === "done") return "已完成";
  if (j.status === "cancelled") return "已取消";
  return "未完成";
}

export function JobTray() {
  const [open, setOpen] = useState(false);
  const client = useQueryClient();
  const q = useJobs("all");
  const { run, isBusy } = useRowAction<string>({
    invalidate: [["jobs"]],
    refetch: () => void client.invalidateQueries({ queryKey: ["jobs", "all"] }),
  });

  const all = q.data ?? [];
  const running = all.filter((j) => j.status === "running");
  const recentDone = all
    .filter((j) => j.status !== "running" && Date.now() - Date.parse(j.finished_at ?? j.started_at) < RECENT_MS)
    .sort((a, b) => Date.parse(b.finished_at ?? b.started_at) - Date.parse(a.finished_at ?? a.started_at))
    .slice(0, 3);

  // 空闲收起：仅在有进行中任务时显示顶栏按钮（如托盘已打开则保留，防止操作中途闪没）
  if (running.length === 0 && !open) return null;

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger
        render={
          <Button
            variant="outline"
            size="sm"
            className="shrink-0 whitespace-nowrap"
            aria-label={`后台任务：${running.length} 个进行中`}
          />
        }
      >
        <StatusLamp tone={running.length > 0 ? "active" : "ok"} label="任务状态" />
        <span className="tabular-nums">任务 {running.length}</span>
      </PopoverTrigger>
      <PopoverContent className="w-[min(92vw,396px)] p-0" data-slot="job-tray">
        <div className="tray-head">
          <strong className="flex items-center gap-1.5">
            {running.length > 0 && <LoaderCircle className="size-3.5 text-[var(--weir-accent-text)]" aria-hidden />}
            后台任务
          </strong>
          <span className="text-fine text-[var(--weir-ink-3)] tabular-nums">
            {running.length > 0 ? `${running.length} 个进行中` : "当前空闲"}
          </span>
        </div>
        {q.isError ? (
          <p className="m-0 p-3 text-body text-[var(--weir-bad-ink)]">
            任务读取失败：{q.error instanceof Error ? q.error.message : "未知错误"}
          </p>
        ) : running.length === 0 && recentDone.length === 0 ? (
          <p className="m-0 p-3 text-body text-[var(--weir-ink-3)]">当前没有正在进行的后台任务。</p>
        ) : (
          <ScrollArea className="max-h-[55vh]">
            <div className="tray-list stack gap-[var(--weir-space-2)] p-[var(--weir-space-2)]">
              {running.map((job) => (
                <div
                  key={job.id}
                  className="stack gap-[var(--weir-gap-5)] rounded-[var(--weir-radius-sm)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] p-[var(--weir-gap-9)]"
                >
                  <JobLine job={job} idle={job.title} />
                  <div className="flex items-center justify-between gap-2 text-fine text-[var(--weir-ink-3)]">
                    <span className="truncate">{relativeTime(job.started_at)}开始</span>
                    <Button
                      size="xs"
                      variant="ghost"
                      className="shrink-0 whitespace-nowrap text-[var(--weir-bad-ink)]"
                      disabled={isBusy()}
                      busy={isBusy(job.id)}
                      busyText="取消中…"
                      onClick={() =>
                        void run(
                          job.id,
                          () => api("/me/jobs/" + encodeURIComponent(job.id) + "/cancel", "POST"),
                          "已请求取消",
                        )
                      }
                    >
                      取消
                    </Button>
                  </div>
                </div>
              ))}
              {recentDone.map((job) => (
                <div
                  key={job.id}
                  className="flex items-center justify-between gap-2 rounded-[var(--weir-radius-sm)] px-[var(--weir-gap-9)] py-[var(--weir-gap-5)]"
                >
                  <div className="min-w-0 flex-1">
                    <div className="truncate text-body text-[var(--weir-ink-2)]">{job.title}</div>
                    <div className="text-fine text-[var(--weir-ink-3)]">
                      {relativeTime(job.finished_at ?? job.started_at)} · {trayStatusLabel(job)}
                    </div>
                  </div>
                  <StatusLamp
                    tone={job.status === "done" ? "ok" : job.status === "cancelled" ? "off" : "bad"}
                    label={trayStatusLabel(job)}
                  />
                </div>
              ))}
            </div>
          </ScrollArea>
        )}
        <div className="tray-foot">
          <TextLink render={<Link to="/ops/observe" onClick={() => setOpen(false)} />}>
            在运行观测里查看全部
          </TextLink>
        </div>
      </PopoverContent>
    </Popover>
  );
}
