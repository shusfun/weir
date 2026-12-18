import { useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import {
  ActionGroup,
  Badge,
  Button,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogTitle,
  Field,
  Form,
  FormGrid,
  Input,
  InsetGroup,
  InsetRow,
  InsetRows,
  Notice,
  SlideToConfirm,
  useToast,
} from "@weir/ui";
import { Trash2 } from "lucide-react";
import { api, isConflict } from "../api";
import { useQuery } from "../lib/query";
import { useDraft } from "../lib/dirty";
import { useFormAction } from "../lib/action";
import { field, useConsoleContext } from "../lib/console-context";
import type { GateArchiveItem } from "../lib/core";
import { date } from "../lib/models";
import { formatHost, usePrivacy } from "../lib/privacy";
import type { components } from "../lib/contracts/public.gen";
import { Section } from "./system-settings";
import { State } from "./feedback";

type Document = components["schemas"]["RetentionDocument"];
type Policy = Document["policy"];
const fields: { key: keyof Policy; label: string; min: number; max: number; hint?: string }[] = [
  { key: "observation_days", label: "观测记录（天）", min: 1, max: 90 },
  { key: "task_days", label: "已结束任务（天）", min: 1, max: 90 },
  { key: "laya_days", label: "Laya 部署历史（天）", min: 1, max: 90 },
  { key: "detail_days", label: "精细采样保留（天）", min: 1, max: 30, hint: "1–30 天，默认 7 天（分钟级原始采样）" },
  { key: "hourly_days", label: "小时聚合保留（天）", min: 7, max: 90, hint: "7–90 天，默认 30 天（须 ≥ 精细采样天数）" },
  { key: "daily_days", label: "日聚合保留（天）", min: 30, max: 90, hint: "30–90 天，默认 90 天（须 ≥ 小时聚合天数）" },
  { key: "pull_days", label: "订阅拉取历史（天）", min: 30, max: 90 },
  { key: "audit_days", label: "操作审计（天）", min: 0, max: 3650, hint: "0 表示保留；启用清理时至少保留 30 天。" },
  { key: "max_records", label: "观测与任务历史数量上限", min: 100, max: 1000000 },
];

function archivePlaceText(place: GateArchiveItem["place"]): string {
  if (!place) return "地域未知";
  if (typeof place === "string") return place || "地域未知";
  if (!place.known) return "地域未知";
  return [place.country, place.region, place.city, place.isp].filter(Boolean).join(" · ") || "地域未知";
}

export function RetentionSettings() {
  const q = useQuery({ queryKey: ["retention-policy"], queryFn: () => api("/admin/settings/retention") as Promise<Document> });
  return (
    <div className="stack">
      <Section title="历史保留策略" description="保存后在下一轮维护生效，按精细采样 / 小时聚合 / 日聚合三层策略分批清理历史；待执行与恢复记录保留。">
        {q.isPending || q.error ? <State loading={q.isPending} error={q.error} onRetry={() => q.refetch()} /> : <RetentionForm value={q.data} />}
      </Section>
      <ArchivedGatesSection />
    </div>
  );
}

function RetentionForm({ value }: { value: Document }) {
  const draft = useDraft(value);
  const p = draft.value.policy;
  useConsoleContext({ form: fields.map(f => field(f.key, f.label, p[f.key])) });
  const hourlyError = p.hourly_days < p.detail_days ? "小时聚合保留天数不能小于精细采样保留天数" : "";
  const dailyError = p.daily_days < p.hourly_days ? "日聚合保留天数不能小于小时聚合保留天数" : "";
  const hasTierOrderError = Boolean(hourlyError || dailyError);

  const save = useFormAction(() => api("/admin/settings/retention", "PUT", draft.value) as Promise<Document>, {
    ok: "保留策略已保存", invalidate: [["retention-policy"]],
    fields: {
      retention_audit_days_invalid: "audit_days",
      retention_policy_invalid: "detail_days",
    },
    onSuccess: result => draft.commit(result),
  });
  const reload = useFormAction(() => api("/admin/settings/retention") as Promise<Document>, {
    invalidate: [["retention-policy"]], onSuccess: result => { draft.commit(result); save.reset(); },
  });
  return (
    <Form
      busy={save.busy || reload.busy}
      errors={save.errors}
      onSubmit={() => {
        if (!hasTierOrderError) void save.submit();
      }}
      data-tour="retention-policy"
    >
      <Notice>缩短保留期会在后续维护中删除历史，无法撤销。审计默认保留；授权事实、凭据和待恢复任务不按普通历史清理。</Notice>
      <FormGrid>
        {fields.map(f => {
          const customError = f.key === "hourly_days" ? hourlyError : f.key === "daily_days" ? dailyError : "";
          return (
            <Field key={f.key} name={f.key} label={f.label} required hint={f.hint ?? `${f.min}–${f.max}`} customError={customError}>
              <Input
                type="number"
                min={f.min}
                max={f.max}
                step={1}
                required
                value={p[f.key]}
                onChange={e => draft.set(old => ({ ...old, policy: { ...old.policy, [f.key]: Number(e.target.value) } }))}
              />
            </Field>
          );
        })}
      </FormGrid>
      <Button type="submit" disabled={!draft.changed || hasTierOrderError} busy={save.busy} busyText="正在保存…">保存保留策略</Button>
      {isConflict(save.raw) && <Button type="button" variant="outline" busy={reload.busy} onClick={() => void reload.submit()}>载入最新策略</Button>}
      {save.error && <Notice tone="bad">{isConflict(save.raw) ? "策略已被其他管理员修改。当前输入已保留，请核对最新策略后再保存。" : save.error}</Notice>}
      {reload.error && <Notice tone="bad">{reload.error}</Notice>}
    </Form>
  );
}

function ArchivedGatesSection() {
  const client = useQueryClient();
  const toast = useToast();
  const { masked } = usePrivacy();
  const [confirmTarget, setConfirmTarget] = useState<GateArchiveItem | "all" | null>(null);
  const [deleting, setDeleting] = useState(false);
  const [deleteError, setDeleteError] = useState("");

  const archives = useQuery({
    queryKey: ["gate-archives"],
    queryFn: async () => ((await api("/admin/gate-archives"))?.items ?? []) as GateArchiveItem[],
  });

  const items = archives.data ?? [];

  async function executeCleanup() {
    if (!confirmTarget || deleting) return;
    setDeleting(true);
    setDeleteError("");
    try {
      if (confirmTarget === "all") {
        await api("/admin/gate-archives", "DELETE");
        toast("已清空全部退役 VPS 历史归档", { tone: "ok" });
      } else {
        await api(`/admin/gate-archives/${confirmTarget.gate_id}`, "DELETE");
        toast(`已清理「${confirmTarget.name}」归档`, { tone: "ok" });
      }
      setConfirmTarget(null);
      await client.invalidateQueries({ queryKey: ["gate-archives"] });
    } catch (err) {
      setDeleteError(err instanceof Error ? err.message : String(err));
    } finally {
      setDeleting(false);
    }
  }

  return (
    <InsetGroup
      data-tour="gate-archives"
      title={`已退役 VPS 历史归档（${items.length}）`}
      description="删除 VPS 后仅保留已聚合的 30d/90d 历史趋势、每日流量与速率探针记录（不包含已销毁的密钥或凭据），清理后不可恢复。"
      actions={
        items.length > 0 ? (
          <Button
            size="sm"
            variant="destructive"
            onClick={() => {
              setDeleteError("");
              setConfirmTarget("all");
            }}
          >
            <Trash2 />
            一键清空全部
          </Button>
        ) : undefined
      }
    >
      {archives.isPending || archives.error ? (
        <State loading={archives.isPending} error={archives.error} onRetry={() => void archives.refetch()} />
      ) : items.length === 0 ? (
        <State empty="暂无已退役 VPS 历史归档" detail="退役并删除过的 VPS 若留有聚合历史，会列在此处供追溯或按需清理。" />
      ) : (
        <InsetRows>
          {items.map((item) => {
            const nodeList = item.node_names ?? [];
            const assetSummary = [
              item.asset?.provider_name,
              item.asset?.renewal_cycle,
              item.asset?.billing_note,
            ].filter(Boolean).join(" · ");
            return (
              <InsetRow key={item.gate_id} className="flex flex-wrap items-start justify-between gap-3">
                <div className="min-w-0 flex-1 space-y-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <strong className="text-body">{item.name}</strong>
                    <Badge variant="soft" tone="neutral">{item.role === "scout" ? "Scout 探针" : "VPS"}</Badge>
                    {item.arch && <Badge variant="soft" tone="neutral">{item.arch}</Badge>}
                    <span className="text-meta text-[var(--weir-ink-3)]">删除于 {date(item.deleted_at)}</span>
                  </div>
                  <div className="flex flex-wrap items-center gap-x-3 gap-y-0.5 text-meta text-[var(--weir-ink-3)]">
                    <span>{archivePlaceText(item.place)}</span>
                    {item.public_host && <span className="font-mono">{formatHost(item.public_host, masked)}</span>}
                    {assetSummary && <span>资产：{assetSummary}</span>}
                  </div>
                  <small className="block text-[var(--weir-ink-3)]">
                    保留聚合：30d/90d 历史趋势、每日流量与速率探针
                    {nodeList.length > 0 ? ` · 原含节点 ${nodeList.slice(0, 4).join("、")}${nodeList.length > 4 ? ` 等 ${nodeList.length} 个` : ""}` : ""}
                  </small>
                </div>
                <ActionGroup wrap={false}>
                  <Button
                    size="sm"
                    variant="outline"
                    onClick={() => {
                      setDeleteError("");
                      setConfirmTarget(item);
                    }}
                  >
                    清理归档
                  </Button>
                </ActionGroup>
              </InsetRow>
            );
          })}
        </InsetRows>
      )}

      <Dialog open={confirmTarget !== null} onOpenChange={(open) => !open && !deleting && setConfirmTarget(null)}>
        <DialogContent size="sm">
          <DialogTitle>
            {confirmTarget === "all"
              ? `清空全部 ${items.length} 条退役归档？`
              : `清理「${confirmTarget?.name ?? ""}」历史归档？`}
          </DialogTitle>
          <DialogDescription>
            清理后将永久删除对应已退役 VPS 的历史聚合采样、每日流量、速率与探针记录，无法撤销。
          </DialogDescription>
          <div className="stack">
            <SlideToConfirm
              tone="danger"
              busy={deleting}
              label={confirmTarget === "all" ? "向右滑动确认清空全部归档" : "向右滑动确认清理归档"}
              busyLabel="正在清理…"
              onConfirm={executeCleanup}
            />
            {deleteError && <Notice tone="bad">{deleteError}</Notice>}
          </div>
          <DialogFooter>
            <Button type="button" variant="ghost" disabled={deleting} onClick={() => setConfirmTarget(null)}>
              取消
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </InsetGroup>
  );
}
