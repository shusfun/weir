import { useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Trash2 } from "lucide-react";
import { ActionGroup, Badge, Button, Dialog, DialogContent, DialogDescription, DialogFooter, DialogTitle, Form, FormSection, HealthStrip, InsetGroup, InsetRow, InsetRows, Notice, PageState, SkeletonList, useConfirm, useToast } from "@weir/ui";
import { api, ApiError, clause } from "../api";
import { ExitFields, exitErrorFields, probeText } from "./chain-exit";
import { ExitPinBadge, ExitPinFields, type ExitPinGateOption } from "./exit-pin";
import { State } from "./feedback";
import { WaitText } from "./wait";
import { useFormAction, useRowAction } from "../lib/action";
import { useConsoleContext } from "../lib/console-context";
import { useQuery } from "../lib/query";
import { buildExitPayload, exitInput, exitPinErrorFields, exitTitle, useExitCatalog } from "../lib/exits";
import { pickExitProbe } from "../lib/exit-probe-pick";
import { isLegacyDeletedGroupError } from "../lib/chain-source";
import { buildMemberGateOptions, displayGateName } from "../lib/member-display";
import { healthBucketsByKey, useObjectHealth } from "../lib/objects";
import { objectStatus, type ExitItem, type ExitPinMode, type ExitSpec } from "../lib/core";

import { ObjectContext } from "./object-context";
import { ObjectLink, dataObject, useDialogParam } from "./object-link";
import { BatchProbeDialog } from "./batch-probe-dialog";
import { ExitProbe } from "./exit-probe";

interface ExitDeletePreview {
  preview: string[];
  removes: { type: "node" | "chain" | "route"; id: number; name: string }[];
  blocked_by_exits: number[];
  preview_token: string;
}

