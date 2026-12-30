// 判断模型设置卡（OpenAI / Anthropic / Gemini 及兼容中转站）：不设轮询定时器，API Key 仅写入不回显，
// 启用开关严格受服务端 verified 状态门控，判断准则链接至「AI 偏好与观察点」。
import { useEffect, useId, useMemo, useRef, useState } from "react";
import { Link } from "react-router-dom";
import { useQueryClient } from "@tanstack/react-query";
import { Badge, Button, Notice, SwitchField, TextLink, useConfirm, useMotionTier } from "@weir/ui";
import { api, errorMessage } from "../../api";
import { useQuery } from "../../lib/query";
import { useFormAction, useRowAction } from "../../lib/action";
import { useConsoleContext } from "../../lib/console-context";
import { useUnsavedChanges } from "../../lib/dirty";
import { State } from "../../components/feedback";
import { useDialogFooterActions } from "../../components/save-status";
import { Section } from "../../components/system-settings";
import {
  EMPTY_JUDGE_SETTINGS, buildJudgePutPayload, buildJudgeTestPayload, buildJudgeTogglePayload,
  isJudgeBaseURLChanged, isJudgeFormDirty, judgeSettingsToDraft, validateJudgeForm,
  type JudgeFormDraft, type JudgeSettings, type JudgeTestResult,
} from "./judge-model";
import {
  isSameJudgeDraftSnapshot, judgeDraftSnapshot,
  type JudgeDraftSnapshot, type JudgeModelsResponse,
} from "./judge-protocol";
import { JudgeSettingsFormFields } from "./judge-settings-fields";
import { JudgeTestResultNotice } from "./judge-test-result";
import { useJudgeModels, type JudgeModelsFetcher } from "./use-judge-models";

const SECTION_DESCRIPTION =
  "接入 OpenAI、Anthropic、Gemini 或兼容中转站的模型接口，用于安全事件与运维观测初筛；失败时规则防线照常运行。";

