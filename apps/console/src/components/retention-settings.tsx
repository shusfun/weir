import { useId, useMemo } from "react";
import { Link } from "react-router-dom";
import {
  Button,
  Field,
  Form,
  FormGrid,
  Input,
  Notice,
  TextLink,
} from "@weir/ui";
import { api, isConflict } from "../api";
import { useQuery } from "../lib/query";
import { useDraft } from "../lib/dirty";
import { useFormAction } from "../lib/action";
import { field, useConsoleContext } from "../lib/console-context";
import type { components } from "../lib/contracts/public.gen";
import { useDialogFooterActions } from "./save-status";
import { Section } from "./system-settings";
import { State } from "./feedback";

type Document = components["schemas"]["RetentionDocument"];
type Policy = Document["policy"];
const fields: { key: keyof Policy; label: string; min: number; max: number; hint?: string }[] = [
  { key: "observation_days", label: "观测记录（天）", min: 1, max: 90 },
  { key: "task_days", label: "已结束任务（天）", min: 1, max: 90 },
  { key: "laya_days", label: "Laya 部署历史（天）", min: 1, max: 90 },
  { key: "detail_days", label: "精细采样保留（天）", min: 1, max: 30, hint: "1–30 天，默认 7 天（含客户端位置分钟数据）" },
  { key: "hourly_days", label: "小时聚合保留（天）", min: 7, max: 90, hint: "7–90 天，默认 30 天（须 ≥ 精细采样）" },
  { key: "daily_days", label: "日聚合保留（天）", min: 30, max: 90, hint: "30–90 天，默认 90 天（须 ≥ 小时聚合）" },
  { key: "pull_days", label: "订阅拉取历史（天）", min: 30, max: 90 },
  { key: "audit_days", label: "操作审计（天）", min: 0, max: 3650, hint: "0 表示保留；启用清理时至少 30 天" },
  { key: "max_records", label: "观测与任务历史上限", min: 100, max: 1000000 },
];

export function RetentionSettings() {
  const q = useQuery({ queryKey: ["retention-policy"], queryFn: () => api("/admin/settings/retention") as Promise<Document> });
  return (
    <div className="stack">
      <Section title="历史保留策略" description="保存后在下一轮维护生效，按精细采样 / 小时聚合 / 日聚合三层策略分批清理历史；待执行与恢复记录保留。">
        {q.isPending || q.error ? <State loading={q.isPending} error={q.error} onRetry={() => q.refetch()} /> : <RetentionForm value={q.data} />}
      </Section>
      <p className="m-0 text-meta text-[var(--weir-ink-2)]">
        本页仅配置历史数据自动保留期限，不执行归档清理；如需查看、单台清理或全部清空已退役 VPS 归档，请前往{" "}
        <TextLink render={<Link to="/ops/observe?tab=archives" />}>运行观测 → 退役归档</TextLink>。
      </p>
    </div>
  );
}

function RetentionForm({ value }: { value: Document }) {
  const formId = useId();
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
  const conflict = isConflict(save.raw);
  const footerActions = useMemo(
    () => (
      <>
        {conflict && (
          <Button
            type="button"
            variant="outline"
            busy={reload.busy}
            disabled={save.busy}
            onClick={() => void reload.submit()}
          >
            载入最新策略
          </Button>
        )}
        <Button
          type="submit"
          form={formId}
          disabled={!draft.changed || hasTierOrderError || reload.busy}
          busy={save.busy}
          busyText="正在保存…"
        >
          保存保留策略
        </Button>
      </>
    ),
    [conflict, draft.changed, formId, hasTierOrderError, reload.busy, save.busy],
  );
  useDialogFooterActions(footerActions);
  return (
    <Form
      id={formId}
      busy={save.busy || reload.busy}
      errors={save.errors}
      onSubmit={() => {
        if (!hasTierOrderError) void save.submit();
      }}
      data-tour="retention-policy"
    >
      <Notice>缩短保留期会在后续维护中删除历史，无法撤销。审计默认保留；授权事实、凭据和待恢复任务不按普通历史清理。</Notice>
      <FormGrid cols={3} className="items-start">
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
      {conflict && <Notice tone="bad">策略已被其他管理员修改。当前输入已保留，请点击底栏「载入最新策略」核对后再保存。</Notice>}
      {reload.error && <Notice tone="bad">{reload.error}</Notice>}
    </Form>
  );
}