export function MyExits({ canSave }: { canSave: boolean }) {
  const client = useQueryClient();
  const confirm = useConfirm();
  const toast = useToast();
  const exits = useExitCatalog(false);
  const gates = useQuery({ queryKey: ["my-gates"], queryFn: async () => (await api("/me/nodes")).items as { gate_id: number; gate_name?: string }[] });
  const gateOptions: ExitPinGateOption[] = buildMemberGateOptions(gates.data ?? []);
  const detail = useDialogParam("exit", exits.data?.items, exits.isSuccess);
  const [creating, setCreating] = useState(false);
  const [preparingId, setPreparingId] = useState<number | null>(null);
  const del = useRowAction<number>({
    refetch: exits.refetch,
    invalidate: [["exits"], ["chains", "/me"]],
  });
  const edit = creating ? "new" : detail.current;
  const setEdit = (value: ExitItem | "new" | null) => {
    setCreating(value === "new");
    if (value && value !== "new") detail.open(value); else detail.close();
  };
  const [probe, setProbe] = useState<{ exit: ExitItem; tab: "single" | "concurrency" } | null>(null);
  const [detailExit, setDetailExit] = useState<ExitItem | null>(null);
  const [batchOpen, setBatchOpen] = useState(false);
  const exitIds = (exits.data?.items ?? []).map((e) => e.id);
  const exitHealth = useObjectHealth("exit", exitIds, { enabled: exitIds.length > 0 });
  const exitHealthMap = healthBucketsByKey(exitHealth.data);
  const probeable = (exits.data?.items ?? []).filter((e) => e.kind !== "blackhole" && e.kind !== "freedom");
  async function removeExit(exit: ExitItem) {
    if (del.isBusy() || preparingId !== null) return;
    const title = exitTitle(exit);
    setPreparingId(exit.id);
    let plan: ExitDeletePreview;
    try {
      plan = (await api(`/me/exits/${exit.id}/delete-preview`)) as ExitDeletePreview;
    } catch (error) {
      toast("无法读取删除影响", { tone: "bad", description: clause(error) });
      return;
    } finally {
      setPreparingId(null);
    }
    if (plan.blocked_by_exits.length > 0) {
      toast("暂时不能删除", {
        tone: "bad",
        description: `要一起删除的对象还被 ${plan.blocked_by_exits.length} 个代理用作出口，请先修改那些代理。`,
      });
      return;
    }
    const ok = await confirm({
      title: `删除落地代理「${title}」？`,
      tone: "danger",
      confirmText: plan.removes.length > 0 ? "确认一并删除" : "删除",
      description: (
        <div className="stack gap-[var(--weir-space-2)]">
          {plan.preview.slice(1).map((line) => <p key={line}>{line}</p>)}
          {plan.removes.length > 0 ? (
            <div className="flex flex-wrap gap-[var(--weir-space-2)]">
              {plan.removes.map((ref) => (
                <Badge key={`${ref.type}:${ref.id}`} variant="soft" tone="neutral" className="max-w-full">
                  {ref.name}
                </Badge>
              ))}
            </div>
          ) : (
            <p>当前没有链式线路或规则引用此落地代理。</p>
          )}
          <p>删除后无法恢复。</p>
        </div>
      ),
    });
    if (!ok) return;
    await del.run(
      exit.id,
      () => api(`/me/exits/${exit.id}`, "DELETE", { preview_token: plan.preview_token }),
      "已删除",
      { detail: () => (plan.removes.length > 0 ? `已一并删除 ${plan.removes.length} 个引用对象` : undefined) },
    );
    await client.invalidateQueries({ queryKey: ["proxy", "/me"] });
  }
  useConsoleContext({ list: { total: exits.data?.items.length ?? 0, items: (exits.data?.items ?? []).slice(0, 20).map(e => ({ type: "exit", id: e.id, name: exitTitle(e) })) } });
  if (exits.error instanceof ApiError && exits.error.status === 403) return <PageState kind="forbidden" title="无权管理代理资料" detail={exits.error.message} />;
  return (
    <InsetGroup
      title="我的落地代理"
      description={canSave ? "先保存地址和凭据。在节点里使用时，才由那台 VPS 验证。" : "管理员已关闭自建链式线路。你仍可查看已有资料。"}
      actions={(canSave || probeable.length > 0) && (
        <div className="flex flex-wrap gap-2">
          {probeable.length > 0 && <Button size="sm" variant="outline" onClick={() => setBatchOpen(true)}>批量实测</Button>}
          {canSave && <Button size="sm" onClick={() => setEdit("new")}>添加落地代理</Button>}
        </div>
      )}
    >
      {!exits.data ? <State loading={exits.isPending} error={exits.error} onRetry={() => exits.refetch()} skeleton={<SkeletonList rows={2} lines={2} className="stack" />} /> : exits.data.items.length === 0 ? <State empty="还没有自己的代理" /> : (
        <InsetRows>
          {exits.data.items.map((e) => {
            const latestProbe = pickExitProbe(e);
            const legacyReason = [e.object_state?.reason, ...(e.uses ?? []).map((u) => u.reason)].find((r) => isLegacyDeletedGroupError(r));
            return (
              <InsetRow key={e.id} className="flex flex-wrap items-center justify-between gap-3" {...dataObject({ type: "exit", id: e.id })}>
                <div className="min-w-0 flex-1 basis-[221px] space-y-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <strong>{canSave ? <ObjectLink to={{ type: "exit", id: e.id, name: exitTitle(e) }} href={`/my/exits?exit=${e.id}`} /> : exitTitle(e)}</strong>
                    <ExitPinBadge exit={e} />
                    <Badge variant="soft" tone={e.udp === "supported" ? "ok" : e.udp === "unsupported" ? "warn" : "neutral"}>
                      {e.udp === "supported" ? "支持 UDP" : e.udp === "unsupported" ? "仅 TCP" : "UDP 未知"}
                    </Badge>
                    <HealthStrip
                      buckets={exitHealthMap.get(String(e.id)) ?? null}
                      bucketsFrom={exitHealth.data?.buckets_from}
                      label={`${exitTitle(e)} 近 24 小时健康`}
                    />
                    {exitHealth.isError && <Badge variant="soft" tone="neutral">健康未知</Badge>}
                  </div>
                  {legacyReason ? (
                    <div className="text-meta text-[var(--weir-bad-ink)] break-words">{legacyReason}</div>
                  ) : (
                    <div className="text-meta text-[var(--weir-ink-3)] break-words">
                      {latestProbe ? probeText(latestProbe) : objectStatus(e.object_state)[2]}
                    </div>
                  )}
                  {(e.uses ?? []).length > 0 && (
                    <div className="flex flex-wrap gap-1.5 pt-0.5">
                      {(e.uses ?? []).map((use, i) => {
                        const useProbe = pickExitProbe({ probe: use.probe });
                        return (
                        <Badge key={use.id ?? `use-${i}`} variant="soft" tone={use.status === "applied" ? "ok" : use.status === "kept" ? "warn" : "neutral"}>
                          {displayGateName(use.name)} · {use.status === "applied" ? "已生效" : use.status === "kept" ? "保留原配置" : "待验证"}{useProbe ? ` · ${probeText(useProbe)}` : ""}
                        </Badge>
                        );
                      })}
                    </div>
                  )}
                </div>
                <ActionGroup wrap={false} className="max-sm:flex-wrap">
                  <Button size="sm" variant="ghost" onClick={() => setDetailExit(e)}>详情</Button>
                  {canSave && <Button size="sm" variant="outline" onClick={() => setEdit(e)}>{legacyReason ? "重新选择" : e.pin_mode === "pending_rebind" ? "重新绑定" : "编辑"}</Button>}
                  <Button size="sm" variant="ghost" onClick={() => setProbe({ exit: e, tab: "single" })}>实测</Button>
                  <Button size="sm" variant="ghost" onClick={() => setProbe({ exit: e, tab: "concurrency" })}>并发</Button>
                  <Button
                    size="icon-sm"
                    variant="ghost"
                    title="删除落地代理"
                    aria-label={`删除 ${exitTitle(e)}`}
                    disabled={del.isBusy() || preparingId !== null}
                    busy={preparingId === e.id || del.isBusy(e.id)}
                    onClick={() => void removeExit(e)}
                  >
                    <Trash2 aria-hidden />
                  </Button>
                </ActionGroup>
              </InsetRow>
            );
          })}
        </InsetRows>
      )}
      {canSave && edit && (
        <MyExitEditor
          key={edit === "new" ? "new" : edit.id}
          value={edit}
          gates={gateOptions}
          gatesLoading={gates.isPending}
          gatesError={gates.error}
          retryGates={() => void gates.refetch()}
          close={() => setEdit(null)}
          saved={() => { setEdit(null); void exits.refetch(); }}
        />
      )}
      {detailExit && (
        <Dialog open onOpenChange={(o) => !o && setDetailExit(null)}>
          <DialogContent size="lg">
            <DialogTitle>{exitTitle(detailExit)}</DialogTitle>
            <DialogDescription>查看该落地代理的关系、可达性与近 24 小时记录。</DialogDescription>
            <ObjectContext type="exit" objectKey={detailExit.id} />
          </DialogContent>
        </Dialog>
      )}
      {probe && <ExitProbe exit={probe.exit} initialTab={probe.tab} base="/me" loading={gates.isPending} error={gates.error} retry={() => void gates.refetch()} gates={gateOptions} close={() => setProbe(null)} saved={() => void exits.refetch()} />}
      {batchOpen && <BatchProbeDialog kind="exit" role="user" gates={gateOptions} close={() => setBatchOpen(false)} onFinished={() => void exits.refetch()} />}
    </InsetGroup>
  );
}

