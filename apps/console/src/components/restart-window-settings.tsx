// 系统设置 · 数据与运维 · 重启等待窗口弹窗。
// 支持：等待低峰开关、最长等待时长（1–240 分钟）、低峰判断（自动近 1 小时最低连接数 / 固定连接数 0–100000）以及待生效 VPS 立即重启。
import { useId, useMemo, useState } from "react";
import {
  Button,
  ChoiceCard,
  Field,
  Form,
  FormSection,
  Input,
  InsetRow,
  InsetRows,
  Radio,
  RadioGroup,
  SkeletonList,
  SwitchField,
  useConfirm,
} from "@weir/ui";
import { useQueryClient } from "@tanstack/react-query";
import { ApiError, api, clause } from "../api";
import { useFormAction, useRowAction } from "../lib/action";
import { field, useConsoleContext } from "../lib/console-context";
import { useDraft } from "../lib/dirty";
import { useQuery } from "../lib/query";
import {
  applyGateRestartWindowNow,
  formatRestartWindowMeta,
  formatRestartWindowStatus,
  getRestartWindowSettings,
  updateRestartWindowSettings,
  type RestartWindowSettings,
} from "../lib/restart-window";
import {
  RESTART_WINDOW_MAX_THRESHOLD,
  RESTART_WINDOW_MAX_WAIT_MINUTES,
  RESTART_WINDOW_MIN_THRESHOLD,
  RESTART_WINDOW_MIN_WAIT_MINUTES,
  formatRestartWindowSummary,
  getPendingRestartWindowGates,
  hasRestartWindowFormErrors,
  restartWindowFormToSettings,
  restartWindowSettingsToForm,
  validateRestartWindowForm,
  type GateWithRestartWindow,
  type RestartWindowRowState,
} from "../lib/restart-window-form";
import { State } from "./feedback";
import { ObjectLink } from "./object-link";
import { useDialogFooterActions } from "./save-status";
import { Section } from "./system-settings";

function useRestartWindowSettingsQuery() {
  return useQuery({
    queryKey: ["restart-window-settings"],
    queryFn: getRestartWindowSettings,
  });
}

function useRestartWindowGatesQuery() {
  return useQuery({
    queryKey: ["gates"],
    queryFn: async () => (await api("/admin/gates")).items as GateWithRestartWindow[],
  });
}

/** 系统设置「数据与运维」行尾摘要：读取失败按 read() 口径显示，待生效台数读不到显「未知」。 */
export function useRestartWindowRowState(): RestartWindowRowState {
  const settingsQ = useRestartWindowSettingsQuery();
  const gatesQ = useRestartWindowGatesQuery();
  if (settingsQ.error) return { text: `读取失败：${clause(settingsQ.error)}`, tone: "bad" };
  if (settingsQ.isPending || settingsQ.data === undefined) return { text: "正在读取", tone: "plain" };
  const pendingCount =
    !gatesQ.error && !gatesQ.isPending && Array.isArray(gatesQ.data)
      ? getPendingRestartWindowGates(gatesQ.data).length
      : null;
  return formatRestartWindowSummary(settingsQ.data, pendingCount);
}

export function RestartWindowSettingsCard() {
  const settingsQ = useRestartWindowSettingsQuery();
  const gatesQ = useRestartWindowGatesQuery();
  return (
    <div className="stack">
      <Section
        title="重启等待窗口"
        description="改路由、改入站等需要重启内核的变更，默认等 VPS 活跃连接数降到低峰或等满最长时限再下发；安全类变更不等。"
      >
        {settingsQ.isPending || settingsQ.error || settingsQ.data === undefined ? (
          <State
            loading={settingsQ.isPending}
            error={settingsQ.error}
            onRetry={() => void settingsQ.refetch()}
            skeleton={<SkeletonList rows={3} lines={2} action={false} />}
          />
        ) : (
          <RestartWindowForm value={settingsQ.data} />
        )}
      </Section>
      <PendingRestartGatesSection
        loading={gatesQ.isPending}
        error={gatesQ.error}
        gates={gatesQ.data}
        onRetry={() => void gatesQ.refetch()}
      />
    </div>
  );
}

