// 通用确认窗：dsh（窗口里的对话或后台分析）提交、系统试运行通过的草稿，在任何页面都由 Weir 自己弹出。
// 内容从 Weir 接口读取，不接收 dsh 页面发来的任何消息；按参数说明生成字段：中文名与单位、引用显示名称、改前 / 改后。
// R1-26：交互起草（origin 为 admin_chat / console）立即弹出确认且不展示 Laya 判断/复判区块；
// 后台事件/分析起草（security_event / ops_analysis / laya_remediation）先挂到通知/横幅不打断表单输入。
import { useEffect, useRef, useState } from "react";
import { useQueryClient, type QueryClient } from "@tanstack/react-query";
import { useLiveRefetch, useQuery } from "../lib/query";
import {
  Badge,
  Button,
  CopyButton,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogTitle,
  DraftRecheck,
  FlowBoard,
  InlineMorph,
  Input,
  Notice,
  PasswordInput,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  StatusLamp,
  Steps,
  Switch,
  useToast,
} from "@weir/ui";
import { api, clause, type ApiOptions } from "../api";
import { nodeStatus, type Gate, type NodeItem } from "../lib/core";
import { ObjectLink } from "./object-link";
import { useFormAction } from "../lib/action";
import { DiffView } from "./diff";
import { field, useConsoleContext } from "../lib/console-context";
import { useLive } from "../lib/live";
import { WaitText } from "./wait";
import {
  AI_DRAFTS_QUERY_KEY,
  unreadableDraftsText,
  useDrafts,
  type Draft,
  type DraftOrigin,
  type DraftStep as Step,
  type DraftStepField as StepField,
  type DraftsQueryResult,
} from "../lib/drafts";
import {
  canViewDraftConversation,
  mergeSnoozedDraftIds,
  parseSnoozedDraftIds,
  pickAutoOpenDraft,
  pruneSnoozedDraftIds,
  resolveDraftImpactCards,
} from "../features/observability/observe-helpers";

export {
  AI_DRAFTS_QUERY_KEY,
  useDrafts,
  type Draft,
  type DraftOrigin,
  type DraftsQueryResult,
};

export function resolveDraftOrigin(d?: DraftOrigin | Pick<Draft, "origin"> | null): DraftOrigin {
  if (typeof d === "string") return d;
  return d?.origin ?? "admin_chat";
}

// 后台起草来源（含 ops_analysis、auto_optimize）不打断表单自动弹出。
export function isInteractiveDraftOrigin(origin: DraftOrigin): boolean {
  return origin === "admin_chat" || origin === "console";
}

export function draftOriginLabel(d?: DraftOrigin | Pick<Draft, "origin"> | null): string {
  switch (resolveDraftOrigin(d)) {
    case "admin_chat":
      return "dsh 对话";
    case "console":
      return "控制台操作";
    case "security_event":
      return "安全事件";
    case "ops_analysis":
      return "后台分析";
    case "laya_remediation":
      return "Laya 自愈";
    case "auto_optimize":
      return "自动优化";
  }
}

export function confidenceText(d?: Draft | null) {
  return d?.confidence ? `${Math.round(d.confidence * 100)}%` : null;
}
type Edits = Record<string, Record<string, unknown>>;

