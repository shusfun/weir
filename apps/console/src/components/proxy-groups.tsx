import { useQueryClient } from "@tanstack/react-query";
import { Pencil, Plus, Trash2 } from "lucide-react";
import { ActionGroup, Badge, Button, Collapsible, InsetGroup, InsetRow, InsetRows, Notice, Switch } from "@weir/ui";
import { api, ApiError } from "../api";
import { useRowAction } from "../lib/action";
import { useConsoleContext } from "../lib/console-context";
import { objectHref } from "../lib/objects";
import { exitTitle } from "../lib/exits";
import { formatGateEligibility } from "../lib/gate-insights";
import { formatOmittedLineMeta, formatProxyLineMeta, formatProxyMemberLabel } from "../lib/member-display";
import {
  buildGroupSummaryLines, formatAutoMemberBadgeLabel, formatGroupAvailability,
  resolveAutoMemberBadgeTone, summarizeProxyGroupMembers,
} from "../lib/proxy-group-summary";
import { proxyURL } from "../lib/proxy-targets";
import { useQuery } from "../lib/query";
import { isSelectorGroup, selectorExitIds } from "../lib/scenario";
import { AIRPORT_AUTO_GROUP_NAME, AIRPORT_AUTO_GROUP_NOTE, AIRPORT_AUTO_GROUP_REF, isAirportLine } from "../lib/sub-impact";
import type { ExitItem, ExitList, ProxyGroupView, ProxyView } from "../lib/core";
import { dataObject, ObjectLink, useDialogParam, useStringDialogParam } from "./object-link";
import { State } from "./feedback";
import { GroupDialog, ways } from "./proxy-group-dialog";
import { useDryRunConfirm } from "./sub-impact";

