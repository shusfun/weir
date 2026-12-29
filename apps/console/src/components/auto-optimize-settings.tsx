// 系统设置 · AI 与护栏 · 自优化护栏弹窗。
// 支持模式切换（关闭 / 影子 / 自动）与四个数值护栏，PUT 携带 revision，409 冲突时提示并重新读取。
import { useId, useMemo, useState } from "react";
import {
  useQuery as useStrictQuery,
  useQueryClient,
} from "@tanstack/react-query";
import {
  Button,
  ChoiceCard,
  Field,
  Form,
  FormGrid,
  Input,
  Notice,
  PageState,
  Radio,
  RadioGroup,
  SkeletonList,
  useToast,
} from "@weir/ui";
import { ApiError, clause } from "../api";
import { useFormAction } from "../lib/action";
import { field, useConsoleContext } from "../lib/console-context";
import { useDraft } from "../lib/dirty";
import {
  AUTO_OPTIMIZE_QUERY_KEYS,
  getAutoOptimizeOverview,
  getAutoOptimizeSettings,
  isAutoOptimizeForbidden,
  isAutoOptimizeMode,
  updateAutoOptimizeSettings,
  type AutoOptimizeRowState,
  type AutoOptimizeSettings,
} from "../lib/auto-optimize";
import { formatAutoOptimizeSettingsSummary } from "../lib/auto-optimize-format";
import {
  AUTO_OPTIMIZE_CIRCUIT_MAX,
  AUTO_OPTIMIZE_CIRCUIT_MIN,
  AUTO_OPTIMIZE_COOLDOWN_MAX,
  AUTO_OPTIMIZE_COOLDOWN_MIN,
  AUTO_OPTIMIZE_HOURLY_MAX,
  AUTO_OPTIMIZE_HOURLY_MIN,
  AUTO_OPTIMIZE_MIN_GATES_MAX,
  AUTO_OPTIMIZE_MIN_GATES_MIN,
  autoOptimizeFormToSettings,
  autoOptimizeSettingsToForm,
  hasAutoOptimizeFormErrors,
  resolveAutoOptimizeServerField,
  saveAutoOptimizeSettingsWithConflictRefresh,
  validateAutoOptimizeForm,
} from "../lib/auto-optimize-form";
import { State } from "./feedback";
import { useDialogFooterActions } from "./save-status";
import { Section } from "./system-settings";

function useAutoOptimizeSettingsQuery() {
  return useStrictQuery({
    queryKey: AUTO_OPTIMIZE_QUERY_KEYS.settings,
    queryFn: getAutoOptimizeSettings,
    retry: false,
  });
}

/** 系统设置「AI 与护栏」行尾摘要。 */
export function useAutoOptimizeRowState(): AutoOptimizeRowState {
  const settingsQ = useAutoOptimizeSettingsQuery();
  const overviewQ = useStrictQuery({
    queryKey: AUTO_OPTIMIZE_QUERY_KEYS.overview,
    queryFn: getAutoOptimizeOverview,
    retry: false,
  });
  if (settingsQ.error) {
    if (isAutoOptimizeForbidden(settingsQ.error))
      return { text: "无权限", tone: "plain" };
    return { text: `读取失败：${clause(settingsQ.error)}`, tone: "bad" };
  }
  if (settingsQ.isPending || settingsQ.data === undefined)
    return { text: "正在读取", tone: "plain" };
  return formatAutoOptimizeSettingsSummary(
    settingsQ.data,
    overviewQ.data?.circuit ?? null,
  );
}

export function AutoOptimizeSettingsCard() {
  const settingsQ = useAutoOptimizeSettingsQuery();
  const forbidden = settingsQ.error && isAutoOptimizeForbidden(settingsQ.error);
  return (
    <Section
      title="自优化护栏"
      description="自动优化只能执行加资源类动作，砍资源类动作仍只出草稿；上线建议先用影子模式观察。"
    >
      {forbidden ? (
        <PageState
          kind="forbidden"
          title="无权修改自优化护栏"
          detail="需要管理员权限才能修改自优化护栏。"
        />
      ) : settingsQ.isPending ||
        settingsQ.error ||
        settingsQ.data === undefined ? (
        <State
          loading={settingsQ.isPending}
          error={settingsQ.error}
          onRetry={() => void settingsQ.refetch()}
          skeleton={<SkeletonList rows={3} lines={2} action={false} />}
        />
      ) : (
        <AutoOptimizeSettingsForm value={settingsQ.data} />
      )}
    </Section>
  );
}

