import { discardChangesConfirm, useUnsavedChanges } from "../lib/dirty";
import { useSearchParams } from "react-router-dom";
import { proxyTargets, proxyURL } from "../lib/proxy-targets";
import { useEffect, useRef, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Pencil, Plus, Search, Trash2 } from "lucide-react";
import {
  ActionButton, ActionGroup, Badge, Button, Collapsible, Dialog, DialogContent, DialogDescription, DialogFooter, DialogTitle,
  Field, Form, Input, InsetGroup, LaneMap, Notice, Select, SelectContent, SelectItem, SelectTrigger, SelectValue, SortableList, SwitchField, SwitchGroup, Textarea, useConfirm, useMotionTier,
  type ActionState,
} from "@weir/ui";
import { api, ApiError, isConflict } from "../api";
import { field, useConsoleContext } from "../lib/console-context";
import type { CustomEntry, CustomMatch, CustomResult, CustomRuleKind, ProxyView } from "../lib/core";
import { buildCustomRuleLanes } from "../lib/distribution-view";
import type { Pending } from "../lib/action";
import { ConflictNotice } from "./feedback";
import { WaitText } from "./wait";

const kinds: Record<CustomRuleKind, string> = { domain: "完整域名", domain_suffix: "域名后缀", domain_keyword: "域名关键词", ip_cidr: "IP 段" };
const matchKinds: Record<string, string> = { ...kinds, rule_set: "域名规则集", geoip: "IP 归属地" };
const wait = (ms: number) => new Promise<void>((resolve) => setTimeout(resolve, ms));
type TestResult = { target: string; match: CustomMatch; entry_matches?: boolean; entry_enabled?: boolean; entry_id?: string; revision?: number };
type Target = [string, string];

function TargetSelect({ value, onChange, targets, disabled }: { value: string; onChange: (v: string) => void; targets: Target[]; disabled?: boolean }) {
  return <Select value={value} onValueChange={(v) => onChange(String(v))} disabled={disabled}>
    <SelectTrigger aria-label="规则走向"><SelectValue>{targets.find(([key]) => key === value)?.[1] ?? "请选择新走向"}</SelectValue></SelectTrigger>
    <SelectContent>{targets.map(([key, label]) => <SelectItem key={key} value={key}>{label}</SelectItem>)}</SelectContent>
  </Select>;
}

