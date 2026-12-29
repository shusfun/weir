import { api } from "../api";
import type { ObjectState } from "../lib/core";
import type { EdgeCandidateState, EdgePoolPolicy } from "../lib/models";
import { useQuery } from "../lib/query";

export interface EdgePool {
  id: number;
  name: string;
  revision: number;
  position: number;
  top_k: number;
  explore_ratio_pct: number;
  min_users: number;
  min_goodput_bps: number;
  auto_promote: boolean;
  auto_quarantine: boolean;
  auto_adopt_probed?: boolean;
  policy: EdgePoolPolicy;
  candidate_count: number;
  active_count: number;
  counts?: Partial<Record<EdgeCandidateState, number>>;
  recommend_retire_count?: number;
  node_count: number;
  edge_only_node_count?: number;
  affected_node_count?: number;
  object_state?: ObjectState;
  created_at?: string;
  updated_at?: string;
}

export function useEdgePools(enabled = true) {
  return useQuery({
    queryKey: ["edge-pools"],
    queryFn: async () => {
      const res = (await api("/admin/edge-pools")) as { edge_pools?: EdgePool[] | null } | null;
      return (res?.edge_pools ?? []) as EdgePool[];
    },
    enabled,
  });
}
