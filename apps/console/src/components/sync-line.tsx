// 节点、代理、链式代理改动后，中心在后台把凭据合并下发到 VPS。这一行如实告诉人「还有没下发完的改动」或失败原因，
// 下发完成后不占位置；仅离线待同步时仅低干扰静态标注，不触发 2 秒高频保底轮询。
import { api } from "../api";
import { useLiveRefetch, useQuery } from "../lib/query";

type OfflinePendingGate = { id: number; name: string; last_seen_at?: string | null };
type SyncStatus = {
  pending?: boolean;
  requested?: number;
  done?: number;
  running?: boolean;
  last_error?: string;
  gates_pending?: number;
  gates_offline_pending?: number;
  offline_pending_gates?: OfflinePendingGate[];
  gates_failed?: number;
};

const preparing = (status: SyncStatus) => status.pending ?? ((status.requested ?? 0) > (status.done ?? 0));

export function SyncLine({ admin = true }: { admin?: boolean }) {
  const refetchInterval = useLiveRefetch<SyncStatus>(
    (query) =>
      query.state.data && (preparing(query.state.data) || (query.state.data.gates_pending ?? 0) > 0)
        ? 2000
        : 15_000,
    60_000,
  );
  const q = useQuery({
    queryKey: ["sync-status", admin],
    queryFn: () => api(admin ? "/admin/sync-status" : "/me/sync-status") as Promise<SyncStatus>,
    refetchInterval,
  });
  const s = q.data;
  if (q.error) return <span className="text-meta text-[var(--weir-warn-ink)]">下发状态未知</span>;
  if (!s) return null;
  if (s.last_error && !s.running) return <span className="text-meta text-[var(--weir-bad-ink)]" role="status">配置同步失败，正在重试</span>;
  if (s.gates_failed) return <span className="text-meta text-[var(--weir-bad-ink)]" role="status">{s.gates_failed} 台 VPS 应用配置失败</span>;
  if (preparing(s)) return <span className="text-meta text-[var(--weir-ink-3)]" role="status">改动已保存，正在准备下发</span>;
  if (s.gates_pending && s.gates_pending > 0) {
    return <span className="text-meta text-[var(--weir-ink-3)]" role="status">等待 {s.gates_pending} 台在线 VPS 应用配置</span>;
  }
  if (s.gates_offline_pending && s.gates_offline_pending > 0) {
    const names = s.offline_pending_gates?.map((g) => g.name).filter(Boolean).join("、");
    return (
      <span className="text-meta text-[var(--weir-ink-3)]" title={names || undefined}>
        {s.gates_offline_pending} 台离线 VPS 待重连同步
      </span>
    );
  }
  return null;
}
