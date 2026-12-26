// 安全防御：Laya 判断安全事件 → 可疑事件交给 dsh 分析 → dsh 只能提交防御草稿，由 Weir 弹窗确认后封禁。
// 规则防线（限流、失败登录计数）不依赖任何模型；Laya 或 dsh 不可用时事件照常记录，判断显示为「未知」。
import { useEffect, useState, type ReactNode } from "react";
import { useSearchParams } from "react-router-dom";
import { useQueryClient } from "@tanstack/react-query";
import { useLiveRefetch, useQuery } from "../lib/query";
import { ActionGroup, Badge, Button, Collapsible, DotPulse, Field, Form, FormGrid, Input, Notice, SwitchField, Table, TableBody, TableCell, TableHead, TableHeader, TableRow, PasswordInput, useConfirm } from "@weir/ui";
import { api } from "../api";
import { useFormAction, useRowAction } from "../lib/action";
import { ActionsWait } from "./wait";
import { bytes, date } from "../lib/models";
import { State } from "./feedback";
import { Section } from "./system-settings";
import { useConsoleContext } from "../lib/console-context";
import { useDraft, useUnsavedChanges } from "../lib/dirty";
import { LayaHosting } from "../features/ai/laya-hosting";
import { GateLayaHosting } from "../features/ai/laya-gate-hosting";
import { layaTargetTone, type LayaTarget, type LayaTargetsResponse } from "../features/ai/laya-targets";
import { OpsRecords } from "../features/ai/ops-records";
import { LayaDiscovery } from "../features/ai/laya-discovery";

interface LayaView {
  mode?: "center" | "gate";
  gate_id?: number;
  enabled: boolean;
  verified?: boolean;
  url: string;
  model: string;
  key_set: boolean;
  warmup_seconds?: number;
  compatibility?: { installed_version?: string; verified_range: string; verified: boolean; enable_background: boolean; code?: string; reason?: string };
}

type Verdict = { verdict: { category: string; confidence: number; code?: string; threshold?: number } };

function layaUnknownMessage(v: Verdict["verdict"], savedTarget: string) {
  if (v.code === "low_confidence") {
    return `模型已正常推理，但置信度 ${Math.round(v.confidence * 100)}% 低于当前阈值 ${Math.round((v.threshold ?? 0.6) * 100)}%；${savedTarget}，请检查 AI 偏好阈值或重试`;
  }
  return `实测返回「未知」（${v.code || "未说明原因"}），${savedTarget}`;
}

