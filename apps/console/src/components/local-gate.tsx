import { useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import { Badge, Button, Notice, StatusLamp, useConfirm } from "@weir/ui";
import { api } from "../api";
import { useLiveRefetch, useQuery } from "../lib/query";
import { State } from "./feedback";
import { useConsoleContext } from "../lib/console-context";
import { HostOperation, type RootOperation } from "./host-operation";
import { objectHref } from "../lib/objects";

type LocalGate = { state: string; reason: string; gate_id: number; can_enable: boolean; operation?: RootOperation };
const labels: Record<string, string> = {
  enabled: "已启用",
  disabled: "未启用",
  retired: "已移除",
  pending: "等待本机执行端上线",
  conflict: "身份冲突",
  unknown: "未知",
  unavailable: "此环境不支持",
};

export function LocalGateControl() {
  const client = useQueryClient();
  const localInterval = useLiveRefetch(5000, 60_000);
  const q = useQuery({ queryKey: ["local-gate"], queryFn: () => api("/admin/center/local-gate") as Promise<LocalGate>, refetchInterval: localInterval });
  const confirm = useConfirm();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  useConsoleContext({
    object: {
      type: "gate",
      id: q.data && q.data.state !== "retired" && q.data.state !== "conflict" ? (q.data.gate_id || undefined) : undefined,
      name: "中心本机执行端",
    },
  });

  async function enable() {
    setBusy(true);
    setError("");
    try {
      const preview = await api("/admin/center/local-gate/preview", "POST");
      if (!preview.id) {
        void q.refetch();
        return;
      }
      const isRetired = q.data?.state === "retired";
      if (
        !(await confirm({
          title: isRetired ? "重新启用中心本机节点能力？" : "启用中心本机节点能力？",
          description: "中心将短暂重启，扩展为「中心＋本机执行端」，仍可管理远程 VPS。中心配置、订阅令牌和已有设备身份会保留。",
          confirmText: isRetired ? "确认重新启用" : "确认启用",
        }))
      ) {
        return;
      }
      await api(`/admin/center/local-gate/${preview.id}/confirm`, "POST");
      void q.refetch();
      void client.invalidateQueries({ queryKey: ["gates"] });
    } catch (e) {
      setError(e instanceof Error ? e.message : "启用未完成");
    } finally {
      setBusy(false);
    }
  }

  const d = q.data;
  if (!d) return <State loading={q.isPending} error={q.error} onRetry={() => q.refetch()} />;
  const running = d.operation && !["done", "failed"].includes(d.operation.state);
  const tone =
    d.state === "enabled"
      ? "ok"
      : d.state === "conflict"
        ? "bad"
        : d.state === "retired" || d.state === "pending"
          ? "warn"
          : "neutral";

  return (
    <div className="stack">
      <div className="flex flex-wrap items-center gap-2">
        <span>{d.state === "enabled" ? "中心＋本机执行端" : "中心本机执行端"}</span>
        <Badge variant="status" tone={tone}>
          <StatusLamp size="sm" tone={tone === "neutral" ? "unknown" : tone} />
          {labels[d.state] ?? "未知"}
        </Badge>
      </div>
      <small>中心仍可统一管理远程 VPS。</small>
      {d.state === "retired" && (
        <Notice tone="info">
          此机器上的本机执行端曾被移除或删除。{d.reason || "点击下方「重新启用本机执行端」即可重新生成本机身份并恢复节点能力。"}
        </Notice>
      )}
      {d.state === "conflict" && (
        <Notice tone="bad">
          {d.reason || "检测到本机执行端身份冲突，请核对本机设备状态后重试。"}
        </Notice>
      )}
      {d.state !== "retired" && d.state !== "conflict" && d.reason && <small>{d.reason}</small>}
      <div className="actions">
        {d.can_enable && (
          <Button size="sm" variant="outline" disabled={busy || !!running} busy={busy} onClick={() => void enable()}>
            {d.state === "pending" ? "检查并恢复本机执行端" : d.state === "retired" ? "重新启用本机执行端" : "启用本机节点能力"}
          </Button>
        )}
        {d.gate_id > 0 && d.state !== "retired" && d.state !== "conflict" && (
          <>
            <Button size="sm" variant="outline" render={<Link to={objectHref({ type: "gate", id: d.gate_id })} />}>本机 VPS 与组件</Button>
            <Button size="sm" disabled={d.state !== "enabled"} render={<Link to={`/gates?new=${d.gate_id}`} />}>创建本机节点</Button>
          </>
        )}
        <Button size="sm" variant="ghost" render={<Link to="/system?tab=ai&setting=laya&host=center" />}>管理 Laya</Button>
      </div>
      {d.operation && <HostOperation operation={d.operation} />}
      {error && <Notice tone="bad">{error}</Notice>}
    </div>
  );
}
