// 判断模型字段：可搜索可手填的 Combobox + 紧贴右侧的「拉取模型」按钮，
// 就近展示「未在列表 · 自定义」标注、拉取失败文案与截断提示。
import { useMemo } from "react";
import { Badge, Button, Combobox, Field, NoticeIcon, type ComboboxOption } from "@weir/ui";
import { shouldShowCustomModelBadge, type JudgeModelsState } from "./use-judge-models";

export function JudgeModelField({
  value,
  placeholder,
  disabled,
  modelsState,
  onChange,
  onFetch,
}: {
  value: string;
  placeholder: string;
  disabled: boolean;
  modelsState: JudgeModelsState;
  onChange: (next: string) => void;
  onFetch: () => void;
}) {
  const options = useMemo<ComboboxOption[]>(
    () =>
      modelsState.models.map((item) => ({
        value: item.id,
        hint: item.name,
      })),
    [modelsState.models],
  );

  const showCustomBadge = shouldShowCustomModelBadge(value, modelsState);

  const hint = (
    <span className="inline-flex flex-wrap items-center gap-x-[var(--weir-space-2)] gap-y-0.5">
      {modelsState.error ? (
        <span
          data-slot="judge-models-error"
          className="inline-flex items-center gap-[var(--weir-gap-5)] text-[var(--weir-bad-ink)]"
        >
          <NoticeIcon tone="bad" />
          <span>{modelsState.error}</span>
        </span>
      ) : showCustomBadge ? (
        <Badge
          variant="soft"
          tone="neutral"
          data-slot="judge-model-custom-badge"
          className="h-5 px-1.5 text-fine"
        >
          未在列表 · 自定义
        </Badge>
      ) : (
        <span>选择或手填上游支持的模型标识</span>
      )}
      {!modelsState.error && modelsState.truncated && (
        <span data-slot="judge-models-truncated">只显示前 2000 个</span>
      )}
    </span>
  );

  return (
    <Field label="模型" name="model" required hint={hint}>
      <Combobox
        required
        name="model"
        aria-label="模型"
        placeholder={placeholder}
        value={value}
        onValueChange={onChange}
        options={options}
        loading={modelsState.loading}
        emptyText="没有匹配项，可直接使用输入的值"
        endAdornment={
          <Button
            type="button"
            size="xs"
            variant="ghost"
            busy={modelsState.loading}
            busyText="拉取中…"
            disabled={disabled || modelsState.loading}
            onClick={onFetch}
            className="shrink-0 whitespace-nowrap"
          >
            拉取模型
          </Button>
        }
      />
    </Field>
  );
}
