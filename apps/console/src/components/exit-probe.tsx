import { useState } from "react";
import { ShieldCheck } from "lucide-react";
import {
  Badge,
  Button,
  CodeBlock,
  Collapsible,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogTitle,
  Field,
  Form,
  InsetGroup,
  InsetRow,
  InsetRows,
  Notice,
  Segmented,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  Tabs,
  TabsList,
  TabsPanel,
  TabsTab,
} from "@weir/ui";
import { api, clause } from "../api";
import { useFormAction } from "../lib/action";
import { useConsoleContext } from "../lib/console-context";
import { relativeTime, type ExitItem } from "../lib/core";
import { pickExitProbe } from "../lib/exit-probe-pick";
import { exitTitle } from "../lib/exits";
import { shortDateTime } from "../lib/models";
import { maskSensitiveText, usePrivacy } from "../lib/privacy";
import {
  aiReachBadge,
  exitPurityRiskBadge,
  parseExitPurity,
  summarizePurityErrors,
  type AIReachStatus,
  type ExitPurityResult,
} from "../lib/exit-purity";
import { exitKindName, ProbeReadouts } from "./chain-exit";
import { ConcurrencyProbePanel } from "./concurrency-probe-dialog";
import { State } from "./feedback";
import { WaitText } from "./wait";

