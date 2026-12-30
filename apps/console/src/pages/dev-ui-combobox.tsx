// /dev/ui 样例：Combobox 可搜索、可手填自定义值、内嵌 endAdornment 按钮与 loading 切换。
import { useEffect, useRef, useState } from "react";
import {
  Badge,
  Button,
  Card,
  CardContent,
  Combobox,
  Field,
  FormGrid,
  SectionHeader,
  SwitchField,
  useToast,
  type ComboboxOption,
} from "@weir/ui";

const DEMO_MODELS: readonly ComboboxOption[] = [
  { value: "gpt-4.1-mini", label: "GPT-4.1 mini", hint: "OpenAI" },
  { value: "gpt-5-mini", label: "GPT-5 mini", hint: "OpenAI Responses" },
  { value: "claude-sonnet-4-5", label: "Claude Sonnet 4.5", hint: "Anthropic" },
  { value: "gemini-2.5-flash", label: "Gemini 2.5 Flash", hint: "Google Gemini" },
];

export function ComboboxDemo() {
  const toast = useToast();
  const [value, setValue] = useState("claude-sonnet-4-5");
  const [loading, setLoading] = useState(false);
  const timerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  useEffect(() => {
    return () => {
      if (timerRef.current !== null) clearTimeout(timerRef.current);
    };
  }, []);

  const trimmed = value.trim();
  const isCustom = trimmed.length > 0 && !DEMO_MODELS.some((opt) => opt.value === trimmed);

  function handleSimulateFetch() {
    if (loading) return;
    setLoading(true);
    timerRef.current = setTimeout(() => {
      setLoading(false);
      timerRef.current = null;
      toast(`已加载 ${DEMO_MODELS.length} 个示例模型`, { tone: "ok" });
    }, 600);
  }

  const hint = (
    <span className="inline-flex flex-wrap items-center gap-x-[var(--weir-space-2)] gap-y-0.5">
      {isCustom ? (
        <Badge
          variant="soft"
          tone="neutral"
          data-slot="dev-ui-combobox-custom-badge"
          className="h-5 px-1.5 text-fine"
        >
          未在列表 · 自定义
        </Badge>
      ) : (
        <span>键入关键词过滤，或直接手填不在列表中的模型标识</span>
      )}
    </span>
  );

  return (
    <Card>
      <CardContent className="stack">
        <SectionHeader
          title="31. 组合输入（Combobox）"
          description={
            "可搜索过滤、可手填自定义值；选中项与 SelectItem 一致（accent-soft 底色、加粗与右列对勾）；" +
            "输入非空且过滤为空（列表非空且非 loading）时不弹空提示浮层，整体为空时仍显示 emptyText；" +
            "右侧 endAdornment 带左侧分隔线与强调色按钮，浮层避开说明行、固定头与底栏，Esc 只关浮层不关外层弹窗。"
          }
        />
        <FormGrid>
          <Field label="模型标识" name="dev-ui-combobox-model" hint={hint}>
            <Combobox
              name="dev-ui-combobox-model"
              aria-label="示例模型标识"
              placeholder="选择或输入模型标识"
              value={value}
              onValueChange={setValue}
              options={DEMO_MODELS}
              loading={loading}
              endAdornment={
                <Button
                  type="button"
                  size="xs"
                  variant="ghost"
                  busy={loading}
                  busyText="拉取中…"
                  disabled={loading}
                  onClick={handleSimulateFetch}
                  className="shrink-0 whitespace-nowrap"
                >
                  拉取模型
                </Button>
              }
            />
          </Field>
          <div className="flex flex-col justify-center gap-[var(--weir-space-2)]">
            <SwitchField
              label="切换加载态（loading）"
              description="开启时浮层顶部显示「正在加载…」，不清空已有选项。"
              checked={loading}
              onCheckedChange={setLoading}
            />
            <div className="flex flex-wrap items-center gap-[var(--weir-space-2)]">
              <Button
                type="button"
                size="xs"
                variant="outline"
                onClick={() => setValue("my-relay/custom-judge-v2")}
              >
                填入自定义值
              </Button>
              <Button
                type="button"
                size="xs"
                variant="ghost"
                onClick={() => setValue("")}
              >
                清空
              </Button>
            </div>
          </div>
        </FormGrid>
      </CardContent>
    </Card>
  );
}