export function CustomRulesCard({ base, view, onSaved, readOnly = false }: { base: string; view: ProxyView; onSaved: () => Promise<unknown>; readOnly?: boolean }) {
  const c = view.custom;
  const [params, setParams] = useSearchParams();
  const confirm = useConfirm();
  const client = useQueryClient();
  const tier = useMotionTier();
  const [selectedLaneId, setSelectedLaneId] = useState<string | null>(null);
  const [dialog, setDialog] = useState<"add" | CustomEntry | null>(null);
  const [source, setSource] = useState("");
  const [addTarget, setAddTarget] = useState("proxy");
  const [addBypass, setAddBypass] = useState(false);
  const [editing, setEditing] = useState<CustomEntry | null>(null);
  const [editingRevision, setEditingRevision] = useState(c.revision);
  const [parsed, setParsed] = useState<CustomResult | null>(null);
  const [previewSource, setPreviewSource] = useState("");
  const [testRow, setTestRow] = useState<string | null>(null);
  const [testTarget, setTestTarget] = useState("");
  const [result, setResult] = useState<TestResult | null>(null);
  const [resultStale, setResultStale] = useState(false);
  const [states, setStates] = useState<Record<string, ActionState>>({});
  const [busy, setBusy] = useState(false);
  const active = useRef(false);
  const mounted = useRef(true);
  const timers = useRef<ReturnType<typeof setTimeout>[]>([]);
  const [pending, setPending] = useState<Pending | null>(null);
  const [message, setMessage] = useState("");
  const [tone, setTone] = useState<"ok" | "warn" | "bad">("ok");
  const [removing, setRemoving] = useState<string | null>(null);
  const [errorField, setErrorField] = useState<Record<string, string> | undefined>();
  const [ordered, setOrdered] = useState<CustomEntry[] | null>(null);
  const [conflictError, setConflictError] = useState<ApiError | null>(null);
  useEffect(() => {
    setOrdered(null);
  }, [c.revision]);
  useEffect(() => {
    const id = params.get("rule");
    if (id === "new") { setDialog("add"); setAddBypass(false); }
    else if (id && !dialog) { const e = c.entries.find((e) => e.id === id); if(e) { const norm = { ...e, bypass: Boolean(e.bypass) }; setDialog(norm); setEditing({ ...norm }); setEditingRevision(c.revision); } }
    else if (!id) {setDialog(null);setEditing(null);}
  }, [params.get("rule")]);
  const root = "/custom";
  const markSaved = useUnsavedChanges(dialog === "add" ? !!source : !!editing && JSON.stringify(editing) !== JSON.stringify(dialog));
  const closeDialog = async () => { if (!busy && (!(dialog === "add" ? !!source : !!editing && JSON.stringify(editing) !== JSON.stringify(dialog)) || await confirm(discardChangesConfirm("清单修改尚未保存。")))) {markSaved();setDialog(null);setEditing(null);setParams((p)=>{p.delete("rule");return p;});} };
  const targets: Target[] = proxyTargets(view);
  const targetText = (target: string) => target === "reject" ? "拒绝" : targets.find(([key]) => key === target)?.[1] ?? "已不支持拒绝，请先选择新走向";
  useEffect(() => {
    mounted.current = true;
    return () => { mounted.current = false; timers.current.forEach(clearTimeout); };
  }, []);
  useEffect(() => { if (testRow) { setResult(null); setResultStale(true); } }, [c.revision, view.policy.revision, view.types.map((x) => x.key + ":" + x.enabled).join("|")]);
  useConsoleContext({
    dialog: dialog ? { title: dialog === "add" ? "批量添加分流规则" : "修改分流规则" } : undefined,
    form: [
      field("custom.source", "批量添加分流规则", source),
      field("custom.target", "添加走向", addTarget),
      field("custom.addBypass", "批量彻底绕过", addTarget === "direct" ? String(addBypass) : undefined),
      field("custom.test", "测试目标", testTarget),
      field("custom.entry", "编辑规则", editing?.value),
      field("custom.entryBypass", "编辑彻底绕过", editing ? String(Boolean(editing.bypass)) : undefined),
    ],
  });

  const run = async (key: string, path: string, method: string, body: unknown, options: { save?: boolean; remove?: string } = {}) => {
    if (active.current) return null;
    active.current = true;
    setBusy(true); setStates({ [key]: "busy" }); setMessage(""); setErrorField(undefined); setConflictError(null);
    const started = Date.now();
    let committed = false;
    setPending({ since: started, label: options.save ? "正在检查并保存清单" : "正在计算规则", max: options.save ? 60 : undefined });
    try {
      const response = await api(proxyURL(base, path), method, body, { onJob: (job) => { if (mounted.current) setPending({ since: started, label: "正在处理清单", job }); } });
      committed = !!options.save;
      if (!mounted.current) return response;
      if (options.remove) {
        setRemoving(options.remove);
        await wait(250);
      }
      if (options.save) {
        client.setQueryData(["proxy", base], response);
        await onSaved();
      }
      if (!mounted.current) return response;
      const unknown = options.save && response.custom?.check?.status === "unknown";
      setStates({ [key]: unknown ? "warn" : "ok" });
      setTone(unknown ? "warn" : "ok");
      setMessage(options.save ? unknown ? `已保存；内核检查未知：${response.custom.check.detail}。客户端下次定时或手动更新订阅时生效。` : "已保存，客户端下次定时或手动更新订阅时生效。" : "计算完成；仅计算规则，不发起连接。");
      timers.current.push(setTimeout(() => { if (mounted.current) setStates((s) => s[key] === "busy" ? s : { ...s, [key]: "idle" }); }, 1200));
      return response;
    } catch (error) {
      if (!mounted.current) return null;
      setStates({ [key]: "error" }); setTone("bad");
      const text = error instanceof Error ? error.message : String(error);
      setMessage(committed ? "清单已保存，但刷新列表未完成：" + text + " 请刷新后核对。" : text);
      if (error instanceof ApiError) {
        if (error.code === "invalid_test_target") setErrorField({ target: text });
        if (["invalid_custom_entry", "duplicate_custom_entry"].includes(error.code)) setErrorField({ value: text });
        if (error.code === "invalid_custom_bypass") setErrorField(dialog === "add" ? { source: text } : { value: text });
        if (error.code === "custom_rules_too_large") setErrorField({ source: text });
        if (isConflict(error) || error.code === "custom_revision_conflict") {
          setConflictError(error);
        }
        if (["custom_check_failed", "custom_revision_conflict"].includes(error.code)) {
          try { await onSaved(); } catch { /* 原错误保留，下一次重试仍会校验版本。 */ }
        }
      }
      return null;
    } finally {
      active.current = false;
      if (mounted.current) { setBusy(false); setPending(null); setRemoving(null); }
    }
  };
  const state = (key: string) => states[key] ?? "idle";
  const invalidateTest = () => { if (result) setResultStale(true); setResult(null); };
  const displayedEntries = ordered ?? c.entries;
  const lanes = buildCustomRuleLanes(displayedEntries, targetText);
  const handleSelectLane = (id: string) => {
    setSelectedLaneId((prev) => (prev === id ? null : id));
    const el = document.querySelector<HTMLElement>(`[data-entry-id="${CSS.escape(id)}"]`);
    if (el) {
      el.scrollIntoView({ block: "center", behavior: tier === "lite" ? "auto" : "smooth" });
      el.classList.add("weir-flash");
      window.setTimeout(() => el.classList.remove("weir-flash"), 2200);
    }
  };
  const handleReorder = async (next: CustomEntry[], from: number, to: number) => {
    const moved = displayedEntries[from];
    if (!moved || from === to) return;
    setOrdered(next);
    const response = await run("reorder:" + moved.id, root + "/entries/" + encodeURIComponent(moved.id), "PATCH", { revision: c.revision, position: to }, { save: true });
    if (mounted.current && !response) {
      setOrdered(null);
    }
  };
  const openTest = (e: CustomEntry | null) => {
    setTestRow(e?.id ?? "all"); setResult(null); setResultStale(false); setErrorField(undefined);
    setTestTarget(e && (e.kind === "domain" || e.kind === "domain_suffix") ? e.value : e?.kind === "ip_cidr" && /\/(32|128)$/.test(e.value) ? e.value.split("/")[0] : "");
  };
  const testForm = (entry: CustomEntry | null, draft = false) => <Form errors={errorField} busy={busy} className="stack gap-2 rounded-[var(--weir-radius)] bg-[var(--weir-well)] p-3" onSubmit={async () => {
    setResult(null); setResultStale(false);
    const response = await run("test:" + (draft ? "draft" : entry?.id ?? "all"), entry ? root + "/entries/" + encodeURIComponent(entry.id) + "/test" : root + "/test", "POST", { target: testTarget, revision: draft ? editingRevision : c.revision, ...(draft ? { entry } : {}) });
    if (response) setResult(response);
  }}>
    <div className="flex flex-wrap items-start gap-2">
      <Field label={entry ? "本条规则的测试目标" : "整份清单的测试目标"} name="target" required className="min-w-0 flex-1 basis-48">
        <Input value={testTarget} onChange={(e) => { setTestTarget(e.target.value); if (result) setResultStale(true); setResult(null); }} placeholder="输入具体网址、域名或 IP" />
      </Field>
      <ActionButton type="submit" variant="outline" className="sm:mt-7" disabled={busy || !testTarget.trim()} state={state("test:" + (draft ? "draft" : entry?.id ?? "all"))} busyText="正在计算…"><Search />测试</ActionButton>
      {!draft && <Button type="button" variant="ghost" className="sm:mt-7" onClick={() => setTestRow(null)}>收起</Button>}
    </div>
    {result ? <TestOutput result={result} /> : resultStale ? <p className="m-0 text-meta text-[var(--weir-warn-ink)]">设置或测试目标已变化，旧结果已失效，请重新测试。</p> : <p className="m-0 text-meta text-[var(--weir-ink-3)]">{draft ? "测试尚未保存的本条修改；" : ""}只计算规则，不连接网站。</p>}
  </Form>;

  const globalStatus = pending ? <WaitText wait={pending} /> : message ? <span className={tone === "bad" ? "text-[var(--weir-bad-ink)]" : tone === "warn" ? "text-[var(--weir-warn-ink)]" : "text-[var(--weir-ink-2)]"}>{message}</span> : c.check && c.check.status !== "passed" ? <span className="text-[var(--weir-warn-ink)]">{c.check.status === "failed" ? "内核配置检查未通过，仍使用上一份有效清单。" : "内核配置检查未知；清单已保存。"}{c.check.detail ? " " + c.check.detail : ""}</span> : null;

  return <InsetGroup
    title="网站分流规则"
    description="按顺序优先匹配；未命中时依次走局域网直连、国内域名/IP 直连、其余走 PROXY。"
    actions={
      <div className="flex flex-wrap items-center gap-2">
        <Button size="sm" variant="outline" disabled={busy} onClick={() => testRow === "all" ? setTestRow(null) : openTest(null)}><Search />测试规则</Button>
        <Button size="sm" disabled={readOnly || busy} onClick={() => { setParams((p)=>{p.set("rule","new");return p;}); setDialog("add"); setAddBypass(false); setParsed(null); setEditingRevision(c.revision); setErrorField(undefined); setMessage(""); }}><Plus />批量添加</Button>
      </div>
    }
  >
    {view.presets.length > 0 && (
      <div className="flex flex-wrap items-center gap-2">
        <span className="text-fine text-[var(--weir-ink-3)]">快速导入：</span>
        {view.presets.map((p) => <Button key={p.key} size="xs" variant="outline" disabled={readOnly || busy} onClick={() => { setSource(p.domains.join("\n")); setDialog("add"); setAddBypass(false); setEditingRevision(c.revision); setParams((q) => { q.set("rule", "new"); return q; }); }}>+{p.label}</Button>)}
      </div>
    )}
    {c.migration && <Notice tone="warn">{c.migration}</Notice>}
    <ConflictNotice error={conflictError} onReload={() => { setConflictError(null); void onSaved(); }} />
    {testRow === "all" && testForm(null)}
    {globalStatus && <div className="text-meta" role="status" aria-live="polite">{globalStatus}</div>}
    <div className="rounded-[var(--weir-radius)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] px-[var(--weir-gap-17)] py-[var(--weir-gap-13)]">
      <div className="mb-[var(--weir-gap-9)] flex flex-wrap items-center justify-between gap-2">
        <span className="text-fine font-medium text-[var(--weir-ink-2)]">分流轨道总览</span>
        <span className="text-fine text-[var(--weir-ink-3)]">
          {lanes.length > 0 ? `启用 ${lanes.length} 条规则 · 点击轨道定位到对应行` : "尚未启用自定义规则"}
        </span>
      </div>
      <LaneMap
        label="网站分流规则走向轨道"
        lanes={lanes}
        empty="当前没有启用的网站分流规则，流量按下方兜底顺序处理。"
        selectedId={selectedLaneId}
        onSelect={handleSelectLane}
      />
    </div>
    {displayedEntries.length === 0 ? (
      <p className="m-0 py-2 text-meta text-[var(--weir-ink-3)]">尚未添加自定义规则，当前全部走内置规则。点右上角「批量添加」可一次粘贴多条域名或 IP 段。</p>
    ) : (
      <SortableList
        label="网站分流规则（按顺序优先匹配）"
        items={displayedEntries}
        getId={(e) => e.id}
        disabled={readOnly || busy}
        onReorder={(next, from, to) => void handleReorder(next, from, to)}
        itemLabel={(e, i) => `第 ${i + 1} 条 ${e.value}`}
        className="gap-0 divide-y divide-[var(--weir-line-soft)]"
        itemClassName="items-start py-3 first:pt-0 last:pb-0"
        renderItem={(e, { index, reorder }) => {
          const rowActive = Object.keys(states).some((key) => key.endsWith(":" + e.id));
          const shownTarget = e.effective_target || e.target;
          return (
            <div data-entry-id={e.id} data-removing={removing === e.id || undefined} data-disabled={!e.enabled || undefined} className={`weir-rule-row stack gap-1.5${e.enabled ? "" : " opacity-60"}`}>
              <div className="flex min-w-0 flex-wrap items-center justify-between gap-2">
                <div className="flex min-w-0 flex-1 basis-48 flex-wrap items-center gap-[var(--weir-space-2)]">
                  <span className="min-w-[var(--weir-gap-25)] shrink-0 text-right font-mono text-fine tabular-nums text-[var(--weir-ink-3)]">#{index + 1}</span>
                  <span className="min-w-0 truncate font-mono text-body" title={e.value}>{e.value}</span>
                  <span className="shrink-0 text-fine text-[var(--weir-ink-3)]">{kinds[e.kind]}</span>
                  {e.target === "direct" && e.bypass && (
                    <Badge variant="soft" tone="info" title="直连且不劫持 DNS / 排除虚拟网卡">彻底绕过</Badge>
                  )}
                  <ShadowBadge entry={e} />
                </div>
                <ActionGroup wrap={false} className="shrink-0" aria-label={e.value + " 的操作"}>
                  <Badge variant="soft" tone={!e.enabled ? "neutral" : shownTarget === "reject" ? "bad" : shownTarget === "direct" ? "neutral" : "info"}>{e.enabled ? targetText(shownTarget) : "已停用"}</Badge>
                  {displayedEntries.length > 1 && reorder}
                  <Button size="icon-sm" variant="ghost" disabled={readOnly || busy} title="编辑或测试" aria-label={"修改 " + e.value} onClick={() => { const norm = { ...e, bypass: Boolean(e.bypass) }; setParams((p)=>{p.set("rule",e.id);return p;}); setDialog(norm); setEditing({ ...norm }); setEditingRevision(c.revision); setTestRow(null); setResult(null); setErrorField(undefined); setMessage(""); }}><Pencil aria-hidden /></Button>
                  <ActionButton size="icon-sm" variant="ghost" disabled={readOnly || busy} state={state("delete:" + e.id)} title="删除" aria-label={"删除 " + e.value} onClick={async () => {
                    if (await confirm({ title: "删除这条清单规则？", description: e.value, confirmText: "删除", tone: "danger" })) await run("delete:" + e.id, root + "/entries/" + encodeURIComponent(e.id), "DELETE", { revision: c.revision }, { save: true, remove: e.id });
                  }}><Trash2 aria-hidden /></ActionButton>
                </ActionGroup>
              </div>
              {(e.warning || e.notice) && <Notice tone="warn">{e.warning || e.notice}</Notice>}
              {rowActive && (pending || message) && (
                <div className="text-fine" role="status">
                  {pending ? <WaitText wait={pending} /> : <span className={tone === "bad" ? "text-[var(--weir-bad-ink)]" : tone === "warn" ? "text-[var(--weir-warn-ink)]" : "text-[var(--weir-ink-3)]"}>{message}{tone === "bad" && " 再点该操作可重试。"}</span>}
                </div>
              )}
              {testRow === e.id && <div className="weir-rule-test">{testForm(e)}</div>}
            </div>
          );
        }}
      />
    )}
    <div
      data-slot="custom-rules-fallback"
      className="flex min-w-0 flex-wrap items-center justify-between gap-2 border-t border-[var(--weir-line-soft)] pt-3 text-meta text-[var(--weir-ink-2)]"
    >
      <div className="flex min-w-0 flex-wrap items-center gap-2">
        <span className="shrink-0 whitespace-nowrap font-mono text-fine text-[var(--weir-ink-3)]">兜底</span>
        <span>局域网 → 国内 → PROXY</span>
      </div>
      <Badge variant="soft" tone="neutral">只读兜底</Badge>
    </div>
    {c.pending && <div className="stack gap-2">
      <Notice tone="bad">上次修改未通过内核检查，当前列表仍是有效版本。失败候选已保留，可以重试。</Notice>
      <Collapsible title="查看未通过的候选清单"><ul className="text-meta">{c.pending.entries.map((e) => <li key={e.id} className="break-all">{e.value} → {targetText(e.target)}{!e.enabled && "（停用）"}</li>)}</ul>{c.pending.source && <pre className="whitespace-pre-wrap break-all text-meta">{c.pending.source}</pre>}</Collapsible>
      <ActionButton variant="outline" state={state("retry")} disabled={busy} onClick={() => void run("retry", root, "PUT", { revision: c.revision, entries: c.pending!.entries, source: c.pending!.source }, { save: true })}>重试上次修改</ActionButton>
    </div>}
    <Dialog open={dialog !== null} onOpenChange={(open) => { if (!open) void closeDialog(); }}>
      <DialogContent size="md"><DialogTitle>{dialog === "add" ? "批量添加分流规则" : "修改分流规则"}</DialogTitle>
        <DialogDescription>{dialog === "add" ? "每行一项，识别后追加到末尾；重复项保留已有走向。" : "保存本条改动时，会检查包含其他规则的完整候选订阅。"}</DialogDescription>
        <Form busy={busy} errors={errorField} onSubmit={async () => {
          const key = dialog === "add" ? "append" : "edit";
          const response = dialog === "add"
            ? await run(key, root + "/append", "POST", { revision: editingRevision, source, target: addTarget, bypass: addTarget === "direct" && addBypass }, { save: true })
            : editing
              ? await run(key, root + "/entries/" + encodeURIComponent(editing.id), "PATCH", {
                  revision: editingRevision,
                  kind: editing.kind,
                  value: editing.value,
                  target: editing.target,
                  enabled: editing.enabled,
                  bypass: editing.target === "direct" && editing.kind !== "domain_keyword" ? Boolean(editing.bypass) : false,
                }, { save: true })
              : null;
          if (response) {
            if (dialog === "add") { setParsed(response.parsed ?? null); setSource(""); setAddBypass(false); }
            await wait(350);
            if (mounted.current) {markSaved();setDialog(null);setEditing(null);setParams((p)=>{p.delete("rule");return p;});}
          } else if (mounted.current) {
            const latest = client.getQueryData<ProxyView>(["proxy", base]);
            if (latest) setEditingRevision(latest.custom.revision);
          }
        }}>
          {dialog === "add" ? <>
            <Field label="本批走向"><TargetSelect value={addTarget} onChange={(v) => { setAddTarget(v); if (v !== "direct") setAddBypass(false); }} targets={targets} disabled={busy} /></Field>
            {addTarget === "direct" && (
              <SwitchField
                placement="end"
                label="彻底绕过代理（公司 VPN / 内网推荐）"
                description="域名跳过 FakeIP 并走本机系统 DNS，IP 段排除出虚拟网卡（TUN）；不支持域名关键词规则。"
                checked={addBypass}
                disabled={busy}
                onCheckedChange={setAddBypass}
              />
            )}
            <Field label="清单" name="source" required hint="域名、网址、IP、IP 段或客户端规则，每行一项。"><Textarea mono rows={7} className="max-h-80" value={source} onChange={(e) => { setSource(e.target.value); setParsed(null); }} /></Field>
            <ActionButton type="button" variant="outline" state={state("parse")} disabled={busy || !source.trim()} onClick={async () => { const response = await run("parse", root + "/parse", "POST", { source }); if (response) { setParsed(response); setPreviewSource(source); } }}>预览识别结果</ActionButton>
            {parsed && previewSource === source && <ParseOutput result={parsed} />}
          </> : editing && <>
            <Field label="类型"><Select value={editing.kind} onValueChange={(kind) => { const nextKind = kind as CustomRuleKind; setEditing({ ...editing, kind: nextKind, bypass: nextKind === "domain_keyword" ? false : editing.bypass }); invalidateTest(); }}><SelectTrigger><SelectValue>{kinds[editing.kind]}</SelectValue></SelectTrigger><SelectContent>{Object.entries(kinds).map(([key, text]) => <SelectItem key={key} value={key}>{text}</SelectItem>)}</SelectContent></Select></Field>
            <Field label="规则" name="value" required><Input value={editing.value} onChange={(e) => { setEditing({ ...editing, value: e.target.value }); invalidateTest(); }} /></Field>
            <Field label="走向"><TargetSelect value={editing.target} onChange={(target) => { setEditing({ ...editing, target, bypass: target === "direct" ? editing.bypass : false }); invalidateTest(); }} targets={targets} disabled={busy} /></Field>
            <SwitchGroup>
              <SwitchField placement="end" label="启用本条规则" checked={editing.enabled} disabled={editing.target === "reject" || busy} onCheckedChange={(on) => { setEditing({ ...editing, enabled: on }); invalidateTest(); }} />
              {editing.target === "direct" && (
                <SwitchField
                  placement="end"
                  label="彻底绕过代理"
                  description={editing.kind === "domain_keyword" ? "域名关键词不支持免 FakeIP 或排除虚拟网卡；请改用完整域名或域名后缀。" : "域名跳过 FakeIP 并走本机系统 DNS，IP 段排除出虚拟网卡（TUN）；适合公司 VPN 与内网。"}
                  checked={editing.kind !== "domain_keyword" && Boolean(editing.bypass)}
                  disabled={busy || editing.kind === "domain_keyword"}
                  onCheckedChange={(on) => { setEditing({ ...editing, bypass: on }); invalidateTest(); }}
                />
              )}
            </SwitchGroup>
            <div><Button type="button" size="sm" variant="outline" disabled={busy} onClick={() => { openTest(editing); setTestRow("draft"); }}><Search />测试本条修改</Button></div>
          </>}
          <DialogFooter error={tone === "bad" && message ? <span className="text-meta">{message}</span> : undefined} status={tone !== "bad" && (pending || message) ? <span className="text-meta">{pending ? <WaitText wait={pending} /> : message}</span> : undefined}>
            <Button type="button" variant="ghost" disabled={busy} onClick={() => void closeDialog()}>取消</Button>
            <ActionButton type="submit" disabled={busy || (dialog === "add" ? !source.trim() : !editing?.value.trim())} state={state(dialog === "add" ? "append" : "edit")} busyText="正在检查并保存…">{dialog === "add" ? "添加到清单" : "保存本条"}</ActionButton>
          </DialogFooter>
        </Form>
        {dialog !== "add" && editing && testRow === "draft" && testForm(editing, true)}
      </DialogContent>
    </Dialog>
    {parsed && dialog === null && <ParseOutput result={parsed} />}
  </InsetGroup>;
}

