import { useRef, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Pencil, Plus, Trash2 } from "lucide-react";
import { ActionGroup, Badge, Button, CheckboxField, ChoiceCard, Collapsible, Dialog, DialogContent, DialogTitle, DialogDescription, DialogFooter, Field, Form, FormGrid, Input, InsetGroup, InsetRow, InsetRows, Notice, Radio, RadioGroup, SortableList, Switch, useConfirm } from "@weir/ui";
import { api, ApiError } from "../api";
import { useFormAction, useRowAction } from "../lib/action";
import { field, useConsoleContext } from "../lib/console-context";
import { discardChangesConfirm, useUnsavedChanges } from "../lib/dirty";
import { objectHref } from "../lib/objects";
import { exitTitle } from "../lib/exits";
import { formatGroupGateTitle, formatOmittedLineMeta, formatProxyLineMeta, formatProxyMemberLabel } from "../lib/member-display";
import { proxyURL } from "../lib/proxy-targets";
import { useQuery } from "../lib/query";
import { SCENARIO_AI_GROUP_NAME, isSelectorGroup } from "../lib/scenario";
import type { ExitItem, ExitList, ProxyGroup, ProxyGroupView, ProxyView } from "../lib/core";
import { dataObject, ObjectLink, useDialogParam, useStringDialogParam } from "./object-link";
import { State } from "./feedback";

const ways = { "url-test": "自动测速", fallback: "主备容灾", select: "手动切换" };
const wayHints: Record<ProxyGroup["kind"], string> = {
  "url-test": "客户端自动选延迟最低节点",
  fallback: "按顺序优先首节点，故障才切换",
  select: "在客户端面板里手动点选",
};
const quickNames = [SCENARIO_AI_GROUP_NAME, "流媒体", "主力节点", "备用线路"];
const gateText = { online: "在线", offline: "离线", unknown: "未知" };
const healthText = { ok: "可用", down: "不可用", unknown: "未知" };

/** 按管理员 gate_id 或普通用户匿名 entry_group 生成线路分桶键。 */
export function proxyLineBucketKey(line: { gate_id?: number | null; entry_group?: string | null }): string {
  return line.gate_id != null ? `gate:${line.gate_id}` : (line.entry_group?.trim() || "default");
}