const editable = (f: StepField) => !f.secret && ["string", "int", "gb", "days", "bool", "enum"].includes(f.kind) && f.key !== "email";
// FieldInput：按参数说明生成可编辑控件；引用、对象类只显示名称，不可直接改。
// 机密参数（订阅地址、代理密码、节点链接）不经过 dsh，总是由管理员在这里直接填，值不回显。
function FieldInput({ f, value, onChange }: { f: StepField; value: unknown; onChange: (v: unknown) => void }) {
  const label = f.label + (f.unit ? `（${f.unit}）` : "");
  if (f.secret) {
    return (
      <PasswordInput
        aria-label={label}
        autoComplete="off"
        placeholder={f.display === "不改" ? "不填则不改" : f.required ? "必填：不填不能确认" : "可不填"}
        value={String(value ?? "")}
        onChange={(e) => onChange(e.target.value === "" ? undefined : e.target.value)}
      />
    );
  }
  switch (f.kind) {
    case "bool":
      return <Switch aria-label={label} checked={value === true} onCheckedChange={onChange} />;
    case "enum":
      return (
        <Select value={String(value ?? "")} onValueChange={onChange}>
          <SelectTrigger aria-label={label}>
            <SelectValue>{f.options?.find(([o]) => o === value)?.[1] ?? String(value ?? "")}</SelectValue>
          </SelectTrigger>
          <SelectContent>
            {(f.options ?? []).map(([o, t]) => (
              <SelectItem key={o} value={o}>
                {t}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      );
    case "int":
    case "gb":
    case "days":
      return (
        <Input
          aria-label={label}
          inputMode="decimal"
          value={value === undefined || value === null ? "" : String(value)}
          onChange={(e) => onChange(e.target.value === "" ? undefined : Number(e.target.value))}
        />
      );
    default:
      return <Input aria-label={label} value={String(value ?? "")} onChange={(e) => onChange(e.target.value)} />;
  }
}

// StepCard：一步草稿。修改类显示改前 → 改后；管理员改过的字段标「已改」。
function StepCard({
  step,
  index,
  total,
  edits,
  setEdit,
}: {
  step: Step;
  index: number;
  total: number;
  edits: Record<string, unknown>;
  setEdit: (key: string, v: unknown) => void;
}) {
  const [editing, setEditing] = useState(false);
  const danger = step.risk === "danger";
  return (
    <section
      className={"stack rounded-[var(--weir-radius)] border p-3 " + (danger ? "border-[var(--weir-bad)]" : "border-[var(--weir-line)]")}
      aria-label={step.title}
    >
      <div className="flex flex-wrap items-center gap-2">
        {total > 1 && (
          <Badge variant="soft" tone="neutral">
            第 {index + 1} / {total} 步
          </Badge>
        )}
        <strong className="text-body">{step.title}</strong>
        {danger && (
          <Badge variant="soft" tone="bad">
            危险操作
          </Badge>
        )}
        {step.fields.some(editable) && (
          <Button className="ml-auto" size="xs" variant="ghost" aria-expanded={editing} onClick={() => setEditing((v) => !v)}>
            {editing ? "收起修改" : "修改字段"}
          </Button>
        )}
      </div>
      {step.fields.length > 0 && (
        <dl className="grid grid-cols-[minmax(7rem,auto)_1fr] gap-x-3 gap-y-1.5 text-body">
          {step.fields.map((f) => {
            const edited = f.key in edits;
            return (
              <div key={f.key} className="contents">
                <dt className="text-[var(--weir-ink-3)]">
                  {f.label}
                  {f.unit ? `（${f.unit}）` : ""}
                </dt>
                <dd className="min-w-0 break-words">
                  {f.secret ? (
                    <FieldInput f={f} value={edits[f.key]} onChange={(v) => setEdit(f.key, v)} />
                  ) : editing && editable(f) ? (
                    <FieldInput f={f} value={edited ? edits[f.key] : f.value} onChange={(v) => setEdit(f.key, v)} />
                  ) : f.before !== undefined && f.changed ? (
                    <span>
                      <span className="text-[var(--weir-ink-3)] line-through">{f.before}</span> →{" "}
                      <strong>{edited ? String(edits[f.key]) : f.display}</strong>
                    </span>
                  ) : (
                    <span>{edited ? String(edits[f.key]) : f.display}</span>
                  )}
                  {edited && !f.secret && (
                    <Badge className="ml-2" variant="soft" tone="warn">
                      已改
                    </Badge>
                  )}
                </dd>
              </div>
            );
          })}
        </dl>
      )}
      {step.result && typeof step.result.latency_ms === "number" && (
        <Notice tone="ok">
          实测通过（{step.result.stage ?? "连接"}，{step.result.latency_ms} ms）。
        </Notice>
      )}
      {step.diff && <DiffView lines={step.diff} />}
      {(step.preview ?? []).length > 0 && (
        <ul className="m-0 list-disc space-y-0.5 pl-5 text-body text-[var(--weir-ink-2)]">
          {step.preview!.map((p) => (
            <li key={p}>{p}</li>
          ))}
        </ul>
      )}
    </section>
  );
}

// DraftsUnreadableNotice：列表中有部分草稿读取失败时提示管理员，避免把缺失当成「没有草稿」。
export function DraftsUnreadableNotice({ count, className }: { count: number; className?: string }) {
  const text = unreadableDraftsText(count);
  if (!text) return null;
  return (
    <Notice tone="warn" className={className}>
      {text}
    </Notice>
  );
}

// 点「稍后」收起的草稿或后台分析草稿由铃铛、洞察横幅与 dsh 窗口打开。
const reopenEvent = "weir:drafts-reopen";
export function reopenDrafts(draftId?: string | unknown) {
  const id = typeof draftId === "string" ? draftId : undefined;
  window.dispatchEvent(new CustomEvent<{ id?: string }>(reopenEvent, { detail: { id } }));
}

// DraftsPending：铃铛里的待确认草稿列表；后台分析/事件草稿非侵入地挂在这里等待人工查看。
export function DraftsPending({ onOpen }: { onOpen: () => void }) {
  const q = useDrafts();
  const list = q.data?.drafts ?? [];
  const unreadableCount = q.data?.unreadableCount ?? 0;
  if (list.length === 0 && unreadableCount === 0) return null;
  const interactiveCount = list.filter((d) => isInteractiveDraftOrigin(resolveDraftOrigin(d))).length;
  const backgroundCount = list.length - interactiveCount;
  const sourceSummary = [
    interactiveCount > 0 ? `交互起草 ${interactiveCount} 份` : "",
    backgroundCount > 0 ? `后台分析 ${backgroundCount} 份` : "",
  ]
    .filter(Boolean)
    .join(" · ");
  return (
    <div className="stack border-b border-[var(--weir-line)] px-3 py-2">
      <DraftsUnreadableNotice count={unreadableCount} />
      {list.length > 0 && (
        <>
          <div className="flex items-start gap-2">
            <Badge variant="soft" tone="warn">
              待确认
            </Badge>
            <strong className="text-body">有 {list.length} 份 AI 草稿等你确认</strong>
          </div>
          <small className="text-[var(--weir-ink-3)]">
            {sourceSummary} · {minutesLeft(list[0])}
          </small>
          <ul className="m-0 list-none space-y-1.5 p-0">
            {list.slice(0, 3).map((d) => (
              <li key={d.id} className="flex items-center justify-between gap-2 text-meta">
                <span className="min-w-0 flex-1 truncate text-[var(--weir-ink-2)]">
                  <Badge variant="soft" tone="neutral" className="mr-1.5">
                    {draftOriginLabel(d)}
                  </Badge>
                  {d.steps?.[0]?.title || d.explain || "确认草稿"}
                </span>
                <Button
                  size="xs"
                  variant="outline"
                  onClick={() => {
                    reopenDrafts(d.id);
                    onOpen();
                  }}
                >
                  查看
                </Button>
              </li>
            ))}
          </ul>
          {list.length > 3 && (
            <div>
              <Button
                size="xs"
                onClick={() => {
                  reopenDrafts();
                  onOpen();
                }}
              >
                查看全部 {list.length} 份
              </Button>
            </div>
          )}
        </>
      )}
    </div>
  );
}

function minutesLeft(d: Draft) {
  const left = Math.ceil((new Date(d.created_at).getTime() + 3600_000 - Date.now()) / 60000);
  return left > 0 ? `还有 ${left} 分钟作废` : "即将作废";
}

interface Outcome {
  nodes: number[];
  gates: number[];
  outputs: { step: string; email?: string; password?: string }[];
}

// DraftOutcome：「确认」只代表配置写入了。窗口留着，显示 VPS 与节点实际跑起来没有；最多等 90 秒，超时如实说。
function DraftOutcome({ outcome, close }: { outcome: Outcome; close: () => void }) {
  const secrets = outcome.outputs.filter((o) => o.password);
  const [expired, setExpired] = useState(false);
  useEffect(() => {
    const t = window.setTimeout(() => setExpired(true), 90000);
    return () => window.clearTimeout(t);
  }, []);
  const watching = outcome.nodes.length > 0 || outcome.gates.length > 0;
  const settled = (nodes?: NodeItem[], gates?: Gate[]) => {
    const related = (gates ?? []).filter(
      (g) => outcome.gates.includes(g.id) || (nodes ?? []).some((n) => outcome.nodes.includes(n.id) && n.gate_id === g.id),
    );
    if (related.some((g) => g.state === "pending")) return false;
    return (nodes ?? [])
      .filter((n) => outcome.nodes.includes(n.id))
      .every((n) => n.readiness?.state === "ready" || n.readiness?.state === "credentials");
  };
  const [settledNow, setSettledNow] = useState(false);
  const poll = useLiveRefetch(expired || settledNow ? false : 2000, 30_000);
  const nodes = useQuery({
    queryKey: ["nodes"],
    enabled: watching,
    queryFn: async () => (await api("/admin/nodes")).items as NodeItem[],
    refetchInterval: poll,
  });
  const gates = useQuery({
    queryKey: ["gates"],
    enabled: watching,
    queryFn: async () => (await api("/admin/gates")).items as Gate[],
    refetchInterval: poll,
  });
  const done = !!nodes.data && !!gates.data && settled(nodes.data, gates.data);
  useEffect(() => setSettledNow(done), [done]);
  const shownNodes = (nodes.data ?? []).filter((n) => outcome.nodes.includes(n.id));
  const shownGates = (gates.data ?? []).filter(
    (g) => outcome.gates.includes(g.id) || shownNodes.some((n) => n.gate_id === g.id),
  );
  return (
    <Dialog open onOpenChange={(o) => !o && close()}>
      <DialogContent size="md" layer="top">
        <DialogTitle>草稿已写入</DialogTitle>
        <DialogDescription>
          {watching ? "下面是 VPS 与节点实际的运行情况，dsh 下一轮也能读到。" : "改动已保存。"}
        </DialogDescription>
        <div className="stack">
          {shownGates.map((g) => (
            <div key={g.id} className="flex flex-wrap items-center gap-2 text-body">
              <StatusLamp tone={!g.online || g.state === "failed" ? "bad" : g.state === "pending" ? "info" : "ok"} />
              <ObjectLink to={{ type: "gate", id: g.id, name: g.name }} />
              <span className="text-[var(--weir-ink-2)]">
                {!g.online
                  ? "VPS 离线"
                  : g.state === "failed"
                    ? "配置应用失败：" + g.last_error
                    : g.state === "pending"
                      ? "配置正在下发"
                      : "配置已生效"}
              </span>
            </div>
          ))}
          {shownNodes.map((n) => {
            const g = (gates.data ?? []).find((x) => x.id === n.gate_id);
            const [label, tone, why] = nodeStatus(n, g);
            return (
              <div key={n.id} className="flex flex-wrap items-center gap-2 text-body">
                <StatusLamp tone={tone} />
                <ObjectLink to={{ type: "node", id: n.id, name: n.name }} />
                <span className="text-[var(--weir-ink-2)]">{label}</span>
                <small className="w-full text-[var(--weir-ink-3)]">{why}</small>
              </div>
            );
          })}
          {watching && !done && (
            <small className="text-[var(--weir-ink-3)]">
              {expired ? "等了 90 秒还没有结果：可以打开上面的详情，或让 dsh 查内核诊断。" : "正在等 VPS 回报…"}
            </small>
          )}
          {secrets.length > 0 && (
            <div className="stack">
              <strong className="text-body">新用户的初始密码</strong>
              <small className="text-[var(--weir-ink-3)]">只显示这一次，请现在交给用户；dsh 看不到这些密码。</small>
              <ul className="stack">
                {secrets.map((o) => (
                  <li key={o.email} className="flex flex-wrap items-center gap-2 text-body">
                    <strong>{o.email}</strong>
                    <code>{o.password}</code>
                    <CopyButton value={o.password ?? ""}>复制</CopyButton>
                  </li>
                ))}
              </ul>
            </div>
          )}
        </div>
        <DialogFooter>
          <Button onClick={close}>完成</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

// DraftReadFailure：读不到待确认的草稿时在顶部说明原因并给「重新加载」——dsh 说已经提交，这边不能什么也不显示。
export function DraftReadFailure() {
  const q = useDrafts();
  if (!q.isError || q.data) return null;
  return (
    <div className="origin-banner">
      <Notice tone="bad" role="alert">
        <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
          <span className="min-w-0 flex-1">
            读取 dsh 提交的待确认草稿失败：{clause(q.error)}。dsh 提交的草稿要在这里确认才会生效。
          </span>
          <Button size="sm" variant="outline" disabled={q.isFetching} busy={q.isFetching} busyText="正在读取…" onClick={() => void q.refetch()}>
            重新加载
          </Button>
        </div>
      </Notice>
    </div>
  );
}

const DRAFT_SNOOZE_KEY = "weir-draft-snoozed-ids";

export function resetDraftSnooze() {
  try {
    window.sessionStorage.removeItem(DRAFT_SNOOZE_KEY);
  } catch {
    // 浏览器禁用 sessionStorage 时忽略
  }
}

function readSnoozedDraftIds(): string[] {
  try {
    return parseSnoozedDraftIds(window.sessionStorage.getItem(DRAFT_SNOOZE_KEY));
  } catch {
    return [];
  }
}

function writeSnoozedDraftIds(ids: string[]) {
  try {
    if (ids.length === 0) window.sessionStorage.removeItem(DRAFT_SNOOZE_KEY);
    else window.sessionStorage.setItem(DRAFT_SNOOZE_KEY, JSON.stringify(ids));
  } catch {
    // 浏览器禁用 sessionStorage 时仅在当前内存会话内生效。
  }
}

export function DraftConfirm() {
  const q = useDrafts();
  const [snoozed, setSnoozed] = useState<string[]>(() => readSnoozedDraftIds());
  const [selected, setSelected] = useState<Draft | null>(null);
  const [manualOpen, setManualOpen] = useState<{ active: boolean; targetId?: string }>({ active: false });

  useEffect(() => {
    const reopen = (event: Event) => {
      const targetId = (event as CustomEvent<{ id?: string }>).detail?.id;
      setManualOpen({ active: true, targetId });
    };
    window.addEventListener(reopenEvent, reopen);
    return () => window.removeEventListener(reopenEvent, reopen);
  }, []);

  useEffect(() => {
    if (!q.data) return;
    const activeIds = q.data.drafts.map((d) => d.id);
    setSnoozed((prev) => {
      const next = pruneSnoozedDraftIds(prev, activeIds);
      if (next.length !== prev.length) {
        writeSnoozedDraftIds(next);
        return next;
      }
      return prev;
    });
  }, [q.data]);

  useEffect(() => {
    // 列表推送可以重排，已经打开的确认对象必须保持到管理员处理完毕。
    if (selected) return;
    const list = q.data?.drafts ?? [];
    if (manualOpen.active) {
      const next =
        (manualOpen.targetId ? list.find((d) => d.id === manualOpen.targetId) : undefined) ??
        list[0] ??
        null;
      if (next) setSelected(next);
      else setManualOpen({ active: false });
      return;
    }
    // R1-26：仅管理员对话/控制台交互起草（admin_chat / console）自动弹出一次；
    // 「稍后」会收起整个队列并记录到 sessionStorage，本次会话内仅新到达的交互草稿才会再自动提示。
    const interactiveDraft = pickAutoOpenDraft(list, snoozed, (d) => isInteractiveDraftOrigin(resolveDraftOrigin(d)));
    if (interactiveDraft) setSelected(interactiveDraft);
  }, [q.data, snoozed, selected, manualOpen]);

  if (!selected) return null;
  const list = q.data?.drafts ?? [];
  const unreadableCount = q.data?.unreadableCount ?? 0;
  return (
    <DraftDecision
      key={selected.id}
      draft={selected}
      pending={list.length}
      unreadableCount={unreadableCount}
      close={(snoozeQueue) => {
        if (snoozeQueue) {
          const allIds = list.map((d) => d.id);
          const next = mergeSnoozedDraftIds(snoozed, [selected.id, ...allIds]);
          writeSnoozedDraftIds(next);
          setSnoozed(next);
        }
        setManualOpen({ active: false });
        setSelected(null);
      }}
    />
  );
}

export type DraftDecisionResult = {
  outputs?: Outcome["outputs"];
  node_ids?: number[];
  gate_ids?: number[];
};

// 统一的草稿执行/驳回函数：供 DraftConfirm 与运行观测 DraftCard 复用，确保执行后全局刷新关联缓存。
export async function decideDraft(
  client: QueryClient,
  draftId: string,
  apply: boolean,
  edits: Edits = {},
  track?: string | ApiOptions,
): Promise<DraftDecisionResult | null> {
  let result: DraftDecisionResult | null = null;
  if (apply) {
    result = (await api(`/admin/ai/drafts/${draftId}/apply`, "POST", { edits }, track)) as DraftDecisionResult;
  } else {
    await api(`/admin/ai/drafts/${draftId}`, "DELETE");
  }
  await client.invalidateQueries();
  return result;
}

function DraftDecision({
  draft: d,
  pending,
  unreadableCount,
  close,
}: {
  draft: Draft;
  pending: number;
  unreadableCount: number;
  close: (snoozeQueue: boolean) => void;
}) {
  const toast = useToast();
  const client = useQueryClient();
  const [edits, setEdits] = useState<Edits>({});
  const [outcome, setOutcome] = useState<Outcome | null>(null);
  const target = useRef<{ apply: boolean } | null>(null);
  const decision = useFormAction(
    async (track) => {
      const { apply } = target.current!;
      const r = await decideDraft(client, d.id, apply, edits, track);
      if (apply && r) {
        setOutcome({ nodes: r.node_ids ?? [], gates: r.gate_ids ?? [], outputs: r.outputs ?? [] });
      } else {
        toast("已放弃草稿", { tone: "info" });
      }
      setEdits({});
    },
    {
      onSuccess: () => {
        if (!target.current?.apply) close(false);
      },
      wait: () => {
        const t = target.current;
        const n = d.steps?.length ?? 0;
        return t?.apply ? { label: n > 1 ? `正在按顺序执行 ${n} 步` : "正在执行" } : { label: "正在放弃草稿" };
      },
    },
  );
  // 页面感知：正在确认哪份草稿、改过哪些字段（在提前返回之前声明，hook 次数不变）
  useConsoleContext(
    !outcome
      ? {
          dialog: { title: "确认 dsh 草稿", step: `${d.steps?.length ?? 0} 步` },
          form: [
            field("draft", "草稿", d.id),
            field("edited", "管理员改过的字段", Object.values(edits).reduce((n, e) => n + Object.keys(e).length, 0) + " 个"),
          ],
        }
      : null,
  );
  if (outcome) return <DraftOutcome outcome={outcome} close={() => close(false)} />;
  const busy = decision.busy;
  function decide(apply: boolean) {
    if (target.current) return;
    target.current = { apply };
    void decision.submit().finally(() => {
      target.current = null;
    });
  }
  const steps = d.steps ?? [];
  const origin = resolveDraftOrigin(d);
  const showLayaStages = !isInteractiveDraftOrigin(origin);
  const isDanger = Boolean(d.danger) || steps.some((st) => st.risk === "danger");
  const impactCards = resolveDraftImpactCards(d.impact);
  const canOpenChat = canViewDraftConversation(d);
  const setEdit = (i: number) => (key: string, v: unknown) =>
    setEdits((e) => ({ ...e, [i]: { ...(e[i] ?? {}), [key]: v } }));
  return (
    <Dialog open onOpenChange={(o) => !o && !busy && close(true)}>
      <DialogContent size="lg" layer="top">
        <DialogTitle className="flex flex-wrap items-center gap-2">
          {steps.length > 1 ? `确认 dsh 草稿 · ${steps.length} 步` : `确认 dsh 草稿 · ${steps[0]?.title ?? ""}`}
          <Badge variant="soft" tone="neutral">
            {draftOriginLabel(d)}
          </Badge>
          {d.auto_run_id && (
            <Badge variant="soft" tone="info">
              自优化起草
            </Badge>
          )}
          {pending > 1 && (
            <Badge variant="soft" tone="warn">
              还有 <InlineMorph value={pending - 1} /> 份待确认
            </Badge>
          )}
        </DialogTitle>
        <DialogDescription>
          确认之前不会生效；多步草稿按顺序执行，任一步失败，能撤回的全部撤回。要你填写的内容在确认时会真连一次，不通就不生效。
          <span className="whitespace-nowrap">
            {minutesLeft(d)} · 编号 <code>{d.id.slice(0, 8)}</code>
          </span>
        </DialogDescription>
        {/* 弹窗正文自己会滚动，这里不另设内层滚动区 */}
        <div className="stack">
          <DraftsUnreadableNotice count={unreadableCount} />
          {showLayaStages ? (
            <>
              <FlowBoard
                label="草稿确认步骤"
                steps={[
                  { label: "Laya 判断", value: confidenceText(d) ?? "未知", status: d.confidence ? "complete" : "unknown" },
                  { label: "dsh 起草", value: "已起草", status: "complete" },
                  { label: "你确认", value: "待确认", status: "current" },
                  { label: "Laya 复判", value: "尚未复判", caption: "确认后才会复判", status: "upcoming" },
                  { label: "执行与复测", value: "尚未执行", status: "upcoming" },
                ]}
              />
              <DraftRecheck blocked={decision.error.includes("回退") || decision.error.includes("复测")} detail={decision.error} />
            </>
          ) : (
            <FlowBoard
              label="草稿确认步骤"
              steps={[
                { label: draftOriginLabel(d), value: "已起草", status: "complete" },
                { label: "你确认", value: "待确认", status: "current" },
                { label: "执行与复测", value: "尚未执行", status: "upcoming" },
              ]}
            />
          )}
          {d.explain && (
            <div className="stack">
              <small className="text-[var(--weir-ink-3)]">dsh 的说明</small>
              <p className="whitespace-pre-wrap break-words text-body">{d.explain}</p>
            </div>
          )}
          <div className="grid grid-cols-1 gap-[var(--weir-gap-13)] sm:grid-cols-3" aria-label="草稿影响摘要">
            {impactCards.map((card) => (
              <div
                key={card.key}
                className="rounded-[var(--weir-radius-card)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] px-[var(--weir-gap-17)] py-[var(--weir-gap-13)]"
              >
                <div className="text-fine text-[var(--weir-ink-3)]">{card.label}</div>
                <div
                  className={
                    "mt-[var(--weir-gap-3)] text-meta font-semibold " +
                    (card.tone === "warn"
                      ? "text-[var(--weir-warn-ink)]"
                      : card.tone === "ok"
                        ? "text-[var(--weir-ok-ink)]"
                        : "text-[var(--weir-ink)]")
                  }
                >
                  {card.value}
                </div>
              </div>
            ))}
          </div>
          {steps.map((st, i) => (
            <StepCard key={i} step={st} index={i} total={steps.length} edits={edits[i] ?? {}} setEdit={setEdit(i)} />
          ))}
          {isDanger && <Notice tone="bad">这份草稿里有不能撤回的危险操作，请核对后再确认。</Notice>}
        </div>
        <DialogFooter error={decision.error} status={decision.wait && <WaitText wait={decision.wait} />}>
          {canOpenChat && (
            <Button
              type="button"
              variant="ghost"
              disabled={busy}
              onClick={() => {
                window.dispatchEvent(
                  new CustomEvent("weir:dsh-open", {
                    detail: {
                      notice: `已关联草稿 #${d.id.slice(0, 8)}（${steps[0]?.title ?? "确认草稿"}），请在对话历史中核对上下文。`,
                    },
                  }),
                );
              }}
            >
              查看对话
            </Button>
          )}
          <Button type="button" variant="ghost" disabled={busy} onClick={() => close(true)}>
            稍后
          </Button>
          <Button type="button" variant="outline" disabled={busy} onClick={() => decide(false)}>
            放弃
          </Button>
          <Button
            type="button"
            variant={isDanger ? "destructive" : "default"}
            disabled={busy}
            busy={busy}
            busyText="正在执行…"
            className={isDanger ? "max-sm:w-full" : undefined}
            onClick={() => decide(true)}
          >
            {isDanger ? "确认执行高危草稿" : "确认执行"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