export function LayaCard({ hosting = true }: { hosting?: boolean }) {
  const client = useQueryClient();
  const confirm = useConfirm();
  const [params] = useSearchParams();
  const initialHost = params.get("host") || "";
  const [managedId, setManagedId] = useState(initialHost);
  useEffect(() => {
    if (initialHost) setManagedId(initialHost);
  }, [initialHost]);

  const targetsInterval = useLiveRefetch(5000, 60_000);
  const q = useQuery({ queryKey: ["laya"], queryFn: () => api("/admin/defense/laya") as Promise<LayaView> });
  const targetsQ = useQuery({ queryKey: ["laya-targets"], queryFn: () => api("/admin/defense/laya/targets") as Promise<LayaTargetsResponse>, enabled: hosting, refetchInterval: targetsInterval });
  const draft = useDraft({ mode: q.data?.mode ?? "center", gate_id: q.data?.gate_id ?? 0, enabled: q.data?.enabled ?? false, url: q.data?.url ?? "", model: q.data?.model || "laya:multilingual", warmup_seconds: q.data?.warmup_seconds ?? 300 });
  const setDraft = draft.set;
  const [key, setKey] = useState("");
  const [lastRunKey, setLastRunKey] = useState<string>("");
  const v = draft.value;
  useUnsavedChanges(key !== "");
  useConsoleContext({ notices: ["Laya 部署、切换与启用统一在此管理；判断规则在 AI 偏好中维护。"], form: [{ key: "laya_key", label: "Laya API Key", secret: true, filled: key !== "" }] });

  const refreshAll = () => {
    void q.refetch();
    void targetsQ.refetch();
    void client.invalidateQueries({ queryKey: ["observe-system-health"] });
    void client.invalidateQueries({ queryKey: ["notices"] });
    void client.invalidateQueries({ queryKey: ["gates"] });
  };

  const save = useFormAction(() => api("/admin/defense/laya", "PUT", { mode: "center", gate_id: 0, enabled: v?.enabled, url: v?.url, model: v?.model, warmup_seconds: v?.warmup_seconds ?? 300, key }), {
    ok: "已保存",
    fields: { invalid_laya_url: "url", invalid_laya_gate: "gate_id", invalid_laya_settings: "model" },
    onSuccess: () => {
      draft.commit();
      setKey("");
      refreshAll();
    },
  });
  const { run, isBusy, waitFor } = useRowAction<string>();

  const test = () => {
    setLastRunKey("test");
    return run("test", async (track) => { const result = await api("/admin/defense/laya/test-async", "POST", undefined, track); refreshAll(); return result; }, (r) => {
      const { verdict } = r as Verdict;
      return `${verdict.category === "unknown" ? "Laya 判断未达阈值" : "Laya 测试通过"}：测试事件判为「${verdicts[verdict.category] ?? verdict.category}」`;
    }, { detail: (r) => {
      const { verdict } = r as Verdict;
      if (verdict.code === "low_confidence") {
        return `模型已响应，置信度 ${Math.round(verdict.confidence * 100)}% 低于当前阈值 ${Math.round((verdict.threshold ?? 0.6) * 100)}%`;
      }
      return verdict.category === "unknown" ? "判断未知，请查看活动记录" : `置信度 ${Math.round(verdict.confidence * 100)}%`;
    }, fail: "Laya 测试未通过", wait: { label: "正在请 Laya 判断测试事件", max: v?.warmup_seconds ?? 300 } });
  };

  const toggleEnabled = (on: boolean) => {
    if (!q.data) return;
    setLastRunKey("toggle");
    void run("toggle", async () => {
      await api("/admin/defense/laya", "PUT", {
        mode: q.data.mode ?? "center",
        gate_id: q.data.gate_id ?? 0,
        enabled: on,
        url: q.data.url ?? "",
        model: q.data.model || "laya:multilingual",
        warmup_seconds: q.data.warmup_seconds ?? 300,
        key: "",
      });
      draft.reset();
      refreshAll();
    }, on ? "已开启 Laya 判断" : "已暂停 Laya 判断", { fail: "切换启用状态失败" });
  };

  const activateTarget = async (target: LayaTarget) => {
    const model = target.model || q.data?.model || "laya:multilingual";
    const warmup = q.data?.warmup_seconds ?? 300;
    const isGate = target.mode === "gate";
    const url = isGate ? "" : (target.endpoint || q.data?.url || "http://127.0.0.1:11435");
    if (!await confirm({
      title: `切换全局 Laya 到「${target.name}」并实测启用？`,
      description: `中心会先把推理位置保存到「${target.name}」（模型 ${model}），随即派发测试事件做预热实测（时限 ${warmup} 秒），通过后立即开启全局 Laya 判断。`,
      confirmText: "切换并实测启用",
    })) return;
    const runKey = `activate:${target.id}`;
    setLastRunKey(runKey);
    await run(runKey, async (track) => {
      const payload = { mode: target.mode, gate_id: isGate ? (target.gate_id ?? 0) : 0, url, model, warmup_seconds: warmup, key: "" };
      await api("/admin/defense/laya", "PUT", { ...payload, enabled: false });
      const result = (await api("/admin/defense/laya/test-async", "POST", undefined, track)) as Verdict;
      if (result.verdict.category === "unknown") {
        refreshAll();
        throw new Error(layaUnknownMessage(result.verdict, `已将推理位置指向「${target.name}」但未启用判断`));
      }
      await api("/admin/defense/laya", "PUT", { ...payload, enabled: true });
      draft.reset();
      setKey("");
      refreshAll();
      return result;
    }, `已切换到「${target.name}」并启用 Laya 判断`, {
      detail: (r) => `测试事件判为「${verdicts[(r as Verdict).verdict.category] ?? (r as Verdict).verdict.category}」（${Math.round((r as Verdict).verdict.confidence * 100)}%）`,
      fail: "切换或实测启用未完成",
      wait: { label: `正在让「${target.name}」预热模型并实测推理`, max: warmup },
    });
  };

  const saveAndEnableExternal = () => {
    if (!v) return;
    const payload = { mode: "center" as const, gate_id: 0, url: v.url, model: v.model, warmup_seconds: v.warmup_seconds ?? 300 };
    setLastRunKey("enable-external");
    void run("enable-external", async (track) => {
      await api("/admin/defense/laya", "PUT", { ...payload, enabled: false, key });
      setKey("");
      const result = (await api("/admin/defense/laya/test-async", "POST", undefined, track)) as Verdict;
      if (result.verdict.category === "unknown") {
        refreshAll();
        throw new Error(layaUnknownMessage(result.verdict, "已保存外部实例地址但未启用判断"));
      }
      await api("/admin/defense/laya", "PUT", { ...payload, enabled: true, key: "" });
      draft.reset();
      refreshAll();
      return result;
    }, "外部 Laya 实例实测通过并已启用", {
      detail: (r) => `测试事件判为「${verdicts[(r as Verdict).verdict.category] ?? (r as Verdict).verdict.category}」（${Math.round((r as Verdict).verdict.confidence * 100)}%）`,
      fail: "保存或实测启用未完成",
      wait: { label: "正在保存外部地址并请 Laya 预热实测", max: v.warmup_seconds ?? 300 },
    });
  };

  const targets = targetsQ.data?.targets ?? [];
  const activeTarget = targets.find((t) => t.active);
  const externalInfo = targetsQ.data?.external;
  const allBusy = save.busy || isBusy();
  const currentWait = waitFor("test") || (lastRunKey ? waitFor(lastRunKey) : null) || waitFor("enable-external");
  const canExternalEnable = !!v && Boolean(v.model.trim()) && Boolean(v.url.trim());

  return (
    <Section title="Laya 安全与运维判断" description="统一查看本机与全部 VPS 的部署资格和运行状态；部署、切换与实测启用全部在此完成，判断问题与阈值由 AI 偏好管理。">
      {q.isPending || q.error || !v ? <State loading={q.isPending} error={q.error} onRetry={() => q.refetch()} /> : (
        <div className="stack">
          <div className="settings-group">
            <SwitchField
              placement="end"
              label="启用全局 Laya 判断"
              checked={!!q.data?.enabled}
              disabled={allBusy || (!q.data?.enabled && !q.data?.verified)}
              onCheckedChange={toggleEnabled}
            />
            <small>
              {q.data?.enabled
                ? activeTarget
                  ? `当前由「${activeTarget.name}」承担全局判断（模型 ${q.data.model}）。`
                  : externalInfo
                    ? `当前由外部实例 ${externalInfo.url} 承担全局判断（模型 ${q.data.model}）。`
                    : `全局 Laya 判断已开启（模型 ${q.data.model}）。`
                : "在下方选择任意已就绪机器点「切换并实测启用」即可一步完成验证与开启。"}
            </small>
          </div>
          {q.data?.enabled && <Notice tone={q.data.compatibility?.enable_background ? "info" : "warn"}>实际版本：{q.data.compatibility?.installed_version ?? "未知"}；已验证范围：{q.data.compatibility?.verified_range ?? "未知"}。{q.data.compatibility?.enable_background ? "版本已验证，后台分析仍受总开关和权限限制。" : q.data.compatibility?.reason ?? "版本状态未知，后台分析暂停。"}</Notice>}

          {hosting && (
            <div className="stack">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <strong className="text-body">推理位置与部署总览</strong>
                <Button size="xs" variant="ghost" disabled={targetsQ.isFetching} onClick={() => void targetsQ.refetch()}>刷新机器状态</Button>
              </div>
              {targetsQ.isPending || targetsQ.error ? <State loading={targetsQ.isPending} error={targetsQ.error} onRetry={() => targetsQ.refetch()} /> : (
                <ul className="divide-y divide-[var(--weir-line-soft)] rounded-[var(--weir-radius-card)] border border-[var(--weir-line)] bg-[var(--weir-panel)]">
                  {targets.map((t) => {
                    const specs = [t.host, t.mem_total ? `${bytes(t.mem_total)} 内存` : "", t.disk_free ? `剩余 ${bytes(t.disk_free)}` : "", t.arch].filter(Boolean).join(" · ");
                    const isManaged = managedId === t.id;
                    return (
                      <li key={t.id} className="flex flex-wrap items-center justify-between gap-[var(--weir-space-3)] p-[var(--weir-space-3)]">
                        <div className="min-w-0 flex-1 stack-tight">
                          <div className="flex flex-wrap items-center gap-[var(--weir-space-2)]">
                            <strong>{t.name}</strong>
                            <Badge variant="soft" tone={layaTargetTone(t.status)}>{t.status_label}</Badge>
                            {t.version && <code className="text-fine text-[var(--weir-ink-3)]">{t.version}</code>}
                          </div>
                          {specs && <div className="text-fine text-[var(--weir-ink-3)]">{specs}</div>}
                          {t.reason && <div className="text-meta text-[var(--weir-ink-2)]">{t.reason}</div>}
                        </div>
                        <div className="flex flex-wrap items-center gap-[var(--weir-gap-7)]">
                          {t.active && (
                            <Button size="sm" variant="outline" disabled={allBusy} busy={isBusy("test")} busyText="正在实测…" onClick={() => void test()}>重新实测</Button>
                          )}
                          {!t.active && t.can_activate && (
                            <Button size="sm" disabled={allBusy} busy={isBusy(`activate:${t.id}`)} busyText="正在实测启用…" onClick={() => void activateTarget(t)}>切换并实测启用</Button>
                          )}
                          {t.can_deploy && (
                            <Button size="sm" variant={t.active || t.can_activate ? "ghost" : "outline"} onClick={() => setManagedId(isManaged ? "" : t.id)}>
                              {isManaged ? "收起管理" : t.deployed ? "管理" : t.prepared ? "安装 / 启动" : "部署"}
                            </Button>
                          )}
                        </div>
                      </li>
                    );
                  })}
                </ul>
              )}
              <ActionsWait wait={currentWait} />
              {managedId === "center" && <LayaHosting onChanged={refreshAll} />}
              {managedId.startsWith("gate:") && Number(managedId.slice(5)) > 0 && (
                <GateLayaHosting key={managedId} gateId={Number(managedId.slice(5))} onChanged={refreshAll} />
              )}
            </div>
          )}

          <Collapsible title="外部 Laya 实例与高级参数" summary={externalInfo ? externalInfo.url : `模型 ${v.model} · 时限 ${v.warmup_seconds ?? 300}s`} defaultOpen={!!externalInfo || !hosting}>
            <div className="stack">
              <Form busy={allBusy} errors={save.errors} onSubmit={() => void save.submit()}>
                <FormGrid>
                  <Field label="外部 Laya 地址" name="url" required hint="HTTPS；本机回环允许 HTTP，自动补上 /v1/systemone。"><Input required type="url" placeholder="http://127.0.0.1:11435" value={v.url} onChange={(e) => setDraft({ ...v, mode: "center", gate_id: 0, enabled: false, url: e.target.value })} /></Field>
                  <Field label="模型" name="model" required><Input required placeholder="laya:multilingual" value={v.model} onChange={(e) => setDraft({ ...v, enabled: false, model: e.target.value })} /></Field>
                  <Field label="预热与手动测试时限（秒）" name="warmup_seconds" hint="30 至 1800 秒，默认 300 秒；后台判断仍使用短超时。"><Input required type="number" min={30} max={1800} value={v.warmup_seconds ?? 300} onChange={(e) => setDraft({ ...v, warmup_seconds: Number(e.target.value) })} /></Field>
                  <Field label="API Key" hint={q.data?.key_set ? "已保存；留空则沿用。" : "可选；官方回环实例可以不填。加密保存，不会再显示。"}>
                    <PasswordInput autoComplete="off" value={key} onChange={(e) => { setKey(e.target.value); setDraft({ ...v, enabled: false }); }} />
                  </Field>
                </FormGrid>
                <ActionGroup>
                  <Button type="button" disabled={allBusy || !canExternalEnable} busy={isBusy("enable-external")} busyText="正在实测启用…" onClick={saveAndEnableExternal}>保存并实测启用</Button>
                  <Button type="submit" variant="outline" disabled={allBusy} busy={save.busy} busyText="正在保存…">仅保存</Button>
                  <Button type="button" variant="outline" disabled={allBusy || draft.changed || key !== ""} onClick={() => void test()} busy={isBusy("test")} busyText="正在测试…">仅测试当前配置</Button>
                </ActionGroup>
              </Form>
              {save.error && <Notice tone="bad">{save.error}</Notice>}
              {hosting && <LayaDiscovery url={v.url} model={v.model} apiKey={key} onAttached={() => { draft.reset(); setKey(""); refreshAll(); }} />}
            </div>
          </Collapsible>

          <OpsRecords />
        </div>
      )}
    </Section>
  );
}

