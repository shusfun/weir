import { useState } from "react";
import { Trash2 } from "lucide-react";
import {
  Badge, Button, Field, Form, Input, InsetGroup, InsetRow, InsetRows, Notice,
  Table, TableBody, TableCell, TableHead, TableHeader, TableRow, useConfirm,
} from "@weir/ui";
import { api } from "../api";
import { useRowAction } from "../lib/action";
import { field, useConsoleContext } from "../lib/console-context";
import type { Health, ProxyView } from "../lib/core";
import { useUnsavedChanges } from "../lib/dirty";
import { formatByteRate } from "../lib/format-rate";
import { formatGateEligibility } from "../lib/gate-insights";
import { objectHref } from "../lib/objects";
import { proxyURL } from "../lib/proxy-targets";
import { formatProxyTypeLabel } from "../lib/sub-impact";
import { State } from "./feedback";
import { ExitSummary } from "./node-summary";
import { ObjectLink, dataObject } from "./object-link";
import { useDryRunConfirm } from "./sub-impact";

const healthText: Record<Health, string> = { ok: "可用", down: "不可用", unknown: "未知" };

// LegacyTypeExitsCard：仅当历史账号按协议整类挂过出口时展示清理入口，日常不再鼓励一刀切绑定协议。
export function LegacyTypeExitsCard({ base, view, onSaved }: { base: string; view: ProxyView; onSaved: () => void }) {
  const confirm = useConfirm();
  const { run, isBusy } = useRowAction<string>({ refetch: async () => onSaved() });
  const legacy = view.types.filter((t) => !!t.exit);
  if (legacy.length === 0) return null;
  return (
    <InsetGroup title="历史协议级出口" description="此前按整类协议绑定的出口已由「链式线路」替代；可保留或随时移除。">
      <InsetRows>
        {legacy.map((t) => (
          <InsetRow key={t.key} className="flex flex-wrap items-center justify-between gap-2">
            <span className="min-w-0">
              <strong>{t.label}</strong>
              <small className="ml-2 text-[var(--weir-ink-2)]">
                出口：<ExitSummary exit={t.exit!} />
              </small>
            </span>
            <Button
              size="sm"
              variant="destructive"
              aria-label={`去掉 ${t.label} 的出口`}
              disabled={isBusy()}
              busy={isBusy("exit:" + t.key)}
              busyText="正在去掉…"
              onClick={async () =>
                (await confirm({ title: `去掉「${t.label}」的出口？`, description: "这类节点恢复直接从 VPS 出去。", confirmText: "去掉", tone: "danger" })) &&
                run("exit:" + t.key, () => api(proxyURL(base, `/types/${encodeURIComponent(t.key)}/exit`), "DELETE", { revision: view.policy.revision }), "已去掉出口")
              }
            >
              <Trash2 />去掉出口
            </Button>
          </InsetRow>
        ))}
      </InsetRows>
    </InsetGroup>
  );
}

export function PolicyCard({ base, view, admin, onUpdated }: { base: string; view: ProxyView; admin: boolean; onUpdated: (view: ProxyView) => void }) {
  const [refresh, setRefresh] = useState(String(view.policy.auto.refresh_minutes));
  const [fieldErrors, setFieldErrors] = useState<Record<string, string>>({});
  const [formError, setFormError] = useState("");
  const dryRun = useDryRunConfirm();
  const dirty = refresh !== String(view.policy.auto.refresh_minutes);
  useUnsavedChanges(dirty);
  const path = proxyURL(base);
  const body = { ...view.policy, auto: { refresh_minutes: Number(refresh) } };
  useConsoleContext({ form: [field("refresh", "节点列表刷新间隔", refresh)] });
  return (
    <InsetGroup title="节点列表刷新">
      <Form
        busy={dryRun.busy}
        errors={fieldErrors}
        onSubmit={() => {
          setFieldErrors({});
          setFormError("");
          void dryRun.runPreview({
            path,
            method: "PUT",
            body,
            title: "保存节点列表刷新间隔？",
            description: "请核对对订阅与内核的影响后再确认保存。",
            confirmText: "确认保存",
            admin,
            fieldErrorCodes: ["invalid_refresh"],
            onFieldError: (error) => setFieldErrors({ refresh: error.message }),
            onPreviewAbort: (error) => setFormError(error instanceof Error ? error.message : String(error)),
            commit: async () => (await api(path, "PUT", body)) as ProxyView,
            onSuccess: onUpdated,
          });
        }}
      >
        <div className="flex flex-wrap items-end gap-2">
          <Field name="refresh" label="节点列表刷新间隔（分钟）" required hint="30–1440 分钟；分组结构变化需更新完整订阅。" className="min-w-0 flex-1 basis-56">
            <Input type="number" min={30} max={1440} step={1} required value={refresh} onChange={(e) => setRefresh(e.target.value)} />
          </Field>
          <Button type="submit" disabled={!dirty} busy={dryRun.busy} busyText={dryRun.previewing ? "正在预演…" : "正在保存"}>保存</Button>
        </div>
        {formError && <Notice tone="bad" role="status">{formError}</Notice>}
      </Form>
      {dryRun.dialog}
    </InsetGroup>
  );
}

