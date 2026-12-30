// 判断模型设置表单字段：协议联动占位与提示、模型可搜索选择器、API Key 与超时。
import { useId } from "react";
import {
  Button, Field, Form, FormGrid, Input, Label, PasswordInput,
  Select, SelectContent, SelectItem, SelectTrigger, SelectValue,
} from "@weir/ui";
import {
  JUDGE_DEFAULT_TIMEOUT_SECONDS, JUDGE_MAX_TIMEOUT_SECONDS, JUDGE_MIN_TIMEOUT_SECONDS,
  type JudgeFormDraft, type JudgeSettings,
} from "./judge-model";
import {
  JUDGE_PROTOCOLS,
  JUDGE_PROTOCOL_META,
  getJudgeProtocolMeta,
  isJudgeProtocol,
  splitJudgeHintSegments,
} from "./judge-protocol";
import { JudgeModelField } from "./judge-model-field";
import type { JudgeModelsState } from "./use-judge-models";

export function JudgeSettingsFormFields({
  formId,
  form,
  settings,
  allBusy,
  errors,
  urlChanged,
  keyHint,
  modelsState,
  onChangeForm,
  onClearErrors,
  onProtocolChange,
  onFetchModels,
  onSubmit,
}: {
  formId: string;
  form: JudgeFormDraft;
  settings: JudgeSettings;
  allBusy: boolean;
  errors: Record<string, string>;
  urlChanged: boolean;
  keyHint: string;
  modelsState: JudgeModelsState;
  onChangeForm: (updater: (prev: JudgeFormDraft) => JudgeFormDraft) => void;
  onClearErrors: (...keys: string[]) => void;
  onProtocolChange: (next: string) => void;
  onFetchModels: () => void;
  onSubmit: () => void;
}) {
  const protocolFieldId = useId();
  const keyFieldId = useId();
  const protocolMeta = getJudgeProtocolMeta(form.protocol);

  return (
    <Form
      id={formId}
      busy={allBusy}
      errors={errors}
      className="gap-[var(--weir-gap-5)] sm:gap-[var(--weir-gap-9)]"
      onSubmit={onSubmit}
    >
      <FormGrid className="gap-y-[var(--weir-gap-5)] sm:gap-y-[var(--weir-gap-9)]">
        <Field
          label="接口协议"
          name="protocol"
          htmlFor={protocolFieldId}
          required
          hint={protocolMeta ? "按上游接口格式选择" : "原协议无效或缺失，请重新选择"}
        >
          <Select
            name="protocol"
            required
            value={isJudgeProtocol(form.protocol) ? form.protocol : ""}
            onValueChange={(next) => {
              const val = typeof next === "string" ? next : "";
              if (!isJudgeProtocol(val) || val === form.protocol) return;
              onProtocolChange(val);
            }}
          >
            <SelectTrigger id={protocolFieldId} aria-label="接口协议" data-slot="judge-protocol-trigger">
              <SelectValue>{protocolMeta ? protocolMeta.label : "未选择"}</SelectValue>
            </SelectTrigger>
            <SelectContent alignItemWithTrigger={false}>
              {JUDGE_PROTOCOLS.map((proto) => (
                <SelectItem key={proto} value={proto}>
                  {JUDGE_PROTOCOL_META[proto].label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </Field>
        <Field
          label="接口地址"
          name="base_url"
          required
          hint={
            protocolMeta
              ? splitJudgeHintSegments(protocolMeta.baseUrlHint).map((seg, idx) =>
                  seg.isCode ? (
                    <code key={idx} className="whitespace-nowrap font-mono">
                      {seg.text}
                    </code>
                  ) : (
                    <span key={idx}>{seg.text}</span>
                  ),
                )
              : "请选择接口协议后填写接口地址"
          }
        >
          <Input
            required
            type="url"
            placeholder={protocolMeta?.baseUrlPlaceholder ?? "https://..."}
            value={form.base_url}
            onChange={(e) => {
              const val = e.target.value;
              onChangeForm((prev) => ({ ...prev, base_url: val }));
              onClearErrors("base_url", "key");
            }}
          />
        </Field>
        <JudgeModelField
          value={form.model}
          placeholder={protocolMeta?.modelPlaceholder ?? "先选择协议或直接输入"}
          disabled={allBusy}
          modelsState={modelsState}
          onChange={(next) => {
            onChangeForm((prev) => ({ ...prev, model: next }));
            onClearErrors("model");
          }}
          onFetch={onFetchModels}
        />
        <Field htmlFor={keyFieldId} name="key" hint={keyHint} data-url-changed={urlChanged || undefined}>
          <div className="grid min-w-0 gap-[var(--weir-gap-5)]">
            <div className="flex min-h-[var(--weir-leading-meta)] min-w-0 items-center justify-between gap-[var(--weir-space-2)]">
              <Label htmlFor={keyFieldId} className={form.clear_key ? "opacity-55" : undefined}>
                API Key
              </Label>
              {settings.key_set && (
                <Button
                  type="button"
                  size="xs"
                  variant={form.clear_key ? "outline" : "ghost"}
                  disabled={allBusy}
                  className="shrink-0 whitespace-nowrap"
                  onClick={() => {
                    onChangeForm((prev) => ({ ...prev, key: "", clear_key: !prev.clear_key }));
                    onClearErrors("key");
                  }}
                >
                  {form.clear_key ? "取消清除" : "清除"}
                </Button>
              )}
            </div>
            <PasswordInput
              id={keyFieldId}
              autoComplete="off"
              disabled={form.clear_key}
              placeholder={settings.key_set ? "已设置（不回显）" : (protocolMeta?.keyPlaceholder ?? "API Key")}
              value={form.key}
              onChange={(e) => {
                const val = e.target.value;
                onChangeForm((prev) => ({ ...prev, key: val, clear_key: false }));
                onClearErrors("key");
              }}
            />
          </div>
        </Field>
        <Field
          label="单次超时（秒）"
          name="timeout_seconds"
          required
          hint={`${JUDGE_MIN_TIMEOUT_SECONDS}–${JUDGE_MAX_TIMEOUT_SECONDS} 秒，默认 ${JUDGE_DEFAULT_TIMEOUT_SECONDS} 秒`}
        >
          <Input
            required
            type="number"
            min={JUDGE_MIN_TIMEOUT_SECONDS}
            max={JUDGE_MAX_TIMEOUT_SECONDS}
            step={1}
            value={form.timeout_seconds}
            onChange={(e) => {
              const val = Number(e.target.value);
              onChangeForm((prev) => ({ ...prev, timeout_seconds: val }));
              onClearErrors("timeout_seconds");
            }}
          />
        </Field>
      </FormGrid>
    </Form>
  );
}