export function ProxyGroups({ base, view, onUpdated, admin, readOnly = false }: { base: string; view: ProxyView; onUpdated: (view: ProxyView) => void; admin: boolean; readOnly?: boolean }) {
  const edit = useDialogParam("proxy_group", view.groups.map((g) => g.group), true);
  const create = useStringDialogParam("new_group");
  const client = useQueryClient();
  const action = useRowAction<string>();
  const dryRun = useDryRunConfirm();
  const root = view.layout.find((g) => g.ref === "proxy");
  const autoGroup = view.layout.find((g) => g.ref === "auto");
  const airportAutoGroup = view.layout.find((g) => g.ref === AIRPORT_AUTO_GROUP_REF);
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
  const toggle = (ref: string, on: boolean) => {
    const lineName = byRef.get(ref)?.name ?? "该节点";
    const path = proxyURL(base);
    const body = { ...view.policy, hidden_lines: on ? [...hidden].filter((x) => x !== ref) : [...hidden, ref] };
    void dryRun.runPreview({
      path,
      method: "PUT",
      body,
      title: `${on ? "开启" : "关闭"}「${lineName}」单独显示？`,
      description: "请核对订阅与内核的影响后再确认保存。",
      confirmText: "确认保存",
      admin,
      commit: () => apply(api(path, "PUT", body) as Promise<ProxyView>),
    });
  };
  useConsoleContext({ list: { total: root?.members?.length ?? 0, items: view.groups.map(({ group: g }) => ({ type: "proxy_group", key: `${view.user_id}:${g.id}`, name: g.name, owner: view.user_id })) } });
  const groupActions = (item: ProxyGroupView) => {
    const g = item.group;
    const dynamic = isSelectorGroup(g);
    const usedNote = item.used_by.length > 0 ? ` 指向它的 ${item.used_by.length} 条清单规则将自动停用，需重新选择走向。` : "";
    const deletePath = proxyURL(base, "/groups/" + g.id);
    const deleteBody = { revision: view.policy.revision };
    return <ActionGroup wrap={false}>
      <Button size="sm" variant="outline" aria-label={`编辑${g.name}`} disabled={readOnly || dryRun.busy} onClick={() => edit.open(g)}><Pencil />{dynamic ? "编辑设置" : "配置成员"}</Button>
      <Button size="icon-sm" variant="ghost" aria-label={`删除${g.name}`} disabled={readOnly || action.isBusy() || dryRun.busy} busy={action.isBusy(`group:${g.id}`)} onClick={() => {
        void dryRun.runPreview({
          path: deletePath,
          method: "DELETE",
          body: deleteBody,
          title: `删除分组「${g.name}」？`,
          description: "组内节点恢复各自原有的单独显示状态。" + usedNote,
          confirmText: "确认删除",
          busyText: "正在删除…",
          admin,
          commit: () => apply(api(deletePath, "DELETE", deleteBody) as Promise<ProxyView>),
        });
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
              const boundExitIds = dynamic ? selectorExitIds(group.group) : [];
              const dynamicMembers = dynamic ? (group.members ?? []) : [];
              const dynamicSummary = summarizeProxyGroupMembers(
                dynamicMembers.map((m) => ({
                  ref: m.ref, name: m.line?.name || byRef.get(m.ref)?.name || "已删除的线路",
                  available: m.available, health: m.line?.health ?? byRef.get(m.ref)?.health,
                })),
              );
              const dynamicHasIssue = dynamicSummary.down > 0 || dynamicSummary.unknown > 0;
              const staticNames = dynamic ? [] : (group.group.members ?? []).map((m) => byRef.get(m)?.name ?? "已删除的线路");
              const unavailableCount = dynamic ? dynamicSummary.down : Math.max(0, staticNames.length - group.valid_members);
              const summaryLines = dynamic ? buildGroupSummaryLines(dynamicSummary) : [];
              return (
                <InsetRow key={ref} className="space-y-1.5" {...dataObject({ type: "proxy_group", key: view.user_id + ":" + group.group.id, owner: view.user_id })}>
                  <div className="flex flex-wrap items-center gap-[var(--weir-space-2)]">
                    <span className="inline-flex min-w-0 max-w-full flex-wrap items-center gap-[var(--weir-space-2)]">
                      <span className="min-w-[var(--weir-gap-25)] shrink-0 text-right font-mono text-fine tabular-nums text-[var(--weir-ink-3)]">#{index + 1}</span>
                      <ObjectLink className="font-semibold break-words" to={{ type: "proxy_group", key: view.user_id + ":" + group.group.id, owner: view.user_id, name: group.group.name }} />
                      {dynamic && (
                        <Badge variant="soft" tone={dynamicHasIssue ? "warn" : "neutral"}>
                          {formatGroupAvailability(dynamicSummary.available, dynamicSummary.total, dynamicSummary.unknown)}
                        </Badge>
                      )}
                    </span>
                    {dynamic ? (
                      <>
                        <Badge className="order-4 sm:order-2" variant="soft" tone="info">按固定出口动态纳管</Badge>
                        <Badge className="order-3 sm:order-3" variant="soft" tone="neutral">{ways[group.group.kind]}</Badge>
                      </>
                    ) : (
                      <>
                        <Badge className="order-3 sm:order-2" variant="soft" tone="info">{ways[group.group.kind]} · {group.valid_members} 节点</Badge>
                        {unavailableCount > 0 && <Badge className="order-4 sm:order-3" variant="soft" tone="warn">{unavailableCount} 条不可用</Badge>}
                      </>
                    )}
                    <span className="order-5 ml-auto">{groupActions(group)}</span>
                  </div>
                  {dynamic && admin && boundExitIds.length > 0 && (
                    <p
                      className="m-0 flex flex-wrap items-center gap-1 pl-[calc(var(--weir-gap-25)+var(--weir-space-2))] text-meta text-[var(--weir-ink-3)]"
                    >
                      <span>固定落地：</span>
                      {boundExitIds.map((id, i) => {
                        const ex = exitById.get(id);
                        return (
                          <span key={id} className="inline-flex items-center">
                            {i > 0 && <span aria-hidden="true">、</span>}
                            {ex ? (
                              <ObjectLink admin to={{ type: "exit", id, name: exitTitle(ex) }} />
                            ) : (
                              <span>出口 #{id}</span>
                            )}
                          </span>
                        );
                      })}
                    </p>
                  )}
                  {dynamic ? summaryLines.map((line) => (
                    <p key={line.key} className={`m-0 break-words pl-[calc(var(--weir-gap-25)+var(--weir-space-2))] text-meta ${line.className}`}>{line.text}</p>
                  )) : staticNames.length > 0 && (
                    <p className="m-0 break-words pl-[calc(var(--weir-gap-25)+var(--weir-space-2))] text-meta text-[var(--weir-ink-3)]">成员：{staticNames.join("、")}</p>
                  )}
                </InsetRow>
              );
            }
            if (line) {
              if (isAirportLine(line)) {
                return (
                  <InsetRow
                    key={ref}
                    className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-[var(--weir-space-3)] gap-y-[var(--weir-space-1)] sm:gap-y-0.5"
                  >
                    <div className="col-span-2 flex min-w-0 items-start gap-[var(--weir-space-2)] sm:col-span-1 sm:col-start-1 sm:row-start-1 sm:items-center">
                      <span className="min-w-[var(--weir-gap-25)] shrink-0 text-right font-mono text-fine leading-[var(--weir-leading-body)] tabular-nums text-[var(--weir-ink-3)]">#{index + 1}</span>
                      <span className="min-w-0 flex-1 line-clamp-2 break-words sm:line-clamp-none sm:truncate" title={line.name}>
                        {line.name}
                      </span>
                      <Badge className="shrink-0" variant="soft" tone="neutral">机场</Badge>
                    </div>
                    <small className="col-start-1 row-start-2 min-w-0 pl-[calc(var(--weir-gap-25)+var(--weir-space-2))] leading-[var(--weir-leading-meta)] text-[var(--weir-ink-3)] [overflow-wrap:anywhere] sm:truncate" title={formatProxyLineMeta(line)}>{formatProxyLineMeta(line)}</small>
                    <label className="col-start-2 row-start-2 inline-flex min-h-[var(--weir-tap-touch)] shrink-0 cursor-pointer items-center gap-[var(--weir-space-2)] whitespace-nowrap text-meta text-[var(--weir-ink-3)] sm:row-span-2 sm:row-start-1 sm:self-center">
                      <span className="whitespace-nowrap">单独显示</span>
                      <Switch aria-label={line.name + " 单独显示"} checked disabled={readOnly || action.isBusy() || dryRun.busy} onCheckedChange={(on) => toggle(line.ref, on)} />
                    </label>
                  </InsetRow>
                );
              }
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
                    <Switch aria-label={line.name + " 单独显示"} checked disabled={readOnly || action.isBusy() || dryRun.busy} onCheckedChange={(on) => toggle(line.ref, on)} />
                  </label>
                </InsetRow>
              );
            }
            if (ref === AIRPORT_AUTO_GROUP_REF) {
              const airportMembers = airportAutoGroup?.member_refs ?? [];
              return (
                <InsetRow key={ref} className="space-y-1.5">
                  <div className="flex flex-wrap items-center justify-between gap-[var(--weir-space-2)]">
                    <span className="flex flex-wrap items-center gap-[var(--weir-space-2)]">
                      <span className="min-w-[var(--weir-gap-25)] shrink-0 text-right font-mono text-fine tabular-nums text-[var(--weir-ink-3)]">#{index + 1}</span>
                      <strong>{airportAutoGroup?.name || AIRPORT_AUTO_GROUP_NAME}</strong>
                      <Badge variant="soft" tone="neutral">自动测速 · {airportMembers.length} 条机场节点</Badge>
                    </span>
                  </div>
                  <p className="m-0 pl-[calc(var(--weir-gap-25)+var(--weir-space-2))] text-meta text-[var(--weir-ink-3)]">
                    {AIRPORT_AUTO_GROUP_NOTE}
                  </p>
                  {airportMembers.length > 0 && (
                    <Collapsible title={`查看机场测速池（${airportMembers.length}）`}>
                      <div className="flex flex-wrap gap-[var(--weir-gap-5)] pt-1">
                        {airportMembers.map((member, memberIdx) => {
                          const m = byRef.get(member);
                          const display = m?.name || airportAutoGroup?.members?.[memberIdx] || member;
                          return (
                            <Badge key={member} variant="outline" tone="neutral">
                              {display}
                            </Badge>
                          );
                        })}
                      </div>
                    </Collapsible>
                  )}
                </InsetRow>
              );
            }
            const autoSummary = summarizeProxyGroupMembers(
              (autoGroup?.member_refs ?? []).map((member) => {
                const m = byRef.get(member);
                return { ref: member, name: formatProxyMemberLabel(m, member), available: m?.available, health: m?.health, line: m };
              }),
            );
            const autoHasIssue = autoSummary.down > 0 || autoSummary.unknown > 0;
            return (
              <InsetRow key={ref} className="space-y-1.5">
                <div className="flex flex-wrap items-center justify-between gap-[var(--weir-space-2)]">
                  <span className="flex min-w-0 flex-wrap items-center gap-[var(--weir-space-2)]">
                    <span className="inline-flex min-w-0 max-w-full flex-wrap items-center gap-[var(--weir-space-2)]">
                      <span className="min-w-[var(--weir-gap-25)] shrink-0 text-right font-mono text-fine tabular-nums text-[var(--weir-ink-3)]">#{index + 1}</span>
                      <strong className="min-w-0 break-words">自动选择</strong>
                      <Badge variant="soft" tone={autoHasIssue ? "warn" : "neutral"}>
                        {formatGroupAvailability(autoSummary.available, autoSummary.total, autoSummary.unknown)}
                      </Badge>
                    </span>
                    <Badge variant="soft" tone="neutral">自动测速 · {autoSummary.total} 条直连</Badge>
                  </span>
                </div>
                {autoSummary.total > 0 && (
                  <Collapsible title={`查看自动测速池（${autoSummary.total}）`}>
                    <div className="flex flex-wrap gap-[var(--weir-gap-5)] pt-1">
                      {autoSummary.ordered.map(({ item, status, suffix }) => {
                        const m = item.line;
                        const elig = formatGateEligibility(m, { redactGateName: admin ? null : m?.gate_name });
                        const tone = resolveAutoMemberBadgeTone(status, elig.tone);
                        const cls = "h-auto min-h-[25px] max-w-full shrink whitespace-normal break-words text-pretty py-1 text-left";
                        return (
                          <Badge
                            key={item.ref} variant={tone === "neutral" ? "outline" : "soft"}
                            tone={tone} className={cls} title={elig.label || undefined}
                          >
                            {formatAutoMemberBadgeLabel(item.name, suffix, elig)}
                          </Badge>
                        );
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
              if (isAirportLine(l)) {
                return (
                  <InsetRow
                    key={l.ref}
                    className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-[var(--weir-space-3)] gap-y-[var(--weir-space-1)] sm:gap-y-0.5"
                  >
                    <span className="col-span-2 flex min-w-0 items-center gap-[var(--weir-space-2)] sm:col-span-1 sm:col-start-1 sm:row-start-1">
                      <span className="min-w-0 truncate" title={l.name}>{l.name}</span>
                      <Badge className="shrink-0" variant="soft" tone="neutral">机场</Badge>
                    </span>
                    <small className="col-start-1 row-start-2 min-w-0 leading-[var(--weir-leading-meta)] text-[var(--weir-ink-3)] [overflow-wrap:anywhere] sm:truncate" title={formatOmittedLineMeta(l)}>{formatOmittedLineMeta(l)}</small>
                    <label className="col-start-2 row-start-2 inline-flex min-h-[var(--weir-tap-touch)] shrink-0 cursor-pointer items-center gap-[var(--weir-space-2)] whitespace-nowrap text-meta text-[var(--weir-ink-3)] sm:row-span-2 sm:row-start-1 sm:self-center">
                      <span className="whitespace-nowrap">单独显示</span>
                      <Switch aria-label={l.name + " 单独显示"} checked={!hidden.has(l.ref)} disabled={readOnly || action.isBusy() || dryRun.busy || !l.available} onCheckedChange={(on) => toggle(l.ref, on)} />
                    </label>
                  </InsetRow>
                );
              }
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
                    <Switch aria-label={l.name + " 单独显示"} checked={!hidden.has(l.ref)} disabled={readOnly || action.isBusy() || dryRun.busy || !l.available} onCheckedChange={(on) => toggle(l.ref, on)} />
                  </label>
                </InsetRow>
              );
            })}
          </InsetRows>
        )}
      </InsetGroup>
    </div>
    {(edit.current || create.value) && <GroupDialog key={`${base}:${edit.current?.id ?? "new"}`} base={base} view={view} value={edit.current} admin={admin} close={() => { if (edit.current) edit.close(); else create.close(); }} saved={(updated) => { onUpdated(updated); if (edit.current) edit.close(); else create.close(); }} />}
    {dryRun.dialog}
  </>;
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