function ShadowBadge({ entry }: { entry: CustomEntry }) {
  if (entry.shadow_status === "redundant") {
    const ref = entry.shadowed_by_line
      ? `同第 ${entry.shadowed_by_line} 条${entry.shadowed_by_value ? `「${entry.shadowed_by_value}」` : ""}`
      : "与前序规则重复";
    return (
      <Badge variant="soft" tone="warn" title="本条规则与前序规则走向相同且已被包含">
        冗余（{ref}）
      </Badge>
    );
  }
  if (entry.shadow_status === "shadowed") {
    const ref = entry.shadowed_by_line
      ? `第 ${entry.shadowed_by_line} 条${entry.shadowed_by_value ? `「${entry.shadowed_by_value}」` : ""}`
      : "前序规则";
    return (
      <Badge variant="soft" tone="warn" title={`本条规则已被${ref}覆盖，按顺序不会命中`}>
        被{ref}覆盖
      </Badge>
    );
  }
  if (entry.shadow_status === "unknown") {
    return (
      <Badge variant="soft" tone="neutral" title="无法判断本条规则的遮蔽关系">
        遮蔽未知
      </Badge>
    );
  }
  return null;
}

function ParseOutput({ result: r }: { result: CustomResult }) {
  return <div className="stack gap-1 text-meta" role="status"><p>识别 {r.rules.length} 条，跳过重复 {r.reduced} 条，未识别 {r.unused.length} 行。</p>{r.warnings.map((w) => <p key={w} className="text-[var(--weir-warn-ink)]">{w}</p>)}{r.unused.length > 0 && <Collapsible title="查看未识别的行"><ul>{r.unused.map((u) => <li key={u.line} className="break-all">第 {u.line} 行：{u.text} — {u.reason}</li>)}</ul></Collapsible>}</div>;
}

function TestOutput({ result: r }: { result: TestResult }) {
  const m = r.match;
  const policy = m.policy === "DIRECT" ? (m.bypass ? "直连（彻底绕过代理：免 FakeIP / 排除 TUN）" : "直连") : m.policy === "REJECT" ? "拒绝" : `走「${m.policy}」`;
  return <div className="stack gap-1 text-meta" role="status">
    {r.entry_id && <p>本条{r.entry_matches ? "匹配" : "不匹配"}{r.entry_enabled === false ? "，但已停用" : ""}{r.entry_matches && r.entry_enabled && m.entry_id !== r.entry_id ? "，实际由更靠前的规则处理" : ""}。</p>}
    <p className="break-all"><strong>{r.target}</strong>：{policy}</p>
    <p className="break-all">最终命中「{m.label}」{m.value && <>，{m.kind === "rule_set" ? "匹配后缀" : "规则"} <code>{m.value}</code></>}</p>
    {!!m.maybe?.length && <p className="text-[var(--weir-ink-3)]">客户端解析后可能先命中：{m.maybe.map((v) => v.label + "（" + (matchKinds[v.kind] ?? v.kind) + "）").join("、")}</p>}
  </div>;
}