// 主动实测与并发压测统一收口：默认先进入所选标签页，运行中禁止关闭弹窗。
export function ExitProbe({ exit, base, gates, loading, error, retry, close, saved, initialTab = "single" }: {
  exit: ExitItem;
  base: "/admin" | "/me";
  gates: { id: number; name: string }[];
  loading: boolean;
  error: unknown;
  retry: () => void;
  close: () => void;
  saved: () => void;
  initialTab?: "single" | "concurrency" | "purity";
}) {
  const { masked } = usePrivacy();
  const isAdmin = base === "/admin";
  const pinnedOnly = exit.pin_mode === "pinned" && !!exit.pinned_gate_id;
  const pendingRebind = exit.pin_mode === "pending_rebind";
  const visibleGates = pinnedOnly ? gates.filter((g) => g.id === exit.pinned_gate_id) : gates;
  const [tab, setTab] = useState<"single" | "concurrency" | "purity">(
    initialTab === "purity" && !isAdmin ? "single" : initialTab,
  );
  const [where, setWhere] = useState(pinnedOnly ? String(exit.pinned_gate_id) : "center");
  // 并发压测默认由服务端自动选最优入口 VPS，控制中心只在显式选择时使用；单次实测接口不支持自动，两者分开记。
  const [concWhere, setConcWhere] = useState(pinnedOnly ? String(exit.pinned_gate_id) : "auto");
  const [result, setResult] = useState<ExitItem["probe"] | null>(null);
  const [concurrencyBusy, setConcurrencyBusy] = useState(false);
  const [purityBusy, setPurityBusy] = useState(false);
  const [purityError, setPurityError] = useState("");
  const [purityResult, setPurityResult] = useState<ExitPurityResult | null>(null);

  const save = useFormAction(async (track) => {
    setResult(null);
    return api(`${base}/exits/${exit.id}/probe`, "POST", where === "center" ? { location: "center" } : { gate_id: Number(where) }, track);
  }, { onSuccess: (r: ExitItem["probe"]) => { setResult(r); saved(); } });

  const runPurity = async () => {
    if (!isAdmin || purityBusy) return;
    setPurityBusy(true);
    setPurityError("");
    try {
      const raw = await api(`/admin/exits/${exit.id}/purity`, "POST");
      setPurityResult(parseExitPurity(raw));
    } catch (err) {
      setPurityResult(null);
      setPurityError(clause(err) || "IP 纯净度检测失败");
    } finally {
      setPurityBusy(false);
    }
  };

  const busy = save.busy || concurrencyBusy || purityBusy;
  const choose = (value: string | null) => {
    if (value && value !== where && !busy) { setWhere(value); setResult(null); }
  };
  const chooseConc = (value: string | null) => {
    if (value && value !== concWhere && !busy) setConcWhere(value);
  };

  const pinnedLabel = exit.pinned_gate_name || gates.find((g) => g.id === exit.pinned_gate_id)?.name || (exit.pinned_gate_id ? `VPS #${exit.pinned_gate_id}` : "锁定入口 VPS");
  const locationLabel = where === "center" ? "中心" : gates.find((g) => String(g.id) === where)?.name ?? pinnedLabel;
  const targetName = exit.remark?.trim() || (exit.address ? (exit.port ? `${exit.address}:${exit.port}` : exit.address) : exitTitle(exit));
  const kindLabel = exit.kind === "node" ? "VPS 中转" : exit.kind === "socks5" ? "SOCKS5" : exit.kind === "http" ? "HTTP" : exit.kind === "https" ? "HTTPS" : (exitKindName[exit.kind] ?? exit.kind);
  const pickedForWhere =
    where === "center"
      ? pickExitProbe({
          probes: [...(exit.probes ?? []), ...(exit.probe ? [exit.probe] : [])].filter((p) => p.location === "center"),
        })
      : pickExitProbe(exit, Number(where));
  const existing =
    where === "center"
      ? pickedForWhere
      : pickedForWhere?.location === "gate" && pickedForWhere.gate_id === Number(where)
        ? pickedForWhere
        : undefined;
  const shownResult = result ?? existing ?? null;
  const locationBlocked = pendingRebind
    ? "原绑定入口已删除，请先重新绑定或改为不限制后再实测。"
    : where !== "center" && (loading || !!error)
      ? "正在等待可用 VPS 列表加载完成。"
      : "";

  useConsoleContext({ dialog: { title: "实测代理" } });

  const renderLocation = (value: string, onValueChange: (v: string | null) => void, withAuto: boolean) => pendingRebind ? (
    <Notice tone="warn">原绑定入口「{maskSensitiveText(exit.pinned_gate_name || "已删除 VPS", masked)}」已删除；请先编辑代理并重新绑定新入口 VPS，或改为不限制后再实测。</Notice>
  ) : pinnedOnly ? (
    <>
      <Notice tone="info">此出口已锁定单源入口，仅允许从「{maskSensitiveText(pinnedLabel, masked)}」发起实测，已禁止经控制中心或其他 VPS 发包。</Notice>
      <Field label="测试发起位置" name="location">
        <Segmented
          fullWidth="mobile"
          aria-label="测试发起位置"
          value={value}
          disabled={busy}
          onValueChange={onValueChange}
          options={[[String(exit.pinned_gate_id), pinnedLabel] as const]}
        />
      </Field>
    </>
  ) : (
    <Field label="测试发起位置" name="location">
      {visibleGates.length > 0 && visibleGates.length <= (withAuto ? 2 : 3) ? (
        <Segmented
          fullWidth="mobile"
          aria-label="测试发起位置"
          value={value}
          disabled={busy}
          onValueChange={onValueChange}
          options={[...(withAuto ? [["auto", "自动选最优入口"] as const] : []), ["center", "控制中心"], ...visibleGates.map((g) => [String(g.id), g.name] as const)]}
        />
      ) : (
        <Select value={value} onValueChange={onValueChange} disabled={busy}>
          <SelectTrigger><SelectValue>{value === "auto" ? "自动选最优入口" : value === "center" ? "控制中心" : gates.find((g) => String(g.id) === value)?.name ?? pinnedLabel}</SelectValue></SelectTrigger>
          <SelectContent>{withAuto && <SelectItem value="auto">自动选最优入口</SelectItem>}<SelectItem value="center">控制中心</SelectItem>{visibleGates.map((g) => <SelectItem key={g.id} value={String(g.id)}>{g.name}</SelectItem>)}</SelectContent>
        </Select>
      )}
    </Field>
  );
  const locationSelector = renderLocation(where, choose, false);

  return (
    <Dialog open onOpenChange={(open) => !open && !busy && close()}>
      <DialogContent size="lg">
        <DialogTitle className="flex flex-wrap items-center gap-2">
          <span className="break-all">实测 · {maskSensitiveText(targetName, masked)}</span>
          <Badge variant="soft" tone="neutral">{kindLabel}</Badge>
        </DialogTitle>
        <DialogDescription>
          {tab === "purity"
            ? "按需探测该落地出口的 IP 风险等级、类型、UDP 及 OpenAI / Anthropic / Gemini 实测连通性。"
            : "支持单次连通吞吐检查，以及复用临时内核的阶梯/固定并发压测；中心测通不代表指定 VPS 可用。"}
        </DialogDescription>

        <Tabs
          value={tab}
          onValueChange={(next) => {
            if (!busy && (next === "single" || next === "concurrency" || (isAdmin && next === "purity"))) setTab(next);
          }}
        >
          <TabsList aria-label="实测模式切换">
            <TabsTab value="single">单次实测</TabsTab>
            <TabsTab value="concurrency">并发压测</TabsTab>
            {isAdmin && <TabsTab value="purity">IP 纯净度</TabsTab>}
          </TabsList>

          <TabsPanel value="single">
            {tab === "single" && (
              <Form busy={save.busy} errors={save.errors} onSubmit={() => void save.submit()}>
                {locationSelector}
                {(loading || error) ? <State loading={loading && !error} error={error} onRetry={retry} /> : null}
                <ProbeReadouts result={shownResult} location={locationLabel} historical={!result && Boolean(existing)} />
                <DialogFooter error={save.error} status={<WaitText wait={save.wait} />}>
                  <Button type="button" variant="ghost" onClick={close} disabled={save.busy}>关闭</Button>
                  <Button type="submit" busy={save.busy} busyText="正在实测…" disabled={pendingRebind || (where !== "center" && (loading || !!error))}>开始实测</Button>
                </DialogFooter>
              </Form>
            )}
          </TabsPanel>

          <TabsPanel value="concurrency">
            {tab === "concurrency" && (
              <ConcurrencyProbePanel
                targetKind="exit"
                targetId={exit.id}
                targetName={targetName}
                role={base === "/admin" ? "admin" : "user"}
                location={concWhere === "auto" || concWhere === "center" ? concWhere : "gate"}
                gateId={concWhere === "auto" || concWhere === "center" ? undefined : Number(concWhere)}
                gateName={concWhere === "auto" ? "自动选最优入口" : concWhere === "center" ? "中心" : gates.find((g) => String(g.id) === concWhere)?.name ?? pinnedLabel}
                blockedReason={pendingRebind ? locationBlocked : concWhere !== "auto" && concWhere !== "center" && (loading || !!error) ? "正在等待可用 VPS 列表加载完成。" : undefined}
                topSlot={
                  <>
                    {renderLocation(concWhere, chooseConc, isAdmin)}
                    {(loading || error) ? <State loading={loading && !error} error={error} onRetry={retry} /> : null}
                  </>
                }
                onBusyChange={setConcurrencyBusy}
                onClose={close}
                onSaved={saved}
              />
            )}
          </TabsPanel>
          {isAdmin && (
            <TabsPanel value="purity">
              {tab === "purity" && (
                <div className="stack">
                  <div className="flex flex-wrap items-center justify-end gap-[var(--weir-gap-9)]">
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      className="shrink-0 whitespace-nowrap"
                      busy={purityBusy}
                      busyText="检测中…"
                      onClick={() => void runPurity()}
                    >
                      <ShieldCheck aria-hidden />
                      检测 IP 纯净度
                    </Button>
                  </div>
                  {purityError && <Notice tone="bad" role="alert">{purityError}</Notice>}
                  {purityResult ? (() => {
                    const riskBadge = exitPurityRiskBadge(purityResult.risk);
                    const errorSummary = summarizePurityErrors(purityResult.errors);
                    const measuredValid = Boolean(
                      purityResult.measuredAt && Number.isFinite(new Date(purityResult.measuredAt).getTime()),
                    );
                    return (
                      <div className="stack">
                        <InsetGroup title="检测结果">
                          <InsetRows>
                            <InsetRow className="flex items-center justify-between gap-2">
                              <span className="text-meta text-[var(--weir-ink-2)]">风险等级</span>
                              <Badge variant="status" tone={riskBadge.tone}>{riskBadge.label}</Badge>
                            </InsetRow>
                            <InsetRow className="flex items-center justify-between gap-2">
                              <span className="text-meta text-[var(--weir-ink-2)]">IP 类型</span>
                              <span className="text-body font-medium">{purityResult.type ?? "未知"}</span>
                            </InsetRow>
                            <InsetRow className="flex items-center justify-between gap-2">
                              <span className="text-meta text-[var(--weir-ink-2)]">Google 可用</span>
                              <PurityBoolBadge value={purityResult.googleOk} />
                            </InsetRow>
                            <InsetRow className="flex items-center justify-between gap-2">
                              <span className="text-meta text-[var(--weir-ink-2)]">UDP 支持</span>
                              <PurityBoolBadge value={purityResult.udpOk} />
                            </InsetRow>
                            <InsetRow className="flex items-center justify-between gap-2">
                              <span className="text-meta text-[var(--weir-ink-2)]">检测时间</span>
                              <span
                                className="text-right text-meta tabular-nums text-[var(--weir-ink-2)]"
                                title={purityResult.measuredAt ?? undefined}
                              >
                                {measuredValid
                                  ? `${shortDateTime(purityResult.measuredAt!)}（${relativeTime(purityResult.measuredAt)}）`
                                  : "未知"}
                              </span>
                            </InsetRow>
                          </InsetRows>
                        </InsetGroup>
                        <InsetGroup title="AI 连通">
                          <InsetRows>
                            <AIReachRow label="OpenAI" status={purityResult.ai.openai} />
                            <AIReachRow label="Anthropic（Claude）" status={purityResult.ai.anthropic} />
                            <AIReachRow label="Gemini" status={purityResult.ai.gemini} />
                          </InsetRows>
                        </InsetGroup>
                        {errorSummary.visible.length > 0 && (
                          <Notice tone="warn">
                            <ul className="space-y-0.5 break-words">
                              {errorSummary.visible.map((msg, idx) => (
                                <li key={`${idx}-${msg}`}>{msg}</li>
                              ))}
                              {errorSummary.extra > 0 && (
                                <li className="text-[var(--weir-ink-2)]">另 {errorSummary.extra} 条</li>
                              )}
                            </ul>
                          </Notice>
                        )}
                        <Collapsible title="查看原始响应 JSON">
                          <CodeBlock>{JSON.stringify(purityResult.raw ?? {}, null, 2)}</CodeBlock>
                        </Collapsible>
                      </div>
                    );
                  })() : !purityError && !purityBusy ? (
                    <Notice role="status">尚未检测，点击上方「检测 IP 纯净度」按需发起探测。</Notice>
                  ) : null}
                  <DialogFooter>
                    <Button type="button" variant="ghost" onClick={close} disabled={purityBusy}>关闭</Button>
                  </DialogFooter>
                </div>
              )}
            </TabsPanel>
          )}
        </Tabs>
      </DialogContent>
    </Dialog>
  );
}

function AIReachRow({ label, status }: { label: string; status: AIReachStatus }) {
  const badge = aiReachBadge(status);
  return (
    <InsetRow className="flex flex-col gap-1">
      <div className="flex min-w-0 items-center justify-between gap-3">
        <span className="min-w-0 text-meta text-[var(--weir-ink-2)]">{label}</span>
        <Badge
          variant="soft"
          tone={badge.tone}
          className="shrink-0 whitespace-nowrap"
          title={badge.hint}
        >
          {badge.label}
        </Badge>
      </div>
      {badge.hint && (
        <span className="min-w-0 break-words text-left text-meta text-[var(--weir-ink-3)]">
          {badge.hint}
        </span>
      )}
    </InsetRow>
  );
}

function PurityBoolBadge({ value }: { value: boolean | null }) {
  if (value === true) return <Badge variant="status" tone="ok">可用</Badge>;
  if (value === false) return <Badge variant="status" tone="bad">不可用</Badge>;
  return <Badge variant="status" tone="neutral">未知</Badge>;
}
