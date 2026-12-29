import { useEffect, useMemo, useRef, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Check } from "lucide-react";
import {
  Badge,
  Button,
  Chip,
  Collapsible,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogTitle,
  Field,
  Form,
  InsetGroup,
  Notice,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  SwitchField,
  Textarea,
  useConfirm,
  useToast,
} from "@weir/ui";
import { api } from "../api";
import { field, useConsoleContext } from "../lib/console-context";
import { discardChangesConfirm, useUnsavedChanges } from "../lib/dirty";
import {
  SCENARIO_AI_GROUP_NAME,
  buildScenarioApplyPayload,
  planToDraft,
  scenarioApplyUrl,
  type ScenarioApplyResponse,
  type ScenarioAsset,
  type ScenarioDraft,
  type ScenarioRecommendedPlan,
} from "../lib/scenario";
import { useDryRunConfirm } from "./sub-impact";

function toggleId(ids: number[], id: number): number[] {
  return ids.includes(id) ? ids.filter((x) => x !== id) : [...ids, id];
}

export function ScenarioApplyDialog({
  uid,
  base,
  scopeLabel,
  plan,
  assets,
  initialFocusField,
  close,
  applied,
}: {
  uid: number | null;
  base: string;
  scopeLabel: string;
  plan?: ScenarioRecommendedPlan | null;
  assets?: readonly ScenarioAsset[];
  initialFocusField?: "direct_domains";
  close: () => void;
  applied: (changes: string[]) => void;
}) {
  const client = useQueryClient();
  const confirm = useConfirm();
  const toast = useToast();
  const domainFieldRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (initialFocusField !== "direct_domains") return;
    const timer = window.setTimeout(() => {
      domainFieldRef.current?.querySelector<HTMLTextAreaElement>("textarea")?.focus();
    }, 60);
    return () => window.clearTimeout(timer);
  }, [initialFocusField]);

  const initialDraft = useMemo(() => planToDraft(plan), [plan]);
  const initialKey = useMemo(() => JSON.stringify(initialDraft), [initialDraft]);
  const [draft, setDraft] = useState<ScenarioDraft>(initialDraft);
  const [submittedInvalid, setSubmittedInvalid] = useState(false);
  const [serverErrors, setServerErrors] = useState<Record<string, string>>({});
  const [saveError, setSaveError] = useState("");
  const dryRun = useDryRunConfirm();

  const dirty = JSON.stringify(draft) !== initialKey;
  const markSaved = useUnsavedChanges(dirty);

  const exitAssets = useMemo(() => (assets ?? []).filter((a) => a.kind === "exit"), [assets]);
  const gateAssets = useMemo(() => (assets ?? []).filter((a) => a.kind === "gate"), [assets]);

  const built = useMemo(() => buildScenarioApplyPayload(draft), [draft]);
  const domainError =
    built.invalid.length > 0 && (dirty || submittedInvalid)
      ? `域名格式不正确：${built.invalid.slice(0, 3).join("、")}${built.invalid.length > 3 ? ` 等 ${built.invalid.length} 项` : ""}`
      : "";

  const extraAiGateIds = draft.aiEntryGateIds.filter((id) => !gateAssets.some((g) => g.id === id));
  const extraDailyGateIds = draft.dailyGateIds.filter((id) => !gateAssets.some((g) => g.id === id));
  const selectedExitAsset = draft.aiExitId != null ? exitAssets.find((e) => e.id === draft.aiExitId) : undefined;
  const selectedExitLabel =
    draft.aiExitId == null
      ? "不指定（直接出站）"
      : selectedExitAsset?.name || plan?.ai_exit_name || `落地代理 #${draft.aiExitId}（不在当前推荐列表）`;

  const applyUrl = scenarioApplyUrl(uid);
  const submitWithPreview = () => {
    setServerErrors({});
    setSaveError("");
    void dryRun.runPreview({
      path: applyUrl,
      method: "POST",
      body: built.payload,
      title: "确认应用推荐场景？",
      description: `目标对象：${scopeLabel}。请核对对订阅与内核的影响后再确认应用。`,
      confirmText: "确认配置",
      busyText: "正在配置…",
      admin: true,
      fieldErrorCodes: ["protected_host_direct", "invalid_domain"],
      onFieldError: (error) => {
        setServerErrors({ direct_domains: error.message });
        domainFieldRef.current?.querySelector<HTMLElement>("textarea")?.focus();
      },
      onPreviewAbort: (error) => {
        setSaveError(error instanceof Error ? error.message : String(error));
      },
      commit: async () => (await api(applyUrl, "POST", built.payload)) as ScenarioApplyResponse,
      onSuccess: async (res) => {
        markSaved();
        const changes = Array.isArray(res?.applied_changes) ? res.applied_changes : [];
        toast("已应用推荐场景", {
          tone: "ok",
          description: changes.length > 0 ? `已执行 ${changes.length} 项变更。` : "客户端下次更新订阅时生效。",
        });
        await Promise.all([
          client.invalidateQueries({ queryKey: ["proxy", base] }),
          client.invalidateQueries({ queryKey: ["scenario-advisor"] }),
        ]);
        applied(changes);
      },
    });
  };
  const saveBusy = dryRun.busy;

  const requestClose = async () => {
    if (saveBusy) return;
    if (!dirty || (await confirm(discardChangesConfirm("场景编排修改尚未提交，关闭后会丢失微调内容。")))) {
      markSaved();
      close();
    }
  };

  useConsoleContext({
    dialog: { title: "预览并确认场景编排" },
    form: [
      field("scenario.scope", "作用域", scopeLabel),
      field("scenario.ai_exit_id", `${SCENARIO_AI_GROUP_NAME} · 固定落地`, selectedExitLabel),
      field("scenario.ai_entry_gate_ids", `${SCENARIO_AI_GROUP_NAME} · 入口 VPS`, draft.aiEntryGateIds.join(",")),
      field("scenario.daily_gate_ids", "自动选择入口 VPS", draft.dailyGateIds.join(",")),
      field("scenario.direct_domains", "直连绕过域名", draft.directDomainsText),
      field("scenario.direct_bypass", "彻底绕过", String(draft.directBypass)),
      field(
        "scenario.include_cloudflare_challenge",
        "AI 规则包含 Cloudflare 人机验证域名",
        String(draft.includeCloudflareChallenge),
      ),
    ],
  });

  const summaryLines = plan?.summary_lines ?? [];
  const changesPreview = plan?.changes_preview ?? [];

  return <>
    <Dialog
      open
      onOpenChange={(open, details) => {
        if (!open) {
          if (details?.reason === "outside-press" && dirty) return;
          void requestClose();
        }
      }}
    >
      <DialogContent size="lg">
        <DialogTitle>预览并确认场景编排</DialogTitle>
        <DialogDescription>
          目标对象：{scopeLabel}。提交前可按需微调出口、入口节点与直连绕过域名。
        </DialogDescription>
        <Form
          busy={saveBusy}
          errors={{ ...serverErrors, ...(domainError ? { direct_domains: domainError } : {}) }}
          onSubmit={() => {
            if (built.invalid.length > 0) {
              setSubmittedInvalid(true);
              domainFieldRef.current?.querySelector<HTMLElement>("textarea")?.focus();
              return;
            }
            submitWithPreview();
          }}
        >
          <InsetGroup
            title={`${SCENARIO_AI_GROUP_NAME}：固定落地，按用户分片主备，不跳 IP`}
            description="成员由服务端按授权与实时资格动态纳管，不固定绑死单台入口。"
          >
            <div className="stack">
              <Field name="ai_exit_id" label="AI 固定落地">
                <Select
                  value={draft.aiExitId != null ? String(draft.aiExitId) : "none"}
                  onValueChange={(value) => {
                    setDraft((prev) => ({
                      ...prev,
                      aiExitId: value === "none" ? null : Number(value),
                    }));
                  }}
                  disabled={saveBusy}
                >
                  <SelectTrigger aria-label="AI 固定落地" className="w-full">
                    <SelectValue>{selectedExitLabel}</SelectValue>
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="none">不指定（直接出站）</SelectItem>
                    {draft.aiExitId != null && !selectedExitAsset && (
                      <SelectItem value={String(draft.aiExitId)}>{selectedExitLabel}</SelectItem>
                    )}
                    {exitAssets.map((exit) => (
                      <SelectItem key={exit.id} value={String(exit.id)}>
                        {exit.name}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </Field>

              <Field
                name="ai_entry_gate_ids"
                label={`AI 入口 VPS（已选 ${draft.aiEntryGateIds.length}）`}
              >
                <div className="flex flex-wrap gap-[var(--weir-gap-7)]">
                  {gateAssets.length === 0 && extraAiGateIds.length === 0 ? (
                    <span className="text-meta text-[var(--weir-ink-3)]">暂无推荐 VPS 资产</span>
                  ) : (
                    <>
                      {gateAssets.map((gate) => {
                        const selected = draft.aiEntryGateIds.includes(gate.id);
                        return (
                          <Chip
                            key={`ai-gate-${gate.id}`}
                            selected={selected}
                            aria-pressed={selected}
                            disabled={saveBusy}
                            onClick={() =>
                              setDraft((prev) => ({
                                ...prev,
                                aiEntryGateIds: toggleId(prev.aiEntryGateIds, gate.id),
                              }))
                            }
                          >
                            {selected && <Check aria-hidden />}
                            {gate.name}
                          </Chip>
                        );
                      })}
                      {extraAiGateIds.map((id) => (
                        <Chip
                          key={`ai-gate-extra-${id}`}
                          selected
                          aria-pressed
                          disabled={saveBusy}
                          onClick={() =>
                            setDraft((prev) => ({
                              ...prev,
                              aiEntryGateIds: prev.aiEntryGateIds.filter((x) => x !== id),
                            }))
                          }
                        >
                          <Check aria-hidden />
                          VPS #{id}
                        </Chip>
                      ))}
                    </>
                  )}
                </div>
              </Field>
            </div>
          </InsetGroup>

          <Field
            name="daily_gate_ids"
            label={`自动选择入口 VPS（已选 ${draft.dailyGateIds.length}）`}
            hint="内置「自动选择」按测速在这些合格 VPS 间切换，承担日常直连"
          >
            <div className="flex flex-wrap gap-[var(--weir-gap-7)]">
              {gateAssets.length === 0 && extraDailyGateIds.length === 0 ? (
                <span className="text-meta text-[var(--weir-ink-3)]">暂无推荐 VPS 资产</span>
              ) : (
                <>
                  {gateAssets.map((gate) => {
                    const selected = draft.dailyGateIds.includes(gate.id);
                    return (
                      <Chip
                        key={`daily-gate-${gate.id}`}
                        selected={selected}
                        aria-pressed={selected}
                        disabled={saveBusy}
                        onClick={() =>
                          setDraft((prev) => ({
                            ...prev,
                            dailyGateIds: toggleId(prev.dailyGateIds, gate.id),
                          }))
                        }
                      >
                        {selected && <Check aria-hidden />}
                        {gate.name}
                      </Chip>
                    );
                  })}
                  {extraDailyGateIds.map((id) => (
                    <Chip
                      key={`daily-gate-extra-${id}`}
                      selected
                      aria-pressed
                      disabled={saveBusy}
                      onClick={() =>
                        setDraft((prev) => ({
                          ...prev,
                          dailyGateIds: prev.dailyGateIds.filter((x) => x !== id),
                        }))
                      }
                    >
                      <Check aria-hidden />
                      VPS #{id}
                    </Chip>
                  ))}
                </>
              )}
            </div>
          </Field>

          <div ref={domainFieldRef}>
            <Field
              name="direct_domains"
              label="直连绕过域名"
              customError={domainError}
              hint={
                built.duplicates.length > 0
                  ? `提交时自动去重：${built.duplicates.slice(0, 3).join("、")}${built.duplicates.length > 3 ? ` 等 ${built.duplicates.length} 项` : ""}`
                  : "一行一个，留空表示不加直连绕过"
              }
            >
              <Textarea
                mono
                rows={4}
                className="resize-none"
                placeholder="app.example.com"
                disabled={saveBusy}
                aria-invalid={domainError ? true : undefined}
                value={draft.directDomainsText}
                onChange={(e) => {
                  setDraft((prev) => ({ ...prev, directDomainsText: e.target.value }));
                  if (submittedInvalid) setSubmittedInvalid(false);
                }}
              />
            </Field>
          </div>

          <SwitchField
            placement="end"
            label="直连域名彻底绕过代理"
            description="开启后，上述域名在支持的客户端直接绕过内核隧道与 DNS 劫持"
            checked={draft.directBypass}
            disabled={saveBusy}
            onCheckedChange={(checked) => setDraft((prev) => ({ ...prev, directBypass: checked }))}
          />

          <SwitchField
            placement="end"
            label="AI 规则包含 Cloudflare 人机验证域名"
            description="关闭后全网 Turnstile 验证不再走 AI 出口"
            checked={draft.includeCloudflareChallenge}
            disabled={saveBusy}
            onCheckedChange={(checked) =>
              setDraft((prev) => ({ ...prev, includeCloudflareChallenge: checked }))
            }
          />

          {summaryLines.length > 0 && (
            <div className="stack-tight rounded-[var(--weir-radius)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] px-[var(--weir-gap-13)] py-[var(--weir-gap-9)]">
              <div className="flex items-center gap-[var(--weir-gap-7)]">
                <span className="text-meta font-semibold text-[var(--weir-ink)]">方案摘要</span>
                <Badge variant="soft" tone="neutral">{summaryLines.length} 条</Badge>
              </div>
              <ul className="m-0 list-disc space-y-1 pl-4 text-meta text-[var(--weir-ink-2)]">
                {summaryLines.map((line, i) => (
                  <li key={`${i}-${line}`}>{line}</li>
                ))}
              </ul>
            </div>
          )}

          {changesPreview.length > 0 && (
            <Collapsible title={`查看变更明细（${changesPreview.length} 项）`}>
              <ul className="m-0 list-disc space-y-1 pl-4 text-meta text-[var(--weir-ink-2)]">
                {changesPreview.map((line, i) => (
                  <li key={`${i}-${line}`}>{line}</li>
                ))}
              </ul>
            </Collapsible>
          )}

          <DialogFooter error={saveError}>
            <Button type="button" variant="ghost" disabled={saveBusy} onClick={() => void requestClose()}>
              取消
            </Button>
            <Button type="submit" busy={saveBusy} busyText={dryRun.previewing ? "正在预演…" : "正在配置…"}>
              确认配置
            </Button>
          </DialogFooter>
        </Form>
      </DialogContent>
    </Dialog>
    {dryRun.dialog}
  </>;
}
