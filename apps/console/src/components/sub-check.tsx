// 订阅检查结果：中心用 mihomo -t / sing-box check 检查生成的 Clash / sing-box 订阅。
import { Badge, CodeBlock, InsetGroup, SkeletonList } from "@weir/ui";
import { api } from "../api";
import { date } from "../lib/models";
import { useLiveRefetch, useQuery } from "../lib/query";
import { State } from "./feedback";

export interface SubCheck {
  status: "passed" | "failed" | "unknown";
  kernel: string;
  version?: string;
  error?: string;
  at: string;
  ref: string;
  name: string;
  target: string;
}
const checkTone = { passed: ["通过", "ok"], failed: ["未通过", "bad"], unknown: ["未知", "neutral"] } as const;

export function SubCheckBadge({ check }: { check: Pick<SubCheck, "status" | "kernel" | "version"> }) {
  const [label, tone] = checkTone[check.status];
  return <Badge variant="soft" tone={tone}>{check.kernel === "mihomo" ? "mihomo -t" : "sing-box check"} · {label}</Badge>;
}

// SubChecks：中心用 mihomo -t / sing-box check 检查生成的 Clash / sing-box 订阅；这里列出各订阅最近一次的结果。
export function SubChecks() {
  const checksInterval = useLiveRefetch(60_000, 120_000);
  const q = useQuery({
    queryKey: ["sub-checks"],
    queryFn: () =>
      api("/admin/sub-checks") as Promise<{
        kernels: Record<string, { available: boolean; version?: string; error?: string }>;
        items: SubCheck[];
      }>,
    refetchInterval: checksInterval,
  });
  return (
    <InsetGroup title="订阅语法检查" description="客户端拉取 Clash / sing-box 订阅后，中心后台校验配置合法性（非 Linux 环境显示未知）。">
      {q.isPending || q.error ? (
        <State loading={q.isPending} error={q.error} onRetry={() => q.refetch()} skeleton={<SkeletonList rows={2} />} />
      ) : (
        <div className="stack">
          <div className="flex flex-wrap gap-[var(--weir-space-3)] text-meta">
            {Object.entries(q.data.kernels).map(([k, v]) => (
              <div key={k} className="inline-flex flex-wrap items-center gap-[var(--weir-space-2)]">
                <Badge variant="status" tone={v.available ? "ok" : "neutral"}>
                  {k}{v.available ? "" : " · 不可用"}
                </Badge>
                {v.available ? (
                  <code className="font-mono text-fine text-[var(--weir-ink-2)]">{v.version}</code>
                ) : (
                  <span className="text-[var(--weir-ink-3)]">{v.error || "未知"}</span>
                )}
              </div>
            ))}
          </div>
          {q.data.items.length === 0 ? (
            <small className="text-[var(--weir-ink-3)]">还没有检查记录：客户端拉取 Clash / sing-box 订阅后会出现在这里。</small>
          ) : (
            <ul className="group-list">
              {q.data.items.map((c) => (
                <li key={c.ref + c.target} className="group-row">
                  <div className="flex flex-wrap items-center gap-[var(--weir-space-2)]">
                    <strong className="text-body">{c.name}</strong>
                    <SubCheckBadge check={c} />
                    {c.version && <code className="text-meta">{c.version}</code>}
                    <small className="ml-auto tabular-nums text-[var(--weir-ink-3)]">{date(c.at)}</small>
                  </div>
                  {c.error && <CodeBlock className="mt-[var(--weir-space-2)] block max-h-40 max-w-full overflow-auto whitespace-pre-wrap break-all text-meta">{c.error}</CodeBlock>}
                </li>
              ))}
            </ul>
          )}
        </div>
      )}
    </InsetGroup>
  );
}