function RestartWindowForm({ value }: { value: RestartWindowSettings }) {
  const formId = useId();
  const initialForm = useMemo(() => restartWindowSettingsToForm(value), [value]);
  const draft = useDraft(initialForm);
  const form = draft.value;
  const errors = useMemo(() => validateRestartWindowForm(form), [form]);
  const hasErrors = hasRestartWindowFormErrors(errors);

  useConsoleContext({
    form: [
      field("enabled", "等待低峰后再重启", form.enabled),
      field("max_wait_minutes", "最长等待（分钟）", form.maxWaitMinutes),
      field("threshold_mode", "低峰判断", form.thresholdMode),
      field("threshold", "固定连接数阈值", form.thresholdMode === "auto" ? null : form.threshold),
    ],
  });

  const save = useFormAction(
    () => updateRestartWindowSettings(restartWindowFormToSettings(draft.value)),
    {
      ok: "重启等待窗口设置已保存",
      invalidate: [["restart-window-settings"], ["gates"]],
      fields: {
        invalid_restart_window: "max_wait_minutes",
      },
      onSuccess: (result) => draft.commit(restartWindowSettingsToForm(result)),
    },
  );

  const footerActions = useMemo(
    () => (
      <Button
        type="submit"
        form={formId}
        disabled={!draft.changed || hasErrors}
        busy={save.busy}
        busyText="正在保存…"
      >
        保存设置
      </Button>
    ),
    [draft.changed, formId, hasErrors, save.busy],
  );
  useDialogFooterActions(footerActions);

  return (
    <Form
      id={formId}
      busy={save.busy}
      errors={save.errors}
      onSubmit={() => {
        if (!hasErrors) void save.submit();
      }}
      data-tour="restart-window-settings"
    >
      <SwitchField
        placement="end"
        label="等待低峰后再重启"
        description="关闭后，需要重启内核的变更会立即下发；安全类变更始终不等。"
        checked={form.enabled}
        onCheckedChange={(checked) => draft.set((old) => ({ ...old, enabled: checked }))}
      />
      <Field
        label="最长等待（分钟）"
        name="max_wait_minutes"
        required
        hint={`${RESTART_WINDOW_MIN_WAIT_MINUTES}–${RESTART_WINDOW_MAX_WAIT_MINUTES} 分钟；未降到低峰线时，到时限后自动重启。`}
        customError={errors.maxWaitMinutes}
      >
        <Input
          type="number"
          inputMode="numeric"
          min={RESTART_WINDOW_MIN_WAIT_MINUTES}
          max={RESTART_WINDOW_MAX_WAIT_MINUTES}
          step={1}
          required
          value={form.maxWaitMinutes}
          onChange={(e) => draft.set((old) => ({ ...old, maxWaitMinutes: e.target.value }))}
        />
      </Field>
      <Field
        label="低峰判断"
        name="threshold"
        hint="选「自动」时，由中心按各 VPS 近 1 小时最低连接数自动判断低峰线。"
      >
        <RadioGroup
          aria-label="低峰判断"
          value={form.thresholdMode}
          onValueChange={(next) =>
            draft.set((old) => ({
              ...old,
              thresholdMode: next === "fixed" ? "fixed" : "auto",
            }))
          }
          className="grid gap-2 sm:grid-cols-2"
        >
          <ChoiceCard selected={form.thresholdMode === "auto"} render={<label />} className="min-w-0 flex-row items-start gap-2.5 px-3 py-2.5">
            <Radio value="auto" className="mt-0.5 shrink-0" />
            <span className="grid min-w-0 gap-0.5">
              <strong className="text-body font-semibold leading-snug">自动（近 1 小时最低连接数）</strong>
              <small className="text-fine text-[var(--weir-ink-3)] leading-snug">按各 VPS 自身近 1 小时低谷判断</small>
            </span>
          </ChoiceCard>
          <ChoiceCard selected={form.thresholdMode === "fixed"} render={<label />} className="min-w-0 flex-row items-start gap-2.5 px-3 py-2.5">
            <Radio value="fixed" className="mt-0.5 shrink-0" />
            <span className="grid min-w-0 gap-0.5">
              <strong className="text-body font-semibold leading-snug">固定连接数</strong>
              <small className="text-fine text-[var(--weir-ink-3)] leading-snug">活跃连接数不高于设定值时重启</small>
            </span>
          </ChoiceCard>
        </RadioGroup>
      </Field>
      {form.thresholdMode === "fixed" && (
        <Field
          label="固定连接数阈值"
          name="threshold_value"
          required
          hint={`${RESTART_WINDOW_MIN_THRESHOLD}–${RESTART_WINDOW_MAX_THRESHOLD} 条连接；填写 0 表示无活跃连接时再重启。`}
          customError={errors.threshold}
        >
          <Input
            type="number"
            inputMode="numeric"
            min={RESTART_WINDOW_MIN_THRESHOLD}
            max={RESTART_WINDOW_MAX_THRESHOLD}
            step={1}
            required
            value={form.threshold}
            onChange={(e) => draft.set((old) => ({ ...old, threshold: e.target.value }))}
          />
        </Field>
      )}
    </Form>
  );
}

