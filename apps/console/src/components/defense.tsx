// 安全防御：判断模型初筛安全事件 → 可疑事件交给 dsh 分析 → dsh 只能提交防御草稿，由 Weir 弹窗确认后封禁。
// 规则防线（限流、失败登录计数）不依赖任何模型；判断模型或 dsh 不可用时事件照常记录，判断显示为「未知」。
import { useState, type ReactNode } from "react";
import { Badge, Button, DotPulse, Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@weir/ui";
import { api } from "../api";
import { useLiveRefetch, useQuery } from "../lib/query";
import { useRowAction } from "../lib/action";
import { date } from "../lib/models";
import { State } from "./feedback";
import { Section } from "./system-settings";
import { formatJudgeConfidence, formatJudgeVerdictCode, judgeVerdictCategoryMeta, type JudgeVerdict } from "../features/ai/judge-model";

interface SecurityEvent {
  id: number;
  kind: string;
  scope: string;
  source_ip: string;
  failed_logins_10m: number;
  status: string;
  created_at: string;
  trace_id?: string;
  judge?: Partial<JudgeVerdict> & { category: string; confidence: number; code?: string; profile_version?: string };
  judge_error?: string;
  analysis?: string;
}

const kinds: Record<string, string> = { "repeated-login-failure": "连续登录失败", "rate-limit": "触发限流" };
const statuses: Record<string, [string, "ok" | "warn" | "bad" | "neutral"]> = {
  new: ["待处理", "warn"],
  analyzing: ["dsh 分析中", "neutral"],
  drafted: ["等待确认", "warn"],
  blocked: ["已封禁", "ok"],
  dismissed: ["已忽略", "neutral"],
  no_action: ["dsh 认为无需处置", "ok"],
};

export function EventsCard({ dshReady, pick }: { dshReady: boolean; pick?: (id: number, name: string) => ReactNode }) {
  const eventsInterval = useLiveRefetch(5000, 60_000);
  const q = useQuery({ queryKey: ["defense-events"], queryFn: () => api("/admin/defense/events") as Promise<{ events: SecurityEvent[]; analyzing: string }>, refetchInterval: eventsInterval });
  const { run, isBusy } = useRowAction<number>({ refetch: q.refetch });
  const act = (id: number, path: string, ok: string) => run(id, () => api(path, "POST"), ok);
  const [acting, setActing] = useState<"analyze" | "dismiss">("dismiss");
  return (
    <Section title="安全事件" description="规则发现的异常（连续登录失败、触发限流）。可直接让 dsh 分析或忽略；也可勾选记录用于顶部诊断包预览。dsh 认为需要处置时会弹窗请你确认封禁。">
      {Boolean(q.data?.analyzing) && <DotPulse label="dsh 正在分析安全事件" tone="accent" className="mb-2" />}
      {q.isPending || q.error ? <State loading={q.isPending} error={q.error} onRetry={() => q.refetch()} /> : q.data.events.length === 0 ? <State empty="还没有安全事件" /> : (
        <Table>
          <TableHeader><TableRow>{pick && <TableHead className="w-[45px]"><span className="sr-only">选择</span></TableHead>}<TableHead>时间</TableHead><TableHead>事件</TableHead><TableHead>来源</TableHead><TableHead>模型判断</TableHead><TableHead>状态</TableHead><TableHead>操作</TableHead></TableRow></TableHeader>
          <TableBody>
            {q.data.events.map((e) => {
              const [label, tone] = statuses[e.status] ?? [e.status, "neutral"];
              const verdictMeta = e.judge ? judgeVerdictCategoryMeta(e.judge.category) : null;
              const verdictCode = e.judge?.code ? formatJudgeVerdictCode(e.judge.code).label : "";
              return (
                <TableRow key={e.id}>
                  {pick && <TableCell>{pick(e.id, `安全事件 #${e.id}`)}</TableCell>}
                  <TableCell className="whitespace-nowrap text-meta">{date(e.created_at)}{e.trace_id && <small className="block font-mono text-fine text-[var(--weir-ink-3)]">{e.trace_id.slice(0, 8)}…</small>}</TableCell>
                  <TableCell>{kinds[e.kind] ?? e.kind}<small className="block text-[var(--weir-ink-3)]">10 分钟内失败登录 {e.failed_logins_10m} 次</small></TableCell>
                  <TableCell><code className="text-meta">{e.source_ip || "未知"}</code></TableCell>
                  <TableCell>
                    {e.judge && verdictMeta ? (
                      <span title={[e.judge_error, verdictCode, e.judge.profile_version].filter(Boolean).join(" · ")}>
                        <Badge variant="soft" tone={verdictMeta.tone}>
                          {verdictMeta.label}
                          {e.judge.category !== "unknown" && ` ${formatJudgeConfidence(e.judge)}`}
                        </Badge>
                      </span>
                    ) : (
                      <small className="text-[var(--weir-ink-3)]" title={e.judge_error}>未知</small>
                    )}
                  </TableCell>
                  <TableCell><Badge variant="soft" tone={tone}>{label}</Badge>{e.analysis && <small className="mt-1 block max-w-[28ch] whitespace-pre-wrap break-words">{e.analysis}</small>}</TableCell>
                  <TableCell>
                    {(e.status === "new" || e.status === "no_action") && (
                      <div className="flex flex-wrap gap-1">
                        <Button size="xs" variant="outline" disabled={!dshReady || !!q.data.analyzing || isBusy()} busy={isBusy(e.id) && acting === "analyze"} busyText="正在交给 dsh…" title={dshReady ? undefined : "需要先在「系统设置 → AI 与护栏 → dsh 服务与版本」启用并启动 dsh"} onClick={() => { setActing("analyze"); void act(e.id, `/admin/defense/events/${e.id}/analyze`, "已交给 dsh 分析"); }}>让 dsh 分析</Button>
                        <Button size="xs" variant="ghost" disabled={isBusy()} busy={isBusy(e.id) && acting === "dismiss"} busyText="正在忽略…" onClick={() => { setActing("dismiss"); void act(e.id, `/admin/defense/events/${e.id}/dismiss`, "已忽略"); }}>忽略</Button>
                      </div>
                    )}
                  </TableCell>
                </TableRow>
              );
            })}
          </TableBody>
        </Table>
      )}
    </Section>
  );
}

interface Block {
  key: string;
  ip: string;
  until: string;
  event_id: number;
  reason: string;
}

export function BlocksCard() {
  const blocksInterval = useLiveRefetch(15000, 120_000);
  const q = useQuery({ queryKey: ["defense-blocks"], queryFn: async () => (await api("/admin/defense/blocks")).blocks as Block[], refetchInterval: blocksInterval });
  const { run, isBusy } = useRowAction<string>({ refetch: q.refetch });
  const unblock = (b: Block) => run(b.key, () => api("/admin/defense/blocks/" + b.key, "DELETE"), `已解封 ${b.ip}`, { fail: "解封失败" });
  return (
    <Section title="当前封禁" description="只有你确认过的防御草稿会产生封禁，到期自动解除。VPS 的设备连接不受封禁影响。">
      {q.isPending || q.error ? <State loading={q.isPending} error={q.error} onRetry={() => q.refetch()} /> : q.data.length === 0 ? <State empty="没有封禁中的来源" /> : (
        <ul className="stack">
          {q.data.map((b) => (
            <li key={b.key} className="flex flex-wrap items-center justify-between gap-[var(--weir-space-2)] rounded-[var(--weir-radius)] border border-[var(--weir-line)] p-[var(--weir-space-2)]">
              <span><code>{b.ip}</code><small className="ml-2 text-[var(--weir-ink-3)]">到 {date(b.until)} · 事件 #{b.event_id}</small><small className="block whitespace-pre-wrap break-words">{b.reason}</small></span>
              <Button size="sm" variant="outline" disabled={isBusy()} busy={isBusy(b.key)} busyText="正在解封…" onClick={() => void unblock(b)}>解封</Button>
            </li>
          ))}
        </ul>
      )}
    </Section>
  );
}