export function ProxyGroups({ base, view, onUpdated, admin, readOnly = false }: { base: string; view: ProxyView; onUpdated: (view: ProxyView) => void; admin: boolean; readOnly?: boolean }) {
  const edit = useDialogParam("proxy_group", view.groups.map((g) => g.group), true);
  const create = useStringDialogParam("new_group");
  const confirm = useConfirm();
  const client = useQueryClient();
  const action = useRowAction<string>();
  const root = view.layout.find((g) => g.ref === "proxy");
  const autoGroup = view.layout.find((g) => g.ref === "auto");
  const hidden = new Set(view.policy.hidden_lines ?? []);
  const top = new Set(root?.member_refs ?? []);
  const hasSelectorGroup = view.groups.some((g) => isSelectorGroup(g.group));
  const exitsQuery = useQuery({
    queryKey: ["exits", true, undefined],
    enabled: admin && hasSelectorGroup,
    queryFn: () => api("/admin/exits") as Promise<ExitList>,
  });
  const exitById = new Map<number, ExitItem>(
    (exitsQuery.data?.items ?? []).map((item) => [item.id, item]),
  );
  const grouped = new Set(
    view.groups.flatMap((g) =>
      isSelectorGroup(g.group)
        ? (g.members ?? []).map((m) => m.ref)
        : (g.group.members ?? []),
    ),
  );
  const omitted = view.lines.filter((l) => !top.has(l.ref) && !grouped.has(l.ref));
  const emptyGroups = view.groups.filter((g) => !g.valid_members);
  const byRef = new Map(view.lines.map((line) => [line.ref, line]));
  const apply = async (request: Promise<ProxyView>) => {
    try {
      const updated = await request;
      onUpdated(updated);
      return updated;
    } catch (error) {
      if (error instanceof ApiError && error.code === "proxy_revision_conflict") void client.invalidateQueries({ queryKey: ["proxy", base] });
      throw error;
    }
  };
  const toggle = (ref: string, on: boolean) => action.run(ref, () => apply(api(proxyURL(base), "PUT", { ...view.policy, hidden_lines: on ? [...hidden].filter((x) => x !== ref) : [...hidden, ref] }) as Promise<ProxyView>));
  useConsoleContext({ list: { total: root?.members?.length ?? 0, items: view.groups.map(({ group: g }) => ({ type: "proxy_group", key: `${view.user_id}:${g.id}`, name: g.name, owner: view.user_id })) } });
  const groupActions = (item: ProxyGroupView) => {
    const g = item.group;
    const dynamic = isSelectorGroup(g);
    const usedNote = item.used_by.length > 0 ? ` 指向它的 ${item.used_by.length} 条清单规则将自动停用，需重新选择走向。` : "";
    return <ActionGroup wrap={false}>
      <Button size="sm" variant="outline" aria-label={`编辑${g.name}`} disabled={readOnly} onClick={() => edit.open(g)}><Pencil />{dynamic ? "编辑设置" : "配置成员"}</Button>
      <Button size="icon-sm" variant="ghost" aria-label={`删除${g.name}`} disabled={readOnly || action.isBusy()} busy={action.isBusy(`group:${g.id}`)} onClick={async () => {
        if (await confirm({ title: `删除分组「${g.name}」？`, description: "组内节点恢复各自原有的单独显示状态。" + usedNote, confirmText: "删除", tone: "danger" })) await action.run(`group:${g.id}`, () => apply(api(proxyURL(base, "/groups/" + g.id), "DELETE", { revision: view.policy.revision }) as Promise<ProxyView>));
      }}><Trash2 /></Button>
    </ActionGroup>;
  };
  return <>
    <div className="stack">
      <InsetGroup title="客户端 PROXY 选项" description="决定客户端主代理组里出现哪些分组与单节点。" actions={<Button size="sm" variant="outline" disabled={readOnly || view.groups.length >= 20} onClick={() => create.open("1")}><Plus />新建分组</Button>}>
        {!root?.members?.length ? <State empty="PROXY 没有可输出成员" detail="请开启单独节点，或新建包含有效节点的自定义分组。" /> : <InsetRows>
          {root.member_refs.map((ref, index) => {
            const group = view.groups.find((g) => `group:${g.group.id}` === ref);
            const line = view.lines.find((l) => l.ref === ref);
            if (group) {
              const dynamic = isSelectorGroup(group.group);
              const selectorExitId = dynamic ? group.group.selector!.exit_id : null;
              const selectorExit = selectorExitId !== null ? exitById.get(selectorExitId) : undefined;
              const dynamicMembers = dynamic ? (group.members ?? []) : [];
              const dynamicTotal = dynamicMembers.length;
              const dynamicAvailable = dynamicMembers.filter((m) => m.available).length;
              const dynamicHasUnavailable = dynamicAvailable < dynamicTotal;
              const memberNames = dynamic
                ? dynamicMembers.map((m) => {
                    const name = m.line?.name || byRef.get(m.ref)?.name || "已删除的线路";
                    return m.available ? name : `${name}（不可用）`;
                  })
                : (group.group.members ?? []).map((m) => byRef.get(m)?.name ?? "已删除的线路");
              const unavailableCount = dynamic
                ? dynamicTotal - dynamicAvailable
                : Math.max(0, (group.group.members ?? []).length - group.valid_members);
              return (
                <InsetRow key={ref} className="space-y-1.5" {...dataObject({ type: "proxy_group", key: view.user_id + ":" + group.group.id, owner: view.user_id })}>
                  <div className="flex flex-wrap items-center justify-between gap-[var(--weir-space-2)]">
                    <span className="flex min-w-0 flex-1 flex-wrap items-center gap-[var(--weir-space-2)]">
                      <span className="min-w-[var(--weir-gap-25)] shrink-0 text-right font-mono text-fine tabular-nums text-[var(--weir-ink-3)]">#{index + 1}</span>
                      <ObjectLink className="min-w-0 truncate font-semibold" to={{ type: "proxy_group", key: view.user_id + ":" + group.group.id, owner: view.user_id, name: group.group.name }} />
                      {dynamic ? (
                        <>
                          <Badge variant="soft" tone="info">按固定出口动态纳管</Badge>
                          <Badge variant="soft" tone={dynamicHasUnavailable ? "warn" : "neutral"}>{ways[group.group.kind]} · {dynamicAvailable}/{dynamicTotal} 可用</Badge>
                        </>
                      ) : (
                        <>
                          <Badge variant="soft" tone="info">{ways[group.group.kind]} · {group.valid_members} 节点</Badge>
                          {unavailableCount > 0 && <Badge variant="soft" tone="warn">{unavailableCount} 条不可用</Badge>}
                        </>
                      )}
                    </span>
                    {groupActions(group)}
                  </div>
                  {dynamic && admin && selectorExitId !== null && (
                    <p className="m-0 flex flex-wrap items-center gap-1 pl-[calc(var(--weir-gap-25)+var(--weir-space-2))] text-meta text-[var(--weir-ink-3)]">
                      <span>固定落地：</span>
                      {selectorExit ? (
                        <ObjectLink admin to={{ type: "exit", id: selectorExitId, name: exitTitle(selectorExit) }} />
                      ) : (
                        <span>出口 #{selectorExitId}</span>
                      )}
                    </p>
                  )}
                  {memberNames.length > 0 && (
                    <p className="m-0 truncate pl-[calc(var(--weir-gap-25)+var(--weir-space-2))] text-meta text-[var(--weir-ink-3)]" title={memberNames.join("、")}>成员：{memberNames.join("、")}</p>
                  )}
                </InsetRow>
              );
            }
            if (line) {
              const lineRef = {
                type: (line.chain_id ? "chain" : "node") as "chain" | "node",
                id: line.chain_id || line.node_id,
                owner: view.user_id,
                name: line.name,
              };
              return (
                <InsetRow
                  key={ref}
                  className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-[var(--weir-space-3)] gap-y-[var(--weir-space-1)] sm:gap-y-0.5"
                  {...dataObject({ type: lineRef.type, id: lineRef.id, owner: view.user_id })}
                >
                  <div className="col-span-2 flex min-w-0 items-start gap-[var(--weir-space-2)] sm:col-span-1 sm:col-start-1 sm:row-start-1 sm:items-center">
                    <span className="min-w-[var(--weir-gap-25)] shrink-0 text-right font-mono text-fine leading-[var(--weir-leading-body)] tabular-nums text-[var(--weir-ink-3)]">#{index + 1}</span>
                    <span className="min-w-0 flex-1 line-clamp-2 break-words sm:line-clamp-none sm:truncate" title={line.name}>
                      <ObjectLink className="inline min-w-0 max-w-full align-baseline [overflow-wrap:anywhere]" admin={admin} href={objectHref(lineRef, { admin }) ?? undefined} to={lineRef} />
                    </span>
                    {line.chained && <Badge className="shrink-0" variant="soft" tone="info">链式</Badge>}
                  </div>
                  <small className="col-start-1 row-start-2 min-w-0 pl-[calc(var(--weir-gap-25)+var(--weir-space-2))] leading-[var(--weir-leading-meta)] text-[var(--weir-ink-3)] [overflow-wrap:anywhere] sm:truncate" title={formatProxyLineMeta(line)}>{formatProxyLineMeta(line)}</small>
                  <label className="col-start-2 row-start-2 inline-flex min-h-[var(--weir-tap-touch)] shrink-0 cursor-pointer items-center gap-[var(--weir-space-2)] whitespace-nowrap text-meta text-[var(--weir-ink-3)] sm:row-span-2 sm:row-start-1 sm:self-center">
                    <span className="whitespace-nowrap">单独显示</span>
                    <Switch aria-label={line.name + " 单独显示"} checked disabled={readOnly || action.isBusy()} onCheckedChange={(on) => void toggle(line.ref, on)} />
                  </label>
                </InsetRow>
              );
            }
            return (
              <InsetRow key={ref} className="space-y-1.5">
                <div className="flex flex-wrap items-center justify-between gap-[var(--weir-space-2)]">
                  <span className="flex flex-wrap items-center gap-[var(--weir-space-2)]">
                    <span className="min-w-[var(--weir-gap-25)] shrink-0 text-right font-mono text-fine tabular-nums text-[var(--weir-ink-3)]">#{index + 1}</span>
                    <strong>自动选择</strong>
                    <Badge variant="soft" tone="neutral">自动测速 · {autoGroup?.members.length ?? 0} 条直连</Badge>
                  </span>
                </div>
                {(autoGroup?.member_refs?.length ?? 0) > 0 && (
                  <Collapsible title={`查看自动测速池（${autoGroup?.member_refs.length}）`}>
                    <div className="flex flex-wrap gap-[var(--weir-gap-5)] pt-1">
                      {(autoGroup?.member_refs ?? []).map((member) => {
                        const m = byRef.get(member);
                        return <Badge key={member} variant="outline" tone="neutral">{formatProxyMemberLabel(m, member)}</Badge>;
                      })}
                    </div>
                  </Collapsible>
                )}
              </InsetRow>
            );
          })}
        </InsetRows>}
      </InsetGroup>
      <InsetGroup title="未单独显示与待补齐项" description="隐藏的单节点仍可加入自定义分组或参与自动选择。">
        {!omitted.length && !emptyGroups.length ? (
          <p className="m-0 text-meta text-[var(--weir-ink-3)]">当前没有隐藏节点或失效分组。若觉得客户端节点列表太长，可在上方「客户端 PROXY 选项」关闭单节点的「单独显示」，只保留分组入口。</p>
        ) : (
          <InsetRows>
            {emptyGroups.map((g) => {
              const emptyReason = (g.members ?? []).map((m) => m.reason).filter(Boolean).join("；") || g.reason || "原成员已失效";
              return <InsetRow key={g.group.id} className="space-y-2" {...dataObject({ type: "proxy_group", key: view.user_id + ":" + g.group.id, owner: view.user_id })}><div className="flex items-center justify-between gap-2"><ObjectLink to={{ type: "proxy_group", key: view.user_id + ":" + g.group.id, owner: view.user_id, name: g.group.name }} />{groupActions(g)}</div><Notice tone="warn">暂无可用成员：{emptyReason}</Notice></InsetRow>;
            })}
            {omitted.map((l) => {
              const lineRef = {
                type: (l.chain_id ? "chain" : "node") as "chain" | "node",
                id: l.chain_id || l.node_id,
                owner: view.user_id,
                name: l.name,
              };
              return (
                <InsetRow
                  key={l.ref}
                  className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-[var(--weir-space-3)] gap-y-[var(--weir-space-1)] sm:gap-y-0.5"
                  {...dataObject({ type: lineRef.type, id: lineRef.id, owner: view.user_id })}
                >
                  <span className="col-span-2 min-w-0 line-clamp-2 break-words sm:col-span-1 sm:col-start-1 sm:row-start-1 sm:line-clamp-none sm:truncate" title={l.name}>
                    <ObjectLink className="inline min-w-0 max-w-full align-baseline [overflow-wrap:anywhere]" admin={admin} href={objectHref(lineRef, { admin }) ?? undefined} to={lineRef} />
                  </span>
                  <small className="col-start-1 row-start-2 min-w-0 leading-[var(--weir-leading-meta)] text-[var(--weir-ink-3)] [overflow-wrap:anywhere] sm:truncate" title={formatOmittedLineMeta(l)}>{formatOmittedLineMeta(l)}</small>
                  <label className="col-start-2 row-start-2 inline-flex min-h-[var(--weir-tap-touch)] shrink-0 cursor-pointer items-center gap-[var(--weir-space-2)] whitespace-nowrap text-meta text-[var(--weir-ink-3)] sm:row-span-2 sm:row-start-1 sm:self-center">
                    <span className="whitespace-nowrap">单独显示</span>
                    <Switch aria-label={l.name + " 单独显示"} checked={!hidden.has(l.ref)} disabled={readOnly || action.isBusy() || !l.available} onCheckedChange={(on) => void toggle(l.ref, on)} />
                  </label>
                </InsetRow>
              );
            })}
          </InsetRows>
        )}
      </InsetGroup>
    </div>
    {(edit.current || create.value) && <GroupDialog key={`${base}:${edit.current?.id ?? "new"}`} base={base} view={view} value={edit.current} close={() => { if (edit.current) edit.close(); else create.close(); }} saved={(updated) => { onUpdated(updated); if (edit.current) edit.close(); else create.close(); }} />}
  </>;
}