export function JudgeSettingsPanel({
  settings, onSave, onTest, onToggleEnabled, onClearConfig, onFetchModels, initialTestResult = null,
}: {
  settings: JudgeSettings;
  onSave: (payload: ReturnType<typeof buildJudgePutPayload>) => Promise<JudgeSettings>;
  onTest: (payload: ReturnType<typeof buildJudgeTestPayload>) => Promise<JudgeTestResult>;
  onToggleEnabled: (enabled: boolean) => Promise<JudgeSettings>;
  onClearConfig?: () => Promise<void>;
  onFetchModels?: JudgeModelsFetcher;
  initialTestResult?: JudgeTestResult | null;
}) {
  const formId = useId();
  const confirm = useConfirm();
  const motionTier = useMotionTier();
  const [form, setForm] = useState<JudgeFormDraft>(() => judgeSettingsToDraft(settings));
  const [fieldErrors, setFieldErrors] = useState<Record<string, string>>({});
  const [testResult, setTestResult] = useState<JudgeTestResult | null>(initialTestResult);
  const [lastTestDraft, setLastTestDraft] = useState(false);
  const [testError, setTestError] = useState("");
  const [testing, setTesting] = useState(false);
  const [testSeq, setTestSeq] = useState(0);
  const testRef = useRef<() => Promise<void>>(async () => {});
  const lastTestSnapshotRef = useRef<JudgeDraftSnapshot | null>(null);
  const lastSavePayloadRef = useRef<ReturnType<typeof buildJudgePutPayload> | null>(null);
  const resultAnchorRef = useRef<HTMLDivElement>(null);

  const judgeModels = useJudgeModels({ form, settings, onFetchModels });

  useEffect(() => {
    if (testSeq === 0 || !resultAnchorRef.current) return;
    const behavior: ScrollBehavior = motionTier === "lite" ? "auto" : "smooth";
    resultAnchorRef.current.scrollIntoView({ block: "nearest", behavior });
  }, [motionTier, testSeq]);

  const settingsSignature = [
    settings.protocol, settings.base_url, settings.model, settings.key_set ? "1" : "0",
    settings.timeout_seconds, settings.verified ? "1" : "0", settings.enabled ? "1" : "0",
  ].join("|");
  const dirty = isJudgeFormDirty(form, settings);
  const dirtyRef = useRef(dirty);
  dirtyRef.current = dirty;
  useEffect(() => {
    if (dirtyRef.current) return;
    setForm(judgeSettingsToDraft(settings));
    setFieldErrors({});
  }, [settingsSignature]);

  const urlChanged = isJudgeBaseURLChanged(form.base_url, settings.base_url);

  useUnsavedChanges(dirty);
  useConsoleContext({
    notices: ["通过外部判断模型接口（OpenAI、Anthropic、Gemini 或兼容中转站）初筛；API Key 只写不回显。"],
    form: [
      { key: "judge_protocol", label: "接口协议", value: form.protocol },
      { key: "judge_base_url", label: "接口地址", value: form.base_url },
      { key: "judge_model", label: "模型", value: form.model },
      { key: "judge_key", label: "API Key", secret: true, filled: form.key !== "" },
    ],
  });

  const save = useFormAction(
    async () => {
      const check = validateJudgeForm(form, settings);
      if (!check.valid) {
        setFieldErrors(check.errors);
        throw new Error(Object.values(check.errors)[0] ?? errorMessage("invalid_judge_settings"));
      }
      setFieldErrors({});
      const payload = buildJudgePutPayload(form, settings.enabled);
      lastSavePayloadRef.current = payload;
      return onSave(payload);
    },
    {
      ok: "判断模型设置已保存",
      fields: {
        invalid_judge_protocol: "protocol",
        invalid_judge_url: "base_url",
        judge_base_url_has_endpoint: "base_url",
        judge_key_required: "key",
        invalid_judge_settings: "model",
        invalid_secret_replacement: "key",
      },
      onSuccess: () => {
        const savedPayload = lastSavePayloadRef.current;
        setForm((prev) => ({ ...prev, key: "", clear_key: false }));
        if (savedPayload && isSameJudgeDraftSnapshot(lastTestSnapshotRef.current, judgeDraftSnapshot(savedPayload))) {
          setLastTestDraft(false);
        } else {
          setTestResult(null);
          setLastTestDraft(false);
          lastTestSnapshotRef.current = null;
        }
      },
    },
  );
  const toggle = useRowAction<string>();
  const clearAction = useRowAction<string>();

  async function handleTest() {
    const check = validateJudgeForm(form, settings, { requireKeyOnUrlChange: true });
    if (!check.valid) {
      setFieldErrors(check.errors);
      setTestError(Object.values(check.errors)[0] ?? "");
      setTestSeq((n) => n + 1);
      return;
    }
    setFieldErrors({});
    setTestError("");
    setTesting(true);
    const snapshot = judgeDraftSnapshot(form);
    const usedDraft = isJudgeFormDirty(form, settings);
    try {
      const result = await onTest(buildJudgeTestPayload(form));
      setTestResult(result);
      setLastTestDraft(usedDraft);
      lastTestSnapshotRef.current = snapshot;
    } catch (e) {
      setTestResult(null);
      setLastTestDraft(false);
      lastTestSnapshotRef.current = null;
      setTestError(e instanceof Error ? e.message : "试判请求失败");
    } finally {
      setTesting(false);
      setTestSeq((n) => n + 1);
    }
  }

  testRef.current = handleTest;

  async function handleToggle(on: boolean) {
    if (on && !settings.verified) return;
    await toggle.run("toggle", () => onToggleEnabled(on), on ? "已启用判断模型" : "已停用判断模型", {
      fail: "切换启用状态失败",
    });
  }

  async function handleClearConfig() {
    if (!onClearConfig) return;
    const ok = await confirm({
      title: "清空判断模型配置？",
      description: "将删除接口地址、模型名称与已存 API Key，并停用判断模型。",
      confirmText: "清空配置",
      tone: "danger",
    });
    if (!ok) return;
    await clearAction.run(
      "clear",
      async () => {
        await onClearConfig();
        judgeModels.clearModels();
        setTestResult(null);
        setLastTestDraft(false);
        lastTestSnapshotRef.current = null;
        setTestError("");
        setFieldErrors({});
      },
      "已清空判断模型配置",
      { fail: "清空配置失败" },
    );
  }

  const configured = Boolean(settings.base_url || settings.model || settings.key_set);
  const allBusy = save.busy || testing || toggle.isBusy() || clearAction.isBusy();
  const mergedErrors = { ...save.errors, ...fieldErrors };
  const enableBlockedReason = !settings.enabled && !settings.verified ? "先测试通过再启用" : "";
  const switchDescription = enableBlockedReason
    ? undefined
    : settings.enabled
      ? `当前使用 ${settings.model || "未命名模型"}`
      : "已测试通过，可随时开启";
  const keyHint = urlChanged
    ? "更换接口地址时须重新填写 API Key"
    : form.clear_key
      ? "保存后将清除已存密钥"
      : settings.key_set
        ? "留空保存即保留，输入新值可覆盖"
        : "加密保存，保存后不再回显";

  const clearErrors = (...keys: string[]) => {
    setFieldErrors((prev) => {
      const next = { ...prev };
      for (const k of keys) next[k] = "";
      return next;
    });
  };

  const footerActions = useMemo(
    () => (
      <>
        <Button type="button" variant="outline" disabled={allBusy} busy={testing} busyText="正在试判…" onClick={() => void testRef.current()}>
          测试连接 / 试判
        </Button>
        <Button type="submit" form={formId} disabled={allBusy} busy={save.busy} busyText="正在保存…">保存</Button>
      </>
    ),
    [allBusy, formId, save.busy, testing],
  );
  useDialogFooterActions(footerActions);

  return (
    <Section title="判断模型" description={SECTION_DESCRIPTION}>
      <div className="grid min-w-0 gap-[var(--weir-space-2)] sm:gap-[var(--weir-space-4)]">
        <div className="settings-group gap-[var(--weir-gap-5)]">
          <SwitchField
            placement="end" className="py-0 sm:py-[var(--weir-gap-5)]"
            label={<span className="inline-flex flex-wrap items-center gap-[var(--weir-space-2)]">
              <span>启用判断模型</span>
              <Badge variant="soft" tone={settings.verified ? "ok" : configured ? "warn" : "neutral"}>
                {settings.verified ? "已验证" : configured ? "未验证" : "未配置"}
              </Badge>
            </span>}
            description={switchDescription} checked={settings.enabled}
            disabled={allBusy || (!settings.enabled && !settings.verified)} onCheckedChange={(on) => void handleToggle(on)}
          />
          <p className="m-0 text-meta text-[var(--weir-ink-3)]">
            {enableBlockedReason ? `${enableBlockedReason}。` : ""}判断准则与置信度阈值在「
            <TextLink render={<Link to="/system?tab=ai&setting=ai-profile" />}>AI 偏好与观察点</TextLink>」里改
          </p>
        </div>

        <JudgeSettingsFormFields
          formId={formId}
          form={form}
          settings={settings}
          allBusy={allBusy}
          errors={mergedErrors}
          urlChanged={urlChanged}
          keyHint={keyHint}
          modelsState={judgeModels}
          onChangeForm={setForm}
          onClearErrors={clearErrors}
          onProtocolChange={(val) => {
            setForm((prev) => ({ ...prev, protocol: val }));
            clearErrors("protocol", "base_url");
            judgeModels.clearModels();
          }}
          onFetchModels={judgeModels.fetchManual}
          onSubmit={() => void save.submit()}
        />

        {(testError || testResult || (configured && onClearConfig)) && (
          <div ref={resultAnchorRef} className="grid min-w-0 gap-[var(--weir-space-2)] sm:gap-[var(--weir-space-4)]">
            {(testError || testResult) && (
              <div className="grid min-w-0 gap-[var(--weir-space-2)]">
                {testError && <Notice tone="bad">{testError}</Notice>}
                {testResult && <JudgeTestResultNotice result={testResult} draft={lastTestDraft} />}
              </div>
            )}
            {configured && onClearConfig && (
              <div className="border-t border-[var(--weir-line-soft)] pt-[var(--weir-space-2)] sm:pt-[var(--weir-space-3)]">
                <Button type="button" variant="destructive" size="sm" disabled={allBusy}
                  busy={clearAction.isBusy("clear")} busyText="正在清空…" onClick={() => void handleClearConfig()}>
                  清空配置
                </Button>
              </div>
            )}
          </div>
        )}
      </div>
    </Section>
  );
}

