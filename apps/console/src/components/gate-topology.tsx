// VPS 详情里的配置关系图：复用关系视图同一套卡片、连线与详情弹窗组件（不依赖 ReactFlow）。
// 数据源仍为 /admin/gates/:id/topology（含已授权未建凭据用户、三种路由优先级、中转落点与停用态）。
import { useMemo, useState } from "react";
import { useQuery } from "../lib/query";
import { api } from "../api";
import { State } from "./feedback";
import { RelationDetailDialog } from "./relation-detail-dialog";
import { RelationGraph, RelationLegend } from "./relation-graph";
import { buildTopologyRelation, type TopologyResponseDTO } from "./relation-model";

export function GateTopology({
  gateId,
  gateName,
  gateCity,
  online,
  state,
}: {
  gateId: number;
  gateName?: string;
  gateCity?: string;
  online?: boolean;
  state?: string;
}) {
  const [selectedKey, setSelectedKey] = useState<string | null>(null);
  const q = useQuery({
    queryKey: ["topology", gateId],
    queryFn: () => api(`/admin/gates/${gateId}/topology`) as Promise<TopologyResponseDTO>,
  });

  const graph = useMemo(() => {
    if (!q.data) return null;
    return buildTopologyRelation(q.data, {
      id: gateId,
      name: gateName || `VPS #${gateId}`,
      city: gateCity,
      online,
      state,
    });
  }, [q.data, gateId, gateName, gateCity, online, state]);

  if (q.isPending || q.error) {
    return <State loading={q.isPending} error={q.error} onRetry={() => q.refetch()} />;
  }
  if (!graph || (q.data?.nodes ?? []).length === 0) {
    return <small className="text-[var(--weir-ink-3)]">这台 VPS 还没有节点。</small>;
  }

  return (
    <div className="stack gap-[var(--weir-gap-9)]">
      <RelationLegend topology />
      <RelationGraph graph={graph} selectedKey={selectedKey} onSelect={setSelectedKey} compact />
      <RelationDetailDialog
        graph={graph}
        selectedKey={selectedKey}
        onClose={() => setSelectedKey(null)}
      />
    </div>
  );
}