interface SecurityEvent {
  id: number;
  kind: string;
  scope: string;
  source_ip: string;
  failed_logins_10m: number;
  status: string;
  created_at: string;
  trace_id?: string;
  laya?: { category: string; confidence: number; code?: string; profile_version?: string };
  laya_error?: string;
  analysis?: string;
}

const verdicts: Record<string, string> = { suspicious: "可疑", normal: "正常", unknown: "未知" };
const kinds: Record<string, string> = { "repeated-login-failure": "连续登录失败", "rate-limit": "触发限流" };
const statuses: Record<string, [string, "ok" | "warn" | "bad" | "neutral"]> = {
  new: ["待处理", "warn"],
  analyzing: ["dsh 分析中", "neutral"],
  drafted: ["等待确认", "warn"],
  blocked: ["已封禁", "ok"],
  dismissed: ["已忽略", "neutral"],
  no_action: ["dsh 认为无需处置", "ok"],
};

export function EventsCard({ dshReady, pick }: { dshReady: boolean; pick?: (id: number, name: string) => ReactNode }) {
  const eventsInterval = useLiveRefetch(5000, 60_000);
  const q = useQuery({ queryKey: ["defense-events"], queryFn: () => api("/admin/defense/events") as Promise<{ events: SecurityEvent[]; analyzing: string }>, refetchInterval: eventsInterval });
  const { run, isBusy } = useRowAction<number>({ refetch: q.refetch });
  const act = (id: number, path: string, ok: string) => run(id, () => api(path, "POST"), ok);
  const [acting, setActing] = useState<"analyze" | "dismiss">("dismiss");
  return (
    <Section title="安全事件" description="规则发现的异常（连续登录失败、触发限流）。可直接让 dsh 分析或忽略；也可勾选记录用于顶部诊断包预览。dsh 认为需要处置时会弹窗请你确认封禁。">
      {Boolean(q.data?.analyzing) && <DotPulse label="dsh 正在分析安全事件" tone="accent" className="mb-2" />}
      {q.isPending || q.error ? <State loading={q.isPending} error={q.error} onRetry={() => q.refetch()} /> : q.data.events.length === 0 ? <State empty="还没有安全事件" /> : (
        <Table>
          <TableHeader><TableRow>{pick && <TableHead className="w-[45px]"><span className="sr-only">选择</span></TableHead>}<TableHead>时间</TableHead><TableHead>事件</TableHead><TableHead>来源</TableHead><TableHead>Laya</TableHead><TableHead>状态</TableHead><TableHead>操作</TableHead></TableRow></TableHeader>
          <TableBody>
            {q.data.events.map((e) => {
              const [label, tone] = statuses[e.status] ?? [e.status, "neutral"];
              return (
                <TableRow key={e.id}>
                  {pick && <TableCell>{pick(e.id, `安全事件 #${e.id}`)}</TableCell>}
                  <TableCell className="whitespace-nowrap text-meta">{date(e.created_at)}{e.trace_id && <small className="block font-mono text-fine text-[var(--weir-ink-3)]">{e.trace_id.slice(0, 8)}…</small>}</TableCell>
                  <TableCell>{kinds[e.kind] ?? e.kind}<small className="block text-[var(--weir-ink-3)]">10 分钟内失败登录 {e.failed_logins_10m} 次</small></TableCell>
                  <TableCell><code className="text-meta">{e.source_ip || "未知"}</code></TableCell>
                  <TableCell>{e.laya ? <span title={[e.laya_error, e.laya.code, e.laya.profile_version].filter(Boolean).join(" · ")}><Badge variant="soft" tone={e.laya.category === "suspicious" ? "bad" : e.laya.category === "normal" ? "ok" : "neutral"}>{verdicts[e.laya.category] ?? e.laya.category}{e.laya.category !== "unknown" && ` ${Math.round(e.laya.confidence * 100)}%`}</Badge></span> : <small className="text-[var(--weir-ink-3)]" title={e.laya_error}>未知</small>}</TableCell>
                  <TableCell><Badge variant="soft" tone={tone}>{label}</Badge>{e.analysis && <small className="mt-1 block max-w-[28ch] whitespace-pre-wrap break-words">{e.analysis}</small>}</TableCell>
                  <TableCell>
                    {(e.status === "new" || e.status === "no_action") && (
                      <div className="flex flex-wrap gap-1">
                        <Button size="xs" variant="outline" disabled={!dshReady || !!q.data.analyzing || isBusy()} busy={isBusy(e.id) && acting === "analyze"} busyText="正在交给 dsh…" title={dshReady ? undefined : "需要先在「系统设置 → AI 与护栏 → dsh 服务与版本」启用并启动 dsh"} onClick={() => { setActing("analyze"); void act(e.id, `/admin/defense/events/${e.id}/analyze`, "已交给 dsh 分析"); }}>让 dsh 分析</Button>
                        <Button size="xs" variant="ghost" disabled={isBusy()} busy={isBusy(e.id) && acting === "dismiss"} busyText="正在忽略…" onClick={() => { setActing("dismiss"); void act(e.id, `/admin/defense/events/${e.id}/dismiss`, "已忽略"); }}>忽略</Button>
                      </div>
                    )}
                  </TableCell>
                </TableRow>
              );
            })}
          </TableBody>
        </Table>
      )}
    </Section>
  );
}