// 速度排名只供展示；客户端成员顺序由统一订阅计划决定。
export function RankingCard({ view, admin }: { view: ProxyView; admin: boolean }) {
  const byRef = new Map(view.lines.map((line) => [line.ref, line]));
  return (
    <InsetGroup
      title="近 24 小时下载速度（有效分钟 P90）"
      description="近 24 小时已完成且下载至少 1 MiB 的有效分钟，按采样秒数计算速度后取 P90。速度仅作参考，不改变客户端节点与分组顺序。"
    >
      {view.ranking.length === 0 ? (
        <State empty="订阅里没有节点" detail="当前没有可统计的节点，或节点都不可用。" />
      ) : (
        <div>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead className="min-w-[var(--weir-gap-41)] text-right">名次</TableHead>
                <TableHead>节点</TableHead>
                <TableHead>类型</TableHead>
                <TableHead>状况</TableHead>
                <TableHead className="text-right">下载速度</TableHead>
                <TableHead className="text-right">有效分钟</TableHead>
                <TableHead>自动选择</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {view.ranking.map((r) => {
                const ref = {
                  type: (r.ref.startsWith("chain:") ? "chain" : "node") as "chain" | "node",
                  id: r.ref.startsWith("chain:") ? r.chain_id : r.node_id,
                  owner: view.user_id,
                  name: r.name,
                };
                return (
                <TableRow key={r.ref} {...dataObject({ type: ref.type, id: ref.id })}>
                  <TableCell className="text-right font-mono tabular-nums">{r.rank || "—"}</TableCell>
                  <TableCell>
                    <ObjectLink
                      admin={admin}
                      href={objectHref(ref, { admin }) ?? undefined}
                      to={ref}
                    />
                  </TableCell>
                  <TableCell>{formatProxyTypeLabel(r.type, view.types.find((t) => t.key === r.type)?.label)}</TableCell>
                  <TableCell>
                    <Badge variant="status" tone={r.health === "ok" ? "ok" : r.health === "down" ? "bad" : "neutral"}>{healthText[r.health]}</Badge>
                    {r.why && <p className="text-meta text-[var(--weir-ink-2)]">{r.why}</p>}
                  </TableCell>
                  <TableCell className="text-right tabular-nums">
                    {r.rate.minutes ? formatByteRate(r.rate.p90_bps) : "未知"}
                    {r.rate.from === "all" && <p className="text-meta text-[var(--weir-ink-2)]">全部用户</p>}
                  </TableCell>
                  <TableCell className="text-right tabular-nums">{r.rate.minutes || "—"}</TableCell>
                  <TableCell>
                    {(() => {
                      const line = byRef.get(r.ref);
                      const elig = formatGateEligibility(
                        {
                          reasons: r.reasons ?? line?.reasons,
                          warnings: r.warnings ?? line?.warnings,
                        },
                        { redactGateName: admin ? null : line?.gate_name },
                      );
                      if (elig.removed) {
                        return (
                          <div className="space-y-0.5">
                            <Badge variant="soft" tone="bad">已移出</Badge>
                            <p className="text-meta text-[var(--weir-bad-ink)]">{elig.label}</p>
                            {elig.warnings.length > 0 && (
                              <p className="text-meta text-[var(--weir-warn-ink)]">排在后面：{elig.warnings.join("、")}</p>
                            )}
                          </div>
                        );
                      }
                      return (
                        <div className="space-y-0.5">
                          <div>{r.auto ? "在" : <span className="text-[var(--weir-ink-3)]">不在</span>}</div>
                          {elig.warnings.length > 0 && (
                            <p className="text-meta text-[var(--weir-warn-ink)]">{elig.label}</p>
                          )}
                        </div>
                      );
                    })()}
                  </TableCell>
                </TableRow>
                );
              })}
            </TableBody>
          </Table>
        </div>
      )}
    </InsetGroup>
  );
}
