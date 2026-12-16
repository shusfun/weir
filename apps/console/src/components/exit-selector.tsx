import { ExitSummary, NodeSummary } from "./node-summary";
import { useEffect, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Badge, Button, ChoiceCard, Field, Input, Notice, Radio, RadioGroup, Segmented, Select, SelectContent, SelectItem, SelectTrigger, SelectValue, useToast } from "@weir/ui";
import { api } from "../api";
import { exitAllowedOnGate, exitChoices, exitTitle, useExitCatalog } from "../lib/exits";
import { ExitFields } from "./chain-exit";
import { State } from "./feedback";

type TopMode = "direct" | "relay" | "external";

export function ExitSelector(props: Parameters<typeof ExitFields>[0] & { gateId: number; exitId?: number; onExitId: (id: number | undefined) => void; ownerUserId?: number }) {
  const { gateId, exitId, onExitId, ownerUserId, ...fields } = props;
  const client = useQueryClient();
  const toast = useToast();
  const exits = useExitCatalog(fields.admin || !!ownerUserId);
  const ownerFilter = ownerUserId ?? (fields.admin ? null : undefined);
  const items = exitChoices(exits.data?.items ?? [], gateId, ownerFilter);
  const hiddenPinnedCount = (exits.data?.items ?? []).filter((e) =>
    e.kind !== "freedom" && e.kind !== "blackhole"
    && (ownerFilter === undefined || e.owner_user_id === ownerFilter)
    && !exitAllowedOnGate(e, gateId)
  ).length;
  const currentSaved = exitId ? items.find((e) => e.id === exitId) : undefined;
  const savedNodeExits = items.filter((e) => e.kind === "node" && typeof e.node_id === "number");
  const externalSaved = items.filter((e) => e.kind !== "freedom" && e.kind !== "blackhole" && e.kind !== "node");

  const deriveMode = (): TopMode => {
    if (currentSaved) {
      if (currentSaved.kind === "freedom") return "direct";
      if (currentSaved.kind === "node") return "relay";
      return "external";
    }
    if (exitId) return "external";
    if (fields.value.kind === "node") return "relay";
    if (fields.value.kind === "freedom") return fields.admin ? "direct" : "external";
    return "external";
  };

  const [mode, setMode] = useState<TopMode>(deriveMode);
  const [extSource, setExtSource] = useState<"saved" | "new">(exitId && currentSaved?.kind !== "freedom" && currentSaved?.kind !== "node" ? "saved" : "new");
  const [relayRemarkDraft, setRelayRemarkDraft] = useState<string | null>(null);
  const [savingRemark, setSavingRemark] = useState(false);

  // 编辑已有节点时，目录异步加载完校正一次初始模式（不改表单值，不触发未保存提示）
  useEffect(() => {
    if (!currentSaved) return;
    if (currentSaved.kind === "freedom") setMode("direct");
    else if (currentSaved.kind === "node") setMode("relay");
    else {
      setMode("external");
      setExtSource("saved");
    }
  }, [currentSaved?.id, currentSaved?.kind]);

  useEffect(() => {
    setRelayRemarkDraft(null);
  }, [currentSaved?.id]);

  const applyRelayNode = (targetNodeId: number | undefined) => {
    const matched = targetNodeId ? savedNodeExits.find((e) => e.node_id === targetNodeId) : undefined;
    setRelayRemarkDraft(null);
    if (matched) {
      onExitId(matched.id);
      fields.onChange({ kind: "node", node_id: targetNodeId, remark: matched.remark ?? "" });
    } else {
      onExitId(undefined);
      fields.onChange({ kind: "node", node_id: targetNodeId, remark: fields.value.remark });
    }
  };

  const selectMode = (next: TopMode) => {
    setMode(next);
    if (next === "direct") {
      setRelayRemarkDraft(null);
      onExitId(undefined);
      fields.onChange({ kind: "freedom" });
      return;
    }
    if (next === "relay") {
      const preferredNodeId =
        (currentSaved?.kind === "node" ? currentSaved.node_id : undefined) ??
        fields.value.node_id ??
        fields.nodes[0]?.id;
      applyRelayNode(preferredNodeId);
      return;
    }
    setRelayRemarkDraft(null);
    if (externalSaved.length > 0) {
      setExtSource("saved");
      onExitId(externalSaved[0].id);
    } else {
      setExtSource("new");
      onExitId(undefined);
      if (fields.value.kind === "freedom" || fields.value.kind === "node") {
        fields.onChange({ kind: "socks5", remark: fields.value.remark });
      }
    }
  };

  const selectedRelayNodeId = currentSaved?.kind === "node" ? currentSaved.node_id : fields.value.node_id;
  const displayedRelayRemark =
    currentSaved?.kind === "node"
      ? (relayRemarkDraft ?? currentSaved.remark ?? "")
      : (fields.value.remark ?? "");
  const relayRemarkDirty =
    currentSaved?.kind === "node" &&
    relayRemarkDraft !== null &&
    relayRemarkDraft.trim() !== (currentSaved.remark ?? "").trim();

  const saveInlineRelayRemark = async () => {
    if (!currentSaved || currentSaved.kind !== "node" || savingRemark) return;
    setSavingRemark(true);
    try {
      const nextRemark = displayedRelayRemark.trim();
      await api(`${fields.admin ? "/admin/exits" : "/me/exits"}/${currentSaved.id}`, "PATCH", { remark: nextRemark });
      setRelayRemarkDraft(null);
      fields.onChange({ kind: "node", node_id: selectedRelayNodeId, remark: nextRemark });
      await Promise.all([
        client.invalidateQueries({ queryKey: ["exits"] }),
        client.invalidateQueries({ queryKey: ["nodes"] }),
      ]);
      toast("落地代理备注已更新", { tone: "ok" });
    } catch (err) {
      toast("更新备注失败", { tone: "bad", description: err instanceof Error ? err.message : String(err) });
    } finally {
      setSavingRemark(false);
    }
  };

  const modeCards: [TopMode, string, string][] = [
    ...(fields.admin ? [["direct", "直接出站", "从当前 VPS 直接访问目标网站"] as [TopMode, string, string]] : []),
    ["relay", "经另一台 VPS 中转", "转发给其他 VPS 节点落地（套娃中转）"],
    ["external", "经外部代理或链接", "复用已存出口，或填 SOCKS5 / 节点链接 / 订阅源"],
  ];

  return (
    <div className="stack">
      <Field label="出口方式">
        <RadioGroup aria-label="出口方式" value={mode} onValueChange={(v) => selectMode(String(v) as TopMode)} className={`grid gap-2 ${modeCards.length === 3 ? "sm:grid-cols-3" : "sm:grid-cols-2"}`}>
          {modeCards.map(([v, title, desc]) => (
            <ChoiceCard key={v} selected={mode === v} render={<label />} className="min-w-0">
              <span className="flex items-center gap-2">
                <Radio value={v} />
                <strong className="truncate">{title}</strong>
              </span>
              <small className="text-[var(--weir-ink-3)]">{desc}</small>
            </ChoiceCard>
          ))}
        </RadioGroup>
      </Field>

      {mode === "relay" && (
        fields.nodesLoading || fields.nodesError ? (
          <State loading={fields.nodesLoading} error={fields.nodesError} onRetry={fields.onRetryNodes} />
        ) : fields.nodes.length === 0 ? (
          <State empty="没有可作落地的其他 VPS 节点" detail={fields.nodeHint} />
        ) : (
          <div className="stack">
            <Field label="落地 VPS 节点" name="exitNode" required>
              <Select
                required
                value={selectedRelayNodeId ? String(selectedRelayNodeId) : ""}
                onValueChange={(v) => applyRelayNode(Number(v))}
              >
                <SelectTrigger>
                  <SelectValue>
                    {fields.nodes.find((n) => n.id === selectedRelayNodeId)
                      ? <NodeSummary node={fields.nodes.find((n) => n.id === selectedRelayNodeId)!} compact />
                      : "请选择另一台 VPS 上的节点"}
                  </SelectValue>
                </SelectTrigger>
                <SelectContent>
                  {fields.nodes.map((n) => {
                    const reused = savedNodeExits.find((e) => e.node_id === n.id);
                    return (
                      <SelectItem key={n.id} value={String(n.id)}>
                        <span className="flex items-center gap-2">
                          <NodeSummary node={n} />
                          {reused && <Badge variant="soft" tone="info">已存出口</Badge>}
                        </span>
                      </SelectItem>
                    );
                  })}
                </SelectContent>
              </Select>
            </Field>
            {currentSaved?.kind === "node" && (
              <small className="text-[var(--weir-ink-3)]">
                复用已有节点出口「{exitTitle(currentSaved)}」（#{currentSaved.id}）；原地修改备注不会新建重复出口。
              </small>
            )}
            <Field label="备注（可选）" name="remark" hint="会显示在订阅的节点名里">
              <div className="flex flex-wrap items-center gap-2">
                <Input
                  className="min-w-0 flex-1"
                  maxLength={100}
                  value={displayedRelayRemark}
                  onChange={(e) => {
                    const nextRemark = e.target.value;
                    if (currentSaved?.kind === "node") {
                      // 保留 exitId 不清空，避免拆出重复 kind=node 出口记录
                      setRelayRemarkDraft(nextRemark);
                      fields.onChange({ kind: "node", node_id: selectedRelayNodeId, remark: nextRemark });
                    } else {
                      fields.onChange({ kind: "node", node_id: selectedRelayNodeId, remark: nextRemark });
                    }
                  }}
                />
                {relayRemarkDirty && (
                  <Button
                    type="button"
                    size="sm"
                    variant="outline"
                    busy={savingRemark}
                    busyText="正在保存…"
                    onClick={() => void saveInlineRelayRemark()}
                  >
                    保存备注
                  </Button>
                )}
              </div>
            </Field>
            <Notice role="status">由入口 VPS 实测连通后生效；用户流量只在入口计量一次。</Notice>
          </div>
        )
      )}

      {mode === "external" && (
        <div className="stack">
          {externalSaved.length > 0 && (
            <div className="flex flex-wrap items-center justify-between gap-2">
              <Segmented
                aria-label="代理来源"
                size="sm"
                value={extSource}
                onValueChange={(v) => {
                  const next = v as "saved" | "new";
                  setExtSource(next);
                  if (next === "saved") {
                    onExitId(externalSaved[0]?.id);
                  } else {
                    onExitId(undefined);
                    if (fields.value.kind === "freedom" || fields.value.kind === "node") {
                      fields.onChange({ kind: "socks5", remark: fields.value.remark });
                    }
                  }
                }}
                options={[["saved", `复用已存代理（${externalSaved.length}）`], ["new", "新填一个"]] as const}
              />
            </div>
          )}
          {extSource === "saved" && externalSaved.length > 0 ? (
            <Field label="已存代理" name="exit_id" required>
              <Select required value={exitId ? String(exitId) : ""} onValueChange={(v) => onExitId(Number(v))}>
                <SelectTrigger>
                  <SelectValue>
                    {externalSaved.find((e) => e.id === exitId)
                      ? <ExitSummary exit={externalSaved.find((e) => e.id === exitId)!} />
                      : "请选择出口"}
                  </SelectValue>
                </SelectTrigger>
                <SelectContent>
                  {externalSaved.map((e) => (
                    <SelectItem key={e.id} value={String(e.id)}><ExitSummary exit={e} expanded /></SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </Field>
          ) : (
            <ExitFields {...fields} hideNodeOption />
          )}
          {hiddenPinnedCount > 0 && (
            <small className="text-[var(--weir-ink-3)]">已隐藏 {hiddenPinnedCount} 条待重绑或单源锁定在其他 VPS 的出口，可在代理管理中重新绑定。</small>
          )}
        </div>
      )}
    </div>
  );
}
