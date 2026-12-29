import { useMemo, useRef, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import {
  Badge, Button, CheckboxField, ChoiceCard, Collapsible, Dialog, DialogContent, DialogDescription, DialogFooter, DialogTitle,
  Field, Form, FormGrid, Input, InsetGroup, InsetRow, InsetRows, Radio, RadioGroup, SortableList, useConfirm,
} from "@weir/ui";
import { api, ApiError } from "../api";
import { field, useConsoleContext } from "../lib/console-context";
import type { ProxyGroup, ProxyView } from "../lib/core";
import { discardChangesConfirm, useUnsavedChanges } from "../lib/dirty";
import { formatGroupGateTitle, proxyLineBucketKey } from "../lib/member-display";
import { proxyURL } from "../lib/proxy-targets";
import { SCENARIO_AI_GROUP_NAME, isSelectorGroup } from "../lib/scenario";
import { formatAirportLineMeta, isAirportLine, partitionGroupMemberLines } from "../lib/sub-impact";
import { State } from "./feedback";
import { useDryRunConfirm } from "./sub-impact";

export const ways = { "url-test": "自动测速", fallback: "主备容灾", select: "手动切换" };
const wayHints: Record<ProxyGroup["kind"], string> = {
  "url-test": "客户端自动选延迟最低节点",
  fallback: "按顺序优先首节点，故障才切换",
  select: "在客户端面板里手动点选",
};
const quickNames = [SCENARIO_AI_GROUP_NAME, "流媒体", "主力节点", "备用线路"];
const gateText = { online: "在线", offline: "离线", unknown: "未知" };
const healthText = { ok: "可用", down: "不可用", unknown: "未知" };

const GROUP_FIELD_ERRORS: Record<string, string> = {
  invalid_group_name: "name",
  invalid_group_members: "members",
  invalid_group_kind: "kind",
  invalid_group_interval_seconds: "interval_seconds",
  invalid_group_tolerance_ms: "tolerance_ms",
};

export function GroupDialog({ base, view, value, admin, close, saved }: { base: string; view: ProxyView; value: ProxyGroup | null; admin: boolean; close: () => void; saved: (updated: ProxyView) => void }) {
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
  const [serverErrors, setServerErrors] = useState<Record<string, string>>({});
  const [formError, setFormError] = useState("");
  const [conflicted, setConflicted] = useState(false);
  const confirm = useConfirm();
  const dryRun = useDryRunConfirm();
  const dirty = dynamic
    ? name !== (value?.name ?? "") || interval !== String(value?.interval_seconds ?? 300)
    : name !== (value?.name ?? "") || kind !== (value?.kind ?? "url-test") || JSON.stringify(members) !== JSON.stringify(value?.members ?? []) || interval !== String(value?.interval_seconds ?? 300) || tolerance !== String(value?.tolerance_ms ?? 50);
  const markSaved = useUnsavedChanges(dirty);
  // 动态选择器组保存时不带 members，服务端自动保留原 selector 并忽略静态成员。
  const requestBody = dynamic
    ? { revision, name, kind: "fallback" as const, interval_seconds: Number(interval), tolerance_ms: value?.tolerance_ms ?? 50 }
    : { revision, name, kind, members, interval_seconds: Number(interval), tolerance_ms: Number(tolerance) };
  const path = proxyURL(base, `/groups${value ? `/${value.id}` : ""}`);
  const method = value ? "PUT" : "POST";
  const saveBusy = dryRun.busy;
  const submitWithPreview = () => {
    setServerErrors({});
    setFormError("");
    void dryRun.runPreview({
      path,
      method,
      body: requestBody,
      title: value ? `保存分组「${name || value.name}」的修改？` : `创建分组「${name}」？`,
      description: "请核对对订阅与内核的影响后再确认保存。",
      confirmText: value ? "确认保存" : "确认创建",
      busyText: "正在保存…",
      admin,
      fieldErrorCodes: Object.keys(GROUP_FIELD_ERRORS),
      onFieldError: (error) => {
        const fieldName = GROUP_FIELD_ERRORS[error.code];
        if (fieldName) setServerErrors({ [fieldName]: error.message });
      },
      onPreviewAbort: (error) => {
        if (error instanceof ApiError && error.code === "proxy_revision_conflict") {
          setConflicted(true);
          void client.invalidateQueries({ queryKey: ["proxy", base] });
          return;
        }
        setFormError(error instanceof Error ? error.message : String(error));
      },
      commit: async () => {
        try {
          return (await api(path, method, requestBody)) as ProxyView;
        } catch (error) {
          if (error instanceof ApiError && error.code === "proxy_revision_conflict") {
            setConflicted(true);
            void client.invalidateQueries({ queryKey: ["proxy", base] });
          }
          throw error;
        }
      },
      onSuccess: (updated) => {
        markSaved();
        saved(updated);
      },
    });
  };
  const requestClose = async () => { if (!saveBusy && (!dirty || await confirm(discardChangesConfirm("分组尚未保存。")))) { markSaved(); close(); } };
  const partitioned = partitionGroupMemberLines(view.lines, proxyLineBucketKey);
  const byRef = new Map(view.lines.map((l) => [l.ref, l]));
  // 已删除的线路（找不到对应节点或链式代理）与仍在但当前不可用的线路分开处理：前者只能移除，后者允许取消勾选。
  const stale = members.filter((m) => !byRef.has(m));
  const unusable = members.flatMap((m) => { const l = byRef.get(m); return l && !l.available ? [l] : []; });
  const full = members.length >= 50;
  const effectiveKind: ProxyGroup["kind"] = dynamic ? "fallback" : kind;
  const formErrors = useMemo(
    () => ({ ...serverErrors, ...(memberError ? { members: memberError } : {}) }),
    [serverErrors, memberError],
  );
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
  return <>
    <Dialog open onOpenChange={(o) => { if (!o) void requestClose(); }}><DialogContent size="lg">
      <DialogTitle>{value ? `${dynamic ? "编辑分组" : "配置分组"}「${value.name}」` : "新建客户端分组"}</DialogTitle>
      <DialogDescription>{dynamic ? "按固定出口动态纳管：成员由服务端按授权与实时资格现算，可修改名称与探测间隔。" : "把同一地区或用途的节点编成一组，出现在客户端的 PROXY 选择列表里。"}</DialogDescription>
      <Form busy={saveBusy} errors={formErrors} onSubmit={() => {
        if (!dynamic) {
          const problem = !members.length ? "请至少勾选一条节点线路" : stale.length ? `还勾着 ${stale.length} 条已删除的线路，请先移除` : unusable.length ? `${unusable.map((l) => l.name).join("、")} 当前不可用，请取消勾选后再保存` : "";
          if (problem) { setMemberError(problem); membersControl.current?.focus(); return; }
        }
        submitWithPreview();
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
        {partitioned.directBuckets.length > 0 && (
          <div className="stack-tight">
            <div className="text-fine font-medium text-[var(--weir-ink-2)]">自建节点</div>
            {partitioned.directBuckets.map((bucket, gateIdx) => {
              const gateLines = bucket.lines;
              const availableRefs = gateLines.filter((l) => l.available).map((l) => l.ref);
              const allPicked = availableRefs.length > 0 && availableRefs.every((r) => members.includes(r));
              return (
                <InsetGroup
                  key={bucket.key}
                  title={formatGroupGateTitle(gateLines[0]?.gate_name, gateIdx, partitioned.directBuckets.length)}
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
                          description={`直连 · 节点${healthText[l.health]} · VPS ${gateText[l.gate_status]}${l.why ? ` · ${l.why}` : ""}`}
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
          </div>
        )}
        {partitioned.chained.length > 0 && (
          <InsetGroup
            title="链式"
            actions={(() => {
              const availableRefs = partitioned.chained.filter((l) => l.available).map((l) => l.ref);
              const allPicked = availableRefs.length > 0 && availableRefs.every((r) => members.includes(r));
              return availableRefs.length > 1 ? (
                <Button
                  type="button"
                  size="xs"
                  variant="ghost"
                  onClick={() => {
                    setMemberError("");
                    if (allPicked) setMembers(members.filter((m) => !availableRefs.includes(m)));
                    else {
                      const next = [...new Set([...members, ...availableRefs])];
                      if (next.length > 50) setMemberError(`一个分组最多 50 条线路，已选满，还有 ${next.length - 50} 条没有加入`);
                      setMembers(next.slice(0, 50));
                    }
                  }}
                >
                  {allPicked ? "取消全选链式" : "全选链式"}
                </Button>
              ) : undefined;
            })()}
          >
            <InsetRows>
              {partitioned.chained.map((l) => (
                <InsetRow key={l.ref} className="py-2">
                  <CheckboxField
                    label={l.name}
                    description={`链式 · 节点${healthText[l.health]} · VPS ${gateText[l.gate_status]}${l.why ? ` · ${l.why}` : ""}`}
                    checked={members.includes(l.ref)}
                    disabled={!members.includes(l.ref) && (!l.available || full)}
                    onCheckedChange={(on) => { setMembers(on ? [...members, l.ref] : members.filter((m) => m !== l.ref)); setMemberError(""); }}
                  />
                </InsetRow>
              ))}
            </InsetRows>
          </InsetGroup>
        )}
        {partitioned.airport.length > 0 && (
          <InsetGroup
            title="机场节点"
            description="已授权且可用的订阅源 / 手动节点；健康与速率缺失时显示「未知」。"
            actions={(() => {
              const availableRefs = partitioned.airport.filter((l) => l.available).map((l) => l.ref);
              const allPicked = availableRefs.length > 0 && availableRefs.every((r) => members.includes(r));
              return availableRefs.length > 1 ? (
                <Button
                  type="button"
                  size="xs"
                  variant="ghost"
                  onClick={() => {
                    setMemberError("");
                    if (allPicked) setMembers(members.filter((m) => !availableRefs.includes(m)));
                    else {
                      const next = [...new Set([...members, ...availableRefs])];
                      if (next.length > 50) setMemberError(`一个分组最多 50 条线路，已选满，还有 ${next.length - 50} 条没有加入`);
                      setMembers(next.slice(0, 50));
                    }
                  }}
                >
                  {allPicked ? "取消全选机场" : "全选机场"}
                </Button>
              ) : undefined;
            })()}
          >
            <InsetRows>
              {partitioned.airport.map((l) => (
                <InsetRow key={l.ref} className="py-2">
                  <CheckboxField
                    label={l.name}
                    description={formatAirportLineMeta(l)}
                    checked={members.includes(l.ref)}
                    disabled={!members.includes(l.ref) && (!l.available || full)}
                    onCheckedChange={(on) => { setMembers(on ? [...members, l.ref] : members.filter((m) => m !== l.ref)); setMemberError(""); }}
                  />
                </InsetRow>
              ))}
            </InsetRows>
          </InsetGroup>
        )}
        {stale.length > 0 && <InsetGroup title={`已删除的线路 · ${stale.length} 条`} description="对应的节点、链式代理或机场节点已不可用，保存前需要移除。" actions={<Button type="button" size="xs" variant="outline" onClick={() => { setMembers(members.filter((m) => byRef.has(m))); setMemberError(""); }}>全部移除</Button>}>
          <InsetRows>{stale.map((m) => <InsetRow key={m} className="py-2 text-meta text-[var(--weir-ink-3)]">{m.startsWith("chain:") ? "链式代理" : isAirportLine({ ref: m }) ? "机场节点" : "节点"}（编号 {m.split(":")[1]}）</InsetRow>)}</InsetRows>
        </InsetGroup>}
        {full && <small className="text-[var(--weir-ink-3)]">已选满 50 条，取消一条后才能再勾选。</small>}
        {!partitioned.directBuckets.length && !partitioned.chained.length && !partitioned.airport.length && <State empty="没有可选择的节点" />}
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
      <DialogFooter error={conflicted ? "分流配置已有新版本，请关闭弹窗后重试。" : formError}><Button type="button" variant="outline" disabled={saveBusy} onClick={() => void requestClose()}>取消</Button><Button type="submit" disabled={conflicted} busy={saveBusy} busyText={dryRun.previewing ? "正在预演…" : "正在保存"}>{value ? "保存修改" : "创建分组"}</Button></DialogFooter>
    </Form>
  </DialogContent></Dialog>
  {dryRun.dialog}
  </>;
}