interface Block {
  key: string;
  ip: string;
  until: string;
  event_id: number;
  reason: string;
}

export function BlocksCard() {
  const blocksInterval = useLiveRefetch(15000, 120_000);
  const q = useQuery({ queryKey: ["defense-blocks"], queryFn: async () => (await api("/admin/defense/blocks")).blocks as Block[], refetchInterval: blocksInterval });
  const { run, isBusy } = useRowAction<string>({ refetch: q.refetch });
  const unblock = (b: Block) => run(b.key, () => api("/admin/defense/blocks/" + b.key, "DELETE"), `已解封 ${b.ip}`, { fail: "解封失败" });
  return (
    <Section title="当前封禁" description="只有你确认过的防御草稿会产生封禁，到期自动解除。VPS 的设备连接不受封禁影响。">
      {q.isPending || q.error ? <State loading={q.isPending} error={q.error} onRetry={() => q.refetch()} /> : q.data.length === 0 ? <State empty="没有封禁中的来源" /> : (
        <ul className="stack">
          {q.data.map((b) => (
            <li key={b.key} className="flex flex-wrap items-center justify-between gap-[var(--weir-space-2)] rounded-[var(--weir-radius)] border border-[var(--weir-line)] p-[var(--weir-space-2)]">
              <span><code>{b.ip}</code><small className="ml-2 text-[var(--weir-ink-3)]">到 {date(b.until)} · 事件 #{b.event_id}</small><small className="block whitespace-pre-wrap break-words">{b.reason}</small></span>
              <Button size="sm" variant="outline" disabled={isBusy()} busy={isBusy(b.key)} busyText="正在解封…" onClick={() => void unblock(b)}>解封</Button>
            </li>
          ))}
        </ul>
      )}
    </Section>
  );
}