function GroupDialog({ base, view, value, close, saved }: { base: string; view: ProxyView; value: ProxyGroup | null; close: () => void; saved: (updated: ProxyView) => void }) {
  const client = useQueryClient();
  const dynamic = isSelectorGroup(value);
  const selectorGroupView = dynamic && value ? view.groups.find((g) => g.group.id === value.id) : undefined;
  const dynamicMembers = selectorGroupView?.members ?? [];
  const [revision] = useState(view.policy.revision);
  const [name, setName] = useState(value?.name ?? "");
  const [kind, setKind] = useState<ProxyGroup["kind"]>(dynamic ? "fallback" : (value?.kind ?? "url-test"));
  const [members, setMembers] = useState(value?.members ?? []);
  const membersControl = useRef<HTMLDivElement>(null);
  const [interval, setInterval] = useState(String(value?.interval_seconds ?? 300));
  const [tolerance, setTolerance] = useState(String(value?.tolerance_ms ?? 50));
  const [memberError, setMemberError] = useState("");
  const [conflicted, setConflicted] = useState(false);
  const confirm = useConfirm();
  const dirty = dynamic
    ? name !== (value?.name ?? "") || interval !== String(value?.interval_seconds ?? 300)
    : name !== (value?.name ?? "") || kind !== (value?.kind ?? "url-test") || JSON.stringify(members) !== JSON.stringify(value?.members ?? []) || interval !== String(value?.interval_seconds ?? 300) || tolerance !== String(value?.tolerance_ms ?? 50);
  const markSaved = useUnsavedChanges(dirty);
  // 动态选择器组保存时不带 members，服务端自动保留原 selector 并忽略静态成员。
  const requestBody = dynamic
    ? { revision, name, kind: "fallback" as const, interval_seconds: Number(interval), tolerance_ms: value?.tolerance_ms ?? 50 }
    : { revision, name, kind, members, interval_seconds: Number(interval), tolerance_ms: Number(tolerance) };
  const save = useFormAction<ProxyView>(() => api(proxyURL(base, `/groups${value ? `/${value.id}` : ""}`), value ? "PUT" : "POST", requestBody) as Promise<ProxyView>, {
    fields: { invalid_group_name: "name", invalid_group_members: "members", invalid_group_kind: "kind", invalid_group_interval_seconds: "interval_seconds", invalid_group_tolerance_ms: "tolerance_ms" }, onSuccess: (updated) => { markSaved(); saved(updated); },
    onError: (error) => { if (error instanceof ApiError && error.code === "proxy_revision_conflict") { setConflicted(true); void client.invalidateQueries({ queryKey: ["proxy", base] }); } },
  });
  const requestClose = async () => { if (!save.busy && (!dirty || await confirm(discardChangesConfirm("分组尚未保存。")))) { markSaved(); close(); } };
  const bucketKeys = [...new Set(view.lines.map((l) => proxyLineBucketKey(l)))];
  const byRef = new Map(view.lines.map((l) => [l.ref, l]));
  // 已删除的线路（找不到对应节点或链式代理）与仍在但当前不可用的线路分开处理：前者只能移除，后者允许取消勾选。
  const stale = members.filter((m) => !byRef.has(m));
  const unusable = members.flatMap((m) => { const l = byRef.get(m); return l && !l.available ? [l] : []; });
  const full = members.length >= 50;
  const effectiveKind: ProxyGroup["kind"] = dynamic ? "fallback" : kind;
  useConsoleContext({
    dialog: { title: value ? (dynamic ? "编辑动态分组" : "编辑分组") : "新建分组" },
    form: [
      field("name", "名称", name),
      field("kind", "选法", ways[effectiveKind]),
      field("members", "成员", (dynamic ? dynamicMembers.map((m) => m.line?.name || byRef.get(m.ref)?.name || "已删除的线路") : members.map((m) => byRef.get(m)?.name ?? "已删除的线路")).join("、")),
      field("interval_seconds", "探测间隔", interval),
      ...(dynamic ? [] : [field("tolerance_ms", "容差", tolerance)]),
    ],
  });
  return <Dialog open onOpenChange={(o) => { if (!o) void requestClose(); }}><DialogContent size="lg">
    <DialogTitle>{value ? `${dynamic ? "编辑分组" : "配置分组"}「${value.name}」` : "新建客户端分组"}</DialogTitle>
    <DialogDescription>{dynamic ? "按固定出口动态纳管：成员由服务端按授权与实时资格现算，可修改名称与探测间隔。" : "把同一地区或用途的节点编成一组，出现在客户端的 PROXY 选择列表里。"}</DialogDescription>
    <Form busy={save.busy} errors={{ ...save.errors, ...(memberError ? { members: memberError } : {}) }} onSubmit={() => {
      if (!dynamic) {
        const problem = !members.length ? "请至少勾选一条节点线路" : stale.length ? `还勾着 ${stale.length} 条已删除的线路，请先移除` : unusable.length ? `${unusable.map((l) => l.name).join("、")} 当前不可用，请取消勾选后再保存` : "";
        if (problem) { setMemberError(problem); membersControl.current?.focus(); return; }
      }
      void save.submit();
    }}>
      <div className="space-y-2">
        <Field name="name" label="分组名称" required><Input name="name" required maxLength={80} placeholder={`例如：${SCENARIO_AI_GROUP_NAME}、流媒体、日本组`} value={name} onChange={(e) => setName(e.target.value)} /></Field>
        {!value && (
          <div className="flex flex-wrap items-center gap-1.5">
            <small className="text-[var(--weir-ink-3)]">常用名称：</small>
            {quickNames.filter((q) => !view.groups.some((g) => g.group.name === q)).map((q) => (
              <Button key={q} type="button" size="xs" variant="outline" onClick={() => setName(q)}>{q}</Button>
            ))}
          </div>
        )}
      </div>
      {dynamic ? (
        <Field name="kind" label="组内选路方式" hint="动态选择器组固定为主备容灾（fallback），按用户分片轮转顺序。">
          <div className="flex flex-wrap items-center gap-[var(--weir-gap-7)] py-1">
            <Badge variant="soft" tone="info">主备容灾（fallback）</Badge>
            <Badge variant="soft" tone="neutral">按固定出口动态纳管</Badge>
          </div>
        </Field>
      ) : (
        <Field name="kind" label="组内选路方式">
          <RadioGroup className="grid gap-[var(--weir-space-2)] sm:grid-cols-3" value={kind} onValueChange={(v) => setKind(v as ProxyGroup["kind"])} aria-label="组内选路方式">
            {(["url-test", "fallback", "select"] as const).map((k) => (
              <ChoiceCard key={k} render={<label />} selected={kind === k} className="cursor-pointer p-3">
                <span className="flex items-center gap-2"><Radio value={k} /><strong className="text-body">{ways[k]}</strong></span>
                <small className="block text-[var(--weir-ink-3)]">{wayHints[k]}</small>
              </ChoiceCard>
            ))}
          </RadioGroup>
        </Field>
      )}
      {dynamic ? (
        <Field name="members" label={`动态纳管成员（当前 ${dynamicMembers.length}）`}>
          <div className="stack-tight">
            <p className="m-0 text-meta text-[var(--weir-ink-3)]">成员由服务端按授权与实时资格现算，不能手动增删</p>
            {dynamicMembers.length > 0 ? (
              <InsetGroup>
                <InsetRows>
                  {dynamicMembers.map((m) => {
                    const line = m.line ?? byRef.get(m.ref);
                    return (
                      <InsetRow key={m.ref} className="flex flex-wrap items-center justify-between gap-[var(--weir-gap-7)] py-2">
                        <span className="min-w-0 break-words text-body">{line?.name || "已删除的线路"}</span>
                        <Badge variant="soft" tone={m.available ? "ok" : "warn"}>
                          {m.available ? "可用" : (m.reason || "不可用")}
                        </Badge>
                      </InsetRow>
                    );
                  })}
                </InsetRows>
              </InsetGroup>
            ) : (
              <State empty="暂无合格入口成员" detail="节点授权并就绪后会自动纳入。" />
            )}
          </div>
        </Field>
      ) : (
        <Field name="members" label={`勾选节点（已选 ${members.length}）`} required><div ref={membersControl} className="stack" tabIndex={-1}>
        {bucketKeys.map((bucketKey, gateIdx) => {
          const gateLines = view.lines.filter((l) => proxyLineBucketKey(l) === bucketKey);
          const availableRefs = gateLines.filter((l) => l.available).map((l) => l.ref);
          const allPicked = availableRefs.length > 0 && availableRefs.every((r) => members.includes(r));
          return (
            <InsetGroup
              key={bucketKey}
              title={formatGroupGateTitle(gateLines[0]?.gate_name, gateIdx, bucketKeys.length)}
              actions={availableRefs.length > 1 ? (
                <Button
                  type="button"
                  size="xs"
                  variant="ghost"
                  onClick={() => {
                    setMemberError("");
                    if (allPicked) setMembers(members.filter((m) => !availableRefs.includes(m)));
                    else {
                      const next = [...new Set([...members, ...availableRefs])];
                      if (next.length > 50) setMemberError(`一个分组最多 50 条线路，已选满，本机还有 ${next.length - 50} 条没有加入`);
                      setMembers(next.slice(0, 50));
                    }
                  }}
                >
                  {allPicked ? "取消本机全选" : "全选本机"}
                </Button>
              ) : undefined}
            >
              <InsetRows>
                {gateLines.map((l) => (
                  <InsetRow key={l.ref} className="py-2">
                    <CheckboxField
                      label={l.name}
                      description={`${l.chained ? "链式" : "直连"} · 节点${healthText[l.health]} · VPS ${gateText[l.gate_status]}${l.why ? ` · ${l.why}` : ""}`}
                      checked={members.includes(l.ref)}
                      disabled={!members.includes(l.ref) && (!l.available || full)}
                      onCheckedChange={(on) => { setMembers(on ? [...members, l.ref] : members.filter((m) => m !== l.ref)); setMemberError(""); }}
                    />
                  </InsetRow>
                ))}
              </InsetRows>
            </InsetGroup>
          );
        })}
        {stale.length > 0 && <InsetGroup title={`已删除的线路 · ${stale.length} 条`} description="对应的节点或链式代理已经删除，保存前需要移除。" actions={<Button type="button" size="xs" variant="outline" onClick={() => { setMembers(members.filter((m) => byRef.has(m))); setMemberError(""); }}>全部移除</Button>}>
          <InsetRows>{stale.map((m) => <InsetRow key={m} className="py-2 text-meta text-[var(--weir-ink-3)]">{m.startsWith("chain:") ? "链式代理" : "节点"}（编号 {m.split(":")[1]}）</InsetRow>)}</InsetRows>
        </InsetGroup>}
        {full && <small className="text-[var(--weir-ink-3)]">已选满 50 条，取消一条后才能再勾选。</small>}
        {!bucketKeys.length && <State empty="没有可选择的节点" />}
      </div></Field>
      )}
      {!dynamic && kind === "fallback" && members.length > 1 && <InsetGroup title="主备优先顺序" description="靠前的节点优先使用，断连时自动切到下一条。"><SortableList items={members} getId={(m) => m} label="主备顺序" itemLabel={(m) => byRef.get(m)?.name ?? "已删除的线路"} onReorder={setMembers} renderItem={(m, { reorder, index }) => <div className="flex min-w-0 items-center gap-[var(--weir-space-2)]"><span className="min-w-[var(--weir-gap-25)] shrink-0 text-right font-mono text-fine tabular-nums text-[var(--weir-ink-3)]">#{index + 1}</span><span className="min-w-0 flex-1 break-words">{byRef.get(m)?.name ?? "已删除的线路"}</span>{reorder}</div>} /></InsetGroup>}
      {effectiveKind !== "select" && (
        <Collapsible title={`探测参数（当前 ${interval} 秒${effectiveKind === "url-test" ? ` · 容差 ${tolerance} ms` : ""}）`}>
          <FormGrid>
            <Field name="interval_seconds" label="探测间隔（秒）" required hint="默认 300 秒；含 CF 优选线路的分组自动保底 600 秒"><Input type="number" min={30} max={86400} step={1} required value={interval} onChange={(e) => setInterval(e.target.value)} /></Field>
            {effectiveKind === "url-test" && <Field name="tolerance_ms" label="延迟容差（毫秒）" required><Input type="number" min={0} max={10000} step={1} required value={tolerance} onChange={(e) => setTolerance(e.target.value)} /></Field>}
          </FormGrid>
        </Collapsible>
      )}
      <DialogFooter error={conflicted ? "分流配置已有新版本，请关闭弹窗后重试。" : save.error}><Button type="button" variant="outline" disabled={save.busy} onClick={() => void requestClose()}>取消</Button><Button type="submit" disabled={conflicted} busy={save.busy} busyText="正在保存">{value ? "保存修改" : "创建分组"}</Button></DialogFooter>
    </Form>
  </DialogContent></Dialog>;
}

export function ProxyMigration({ base, view, onSaved }: { base: string; view: ProxyView; onSaved: () => unknown }) {
  const action = useRowAction({ refetch: onSaved });
  if (!view.policy.target_migration?.length) return null;
  return (
    <Notice tone="warn">
      <div className="flex flex-wrap items-center justify-between gap-[var(--weir-space-2)]">
        <span>{view.policy.target_migration.join("；")}。</span>
        <Button size="sm" variant="outline" busy={action.isBusy()} busyText="正在确认" onClick={() => action.run("ack", () => api(proxyURL(base, "/migration/ack"), "POST", { revision: view.policy.revision }))}>知道了</Button>
      </div>
    </Notice>
  );
}