function AutoOptimizeSettingsForm({ value }: { value: AutoOptimizeSettings }) {
  const formId = useId();
  const queryClient = useQueryClient();
  const toast = useToast();
  const [conflictNotice, setConflictNotice] = useState("");
  const initialForm = useMemo(() => autoOptimizeSettingsToForm(value), [value]);
  const draft = useDraft(initialForm);
  const form = draft.value;
  const errors = useMemo(() => validateAutoOptimizeForm(form), [form]);
  const hasErrors = hasAutoOptimizeFormErrors(errors);

  useConsoleContext({
    form: [
      field("mode", "运行模式", form.mode),
      field("hourly_limit", "每小时上限", form.hourlyLimit),
      field(
        "target_cooldown_minutes",
        "单目标冷却（分钟）",
        form.targetCooldownMinutes,
      ),
      field("circuit_threshold", "连续失败熔断阈值", form.circuitThreshold),
      field(
        "min_independent_gates",
        "池最少独立 VPS",
        form.minIndependentGates,
      ),
    ],
  });

  const save = useFormAction(
    async () => {
      setConflictNotice("");
      return saveAutoOptimizeSettingsWithConflictRefresh({
        save: () =>
          updateAutoOptimizeSettings(
            autoOptimizeFormToSettings(draft.value, value.revision),
          ),
        refetch: () =>
          queryClient.fetchQuery({
            queryKey: AUTO_OPTIMIZE_QUERY_KEYS.settings,
            queryFn: getAutoOptimizeSettings,
            staleTime: 0,
          }),
        onRefreshed: async (fresh) => {
          draft.commit(autoOptimizeSettingsToForm(fresh));
          await queryClient.invalidateQueries({
            queryKey: AUTO_OPTIMIZE_QUERY_KEYS.overview,
          });
        },
        onConflict: (msg) => {
          setConflictNotice(msg);
          toast(msg, { tone: "warn" });
        },
      });
    },
    {
      ok: "自优化护栏已保存",
      invalidate: [
        AUTO_OPTIMIZE_QUERY_KEYS.settings,
        AUTO_OPTIMIZE_QUERY_KEYS.overview,
      ],
      onSuccess: (result) => {
        setConflictNotice("");
        draft.commit(autoOptimizeSettingsToForm(result));
      },
    },
  );

  // 仅当后端显式返回合法字段名时才挂到对应字段，否则作为表单级错误展示。
  const serverField = save.raw instanceof ApiError ? resolveAutoOptimizeServerField(save.raw.extra) : undefined;
  const formErrors = useMemo(() => (serverField && save.error ? { [serverField]: save.error } : undefined), [serverField, save.error]);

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
      errors={formErrors}
      onSubmit={() => {
        if (!hasErrors) void save.submit();
      }}
      data-tour="auto-optimize-settings"
    >
      {conflictNotice && <Notice tone="warn">{conflictNotice}</Notice>}
      <Field label="运行模式" name="mode" customError={errors.mode}>
        <RadioGroup
          aria-label="运行模式"
          value={form.mode}
          onValueChange={(next) => {
            if (!isAutoOptimizeMode(next)) return;
            draft.set((old) => ({ ...old, mode: next }));
          }}
          className="grid gap-2 sm:grid-cols-3"
        >
          <ChoiceCard
            selected={form.mode === "off"}
            render={<label />}
            className="min-w-0 flex-row items-start gap-2.5 px-3 py-2.5"
          >
            <Radio value="off" className="mt-0.5 shrink-0" />
            <span className="grid min-w-0 gap-0.5">
              <strong className="text-body font-semibold leading-snug">
                关闭
              </strong>
              <small className="text-fine text-[var(--weir-ink-3)] leading-snug">
                不记录也不自动执行
              </small>
            </span>
          </ChoiceCard>
          <ChoiceCard
            selected={form.mode === "shadow"}
            render={<label />}
            className="min-w-0 flex-row items-start gap-2.5 px-3 py-2.5"
          >
            <Radio value="shadow" className="mt-0.5 shrink-0" />
            <span className="grid min-w-0 gap-0.5">
              <strong className="text-body font-semibold leading-snug">
                影子
              </strong>
              <small className="text-fine text-[var(--weir-ink-3)] leading-snug">
                只记录不执行
              </small>
            </span>
          </ChoiceCard>
          <ChoiceCard
            selected={form.mode === "auto"}
            render={<label />}
            className="min-w-0 flex-row items-start gap-2.5 px-3 py-2.5"
          >
            <Radio value="auto" className="mt-0.5 shrink-0" />
            <span className="grid min-w-0 gap-0.5">
              <strong className="text-body font-semibold leading-snug">
                自动
              </strong>
              <small className="text-fine text-[var(--weir-ink-3)] leading-snug">
                护栏内执行，复测失败自动回退
              </small>
            </span>
          </ChoiceCard>
        </RadioGroup>
      </Field>
      {form.mode === "" && (
        <Notice tone="warn">
          当前运行模式未知（后端返回了未识别的值），请先明确选择运行模式再保存。
        </Notice>
      )}
      {form.mode === "auto" && (
        <Notice tone="warn">
          开启自动模式后，系统会在每小时上限与冷却时间护栏内直接执行加资源类优化；复测失败会自动回退并计入熔断阈值。
        </Notice>
      )}
      <FormGrid mobileCols={2}>
        <Field
          label="每小时上限"
          name="hourly_limit"
          required
          hint={`${AUTO_OPTIMIZE_HOURLY_MIN}–${AUTO_OPTIMIZE_HOURLY_MAX} 次/小时`}
          customError={errors.hourlyLimit}
        >
          <Input
            type="number"
            inputMode="numeric"
            min={AUTO_OPTIMIZE_HOURLY_MIN}
            max={AUTO_OPTIMIZE_HOURLY_MAX}
            step={1}
            required
            value={form.hourlyLimit}
            onChange={(e) =>
              draft.set((old) => ({ ...old, hourlyLimit: e.target.value }))
            }
          />
        </Field>
        <Field
          label="单目标冷却（分钟）"
          name="target_cooldown_minutes"
          required
          hint={`${AUTO_OPTIMIZE_COOLDOWN_MIN}–${AUTO_OPTIMIZE_COOLDOWN_MAX} 分钟`}
          customError={errors.targetCooldownMinutes}
        >
          <Input
            type="number"
            inputMode="numeric"
            min={AUTO_OPTIMIZE_COOLDOWN_MIN}
            max={AUTO_OPTIMIZE_COOLDOWN_MAX}
            step={1}
            required
            value={form.targetCooldownMinutes}
            onChange={(e) =>
              draft.set((old) => ({
                ...old,
                targetCooldownMinutes: e.target.value,
              }))
            }
          />
        </Field>
        <Field
          label="连续失败熔断阈值"
          name="circuit_threshold"
          required
          hint={`${AUTO_OPTIMIZE_CIRCUIT_MIN}–${AUTO_OPTIMIZE_CIRCUIT_MAX} 次`}
          customError={errors.circuitThreshold}
        >
          <Input
            type="number"
            inputMode="numeric"
            min={AUTO_OPTIMIZE_CIRCUIT_MIN}
            max={AUTO_OPTIMIZE_CIRCUIT_MAX}
            step={1}
            required
            value={form.circuitThreshold}
            onChange={(e) =>
              draft.set((old) => ({ ...old, circuitThreshold: e.target.value }))
            }
          />
        </Field>
        <Field
          label="池最少独立 VPS"
          name="min_independent_gates"
          required
          hint={`${AUTO_OPTIMIZE_MIN_GATES_MIN}–${AUTO_OPTIMIZE_MIN_GATES_MAX} 台`}
          customError={errors.minIndependentGates}
        >
          <Input
            type="number"
            inputMode="numeric"
            min={AUTO_OPTIMIZE_MIN_GATES_MIN}
            max={AUTO_OPTIMIZE_MIN_GATES_MAX}
            step={1}
            required
            value={form.minIndependentGates}
            onChange={(e) =>
              draft.set((old) => ({
                ...old,
                minIndependentGates: e.target.value,
              }))
            }
          />
        </Field>
      </FormGrid>
      {save.error && !conflictNotice && !serverField && <Notice tone="bad">{save.error}</Notice>}
    </Form>
  );
}