function MyExitEditor({
  value,
  gates,
  gatesLoading,
  gatesError,
  retryGates,
  close,
  saved,
}: {
  value: ExitItem | "new";
  gates: ExitPinGateOption[];
  gatesLoading: boolean;
  gatesError: unknown;
  retryGates: () => void;
  close: () => void;
  saved: () => void;
}) {
  const old = value === "new" ? undefined : value;
  const [spec, setSpec] = useState<ExitSpec>(old ? exitInput(old) : { kind: "socks5" });
  const [pinMode, setPinMode] = useState<ExitPinMode>(old?.pin_mode || "unrestricted");
  const [pinnedGateId, setPinnedGateId] = useState<number | null>(old?.pinned_gate_id ?? null);
  const [needsOfflineConfirm, setNeedsOfflineConfirm] = useState(false);
  const [confirmOffline, setConfirmOffline] = useState(false);
  const [applications, setApplications] = useState<ExitItem["applications"]>();
  const supportsPin = spec.kind !== "freedom" && spec.kind !== "blackhole";
  const save = useFormAction(async (track) => {
    const payload = buildExitPayload({
      old,
      spec,
      supportsPin,
      pinMode,
      pinnedGateId,
      confirmOffline,
    });
    return api(old ? `/me/exits/${old.id}` : "/me/exits", old ? "PATCH" : "POST", payload, track);
  }, {
    fields: {
      ...exitErrorFields(spec.kind),
      invalid_remark: "remark",
      ...exitPinErrorFields,
    },
    invalidate: [["exits"]],
    onError: (err) => {
      if (err instanceof ApiError && err.code === "exit_pin_confirm_offline") {
        setNeedsOfflineConfirm(true);
      }
    },
    onSuccess: (result: ExitItem) => { setApplications(result.applications); if (!result.applications?.some(item => item.status !== "applied")) saved(); },
  });
  useConsoleContext({ dialog: { title: old ? "编辑代理" : "添加代理" } });
  return <Dialog open onOpenChange={(o) => !o && !save.busy && close()}><DialogContent size="lg"><DialogTitle>{old ? "编辑代理" : "添加代理"}</DialogTitle><DialogDescription>只保存资料，不要求先选 VPS，也不要求先测通。</DialogDescription>{old && <ObjectContext type="exit" objectKey={old.id} compact />}<Form busy={save.busy} errors={save.errors} onSubmit={() => void save.submit()}><ExitFields value={spec} onChange={setSpec} admin={false} sourcePath="/me/chain-sources" nodes={[]} nodeHint="另一台 VPS 的节点在新建链式时选择" savedSecrets={old ? { password: old.has_password, link: old.has_link } : undefined} />
    {supportsPin && (
      <FormSection title="单源入口锁定">
        <ExitPinFields
          pinMode={pinMode}
          pinnedGateId={pinnedGateId}
          pinnedGateName={old?.pinned_gate_name}
          gates={gates}
          gatesLoading={gatesLoading}
          gatesError={gatesError}
          onRetryGates={retryGates}
          onChange={(mode, gid) => {
            setPinMode(mode);
            setPinnedGateId(gid);
            setNeedsOfflineConfirm(false);
            setConfirmOffline(false);
          }}
          needsOfflineConfirm={needsOfflineConfirm}
          confirmOffline={confirmOffline}
          onConfirmOffline={setConfirmOffline}
          disabled={save.busy}
        />
      </FormSection>
    )}
    {applications?.length ? <Notice>{applications.map(item => `${displayGateName(item.name)}：${item.status === "applied" ? "已替换" : item.status === "waiting" ? "等待重试" : item.status === "kept" ? "保留原配置" : "未应用"}${item.reason ? `，${item.reason}` : ""}`).join("；")}</Notice> : null}<DialogFooter error={save.error} status={<WaitText wait={save.wait} />}><Button type="button" variant="ghost" onClick={close} disabled={save.busy}>取消</Button><Button type="submit" busy={save.busy} busyText="正在保存…">保存</Button></DialogFooter></Form></DialogContent></Dialog>;
}