export function JudgeSettingsCard() {
  const client = useQueryClient();
  const q = useQuery({
    queryKey: ["judge"],
    queryFn: () => api("/admin/defense/judge") as Promise<JudgeSettings>,
    refetchInterval: false,
  });

  const refresh = () => {
    void client.invalidateQueries({ queryKey: ["judge"] });
    void client.invalidateQueries({ queryKey: ["observe-system-health"] });
    void client.invalidateQueries({ queryKey: ["ai-optimization"] });
  };

  if (q.isPending || q.error) {
    return (
      <Section title="判断模型" description={SECTION_DESCRIPTION}>
        <State loading={q.isPending} error={q.error} onRetry={() => void q.refetch()} />
      </Section>
    );
  }

  const current = q.data ?? EMPTY_JUDGE_SETTINGS;
  return (
    <JudgeSettingsPanel
      settings={current}
      onSave={async (payload) => {
        const next = (await api("/admin/defense/judge", "PUT", payload)) as JudgeSettings;
        refresh();
        return next;
      }}
      onTest={async (payload) => {
        const result = (await api("/admin/defense/judge/test", "POST", payload)) as JudgeTestResult;
        refresh();
        return result;
      }}
      onToggleEnabled={async (enabled) => {
        const next = (await api("/admin/defense/judge", "PUT", buildJudgeTogglePayload(current, enabled))) as JudgeSettings;
        refresh();
        return next;
      }}
      onFetchModels={async (payload, signal) =>
        (await api("/admin/defense/judge/models", "POST", payload, { signal })) as JudgeModelsResponse
      }
      onClearConfig={async () => {
        await api("/admin/defense/judge", "DELETE");
        refresh();
      }}
    />
  );
}