function PendingRestartGatesSection({
  loading,
  error,
  gates,
  onRetry,
}: {
  loading: boolean;
  error: unknown;
  gates: GateWithRestartWindow[] | undefined;
  onRetry: () => void;
}) {
  const confirm = useConfirm();
  const queryClient = useQueryClient();
  const applyAction = useRowAction<number>({
    invalidate: [["gates"], ["restart-window-settings"]],
  });
  const [rowErrors, setRowErrors] = useState<Record<number, string>>({});
  const pendingGates = useMemo(() => getPendingRestartWindowGates(gates), [gates]);

  const applyNow = async (gate: GateWithRestartWindow & { restart_window: NonNullable<GateWithRestartWindow["restart_window"]> }) => {
    const activeConns = gate.restart_window.active_connections;
    if (
      !(await confirm({
        title: `立即重启「${gate.name}」？`,
        description: "立即重启内核，这台 VPS 上所有连接会断开一次",
        confirmText: "立即重启",
        tone: "danger",
        impact: [
          {
            label: "会断开的连接",
            value: typeof activeConns === "number" && Number.isFinite(activeConns) ? `${activeConns} 条` : null,
            tone: "warn",
          },
          { label: "影响的 VPS", value: gate.name || null },
          { label: "客户端要做的", value: null },
        ],
      }))
    ) {
      return;
    }
    setRowErrors((prev) => {
      if (!(gate.id in prev)) return prev;
      const next = { ...prev };
      delete next[gate.id];
      return next;
    });
    await applyAction.run(
      gate.id,
      async () => {
        try {
          await applyGateRestartWindowNow(gate.id);
          void queryClient.invalidateQueries({ queryKey: ["gate", gate.id] });
        } catch (err) {
          const message = err instanceof Error ? err.message : clause(err);
          setRowErrors((prev) => ({ ...prev, [gate.id]: message }));
          if (err instanceof ApiError && err.code === "restart_window_not_pending") {
            void Promise.all([
              queryClient.invalidateQueries({ queryKey: ["gates"] }),
              queryClient.invalidateQueries({ queryKey: ["restart-window-settings"] }),
              queryClient.invalidateQueries({ queryKey: ["gate", gate.id] }),
            ]);
          }
          throw err;
        }
      },
      "已请求立即重启",
      { fail: "立即重启请求失败" },
    );
  };

  return (
    <FormSection title="待生效的 VPS" description="已暂停下发、等待连接数降到低峰的内核变更。">
      {loading || error ? (
        <State
          loading={loading}
          error={error}
          onRetry={onRetry}
          skeleton={<SkeletonList rows={2} lines={2} action />}
        />
      ) : pendingGates.length === 0 ? (
        <p className="m-0 text-meta text-[var(--weir-ink-3)]">当前没有等待低峰的变更</p>
      ) : (
        <InsetRows as="ul">
          {pendingGates.map((gate) => {
            const rowError = rowErrors[gate.id];
            return (
              <InsetRow as="li" key={gate.id} className="grid gap-1.5">
                <div className="flex min-w-0 flex-col gap-2 sm:flex-row sm:items-center sm:justify-between sm:gap-3">
                  <div className="grid min-w-0 flex-1 gap-0.5">
                    <div className="flex min-w-0 flex-wrap items-baseline gap-x-2 gap-y-0.5">
                      <strong className="min-w-0 truncate text-body font-medium text-[var(--weir-ink)]">
                        <ObjectLink to={{ type: "gate", id: gate.id, name: gate.name }} />
                      </strong>
                      <span className="text-meta tabular-nums text-[var(--weir-ink-2)]">
                        {formatRestartWindowStatus(gate.restart_window)}
                      </span>
                    </div>
                    <small className="text-meta tabular-nums text-[var(--weir-ink-3)]">
                      {formatRestartWindowMeta(gate.restart_window)}
                    </small>
                  </div>
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    className="w-fit shrink-0 whitespace-nowrap"
                    busy={applyAction.isBusy(gate.id)}
                    busyText="正在请求…"
                    disabled={applyAction.isBusy() && !applyAction.isBusy(gate.id)}
                    onClick={() => void applyNow(gate)}
                  >
                    立即重启
                  </Button>
                </div>
                {rowError && (
                  <p role="alert" className="m-0 text-meta text-[var(--weir-bad-ink)]">
                    {rowError}
                  </p>
                )}
              </InsetRow>
            );
          })}
        </InsetRows>
      )}
    </FormSection>
  );
}
