export type LayaTargetStatus =
  | "active"
  | "ready"
  | "stopped"
  | "prepared"
  | "deploying"
  | "can_deploy"
  | "ineligible"
  | "unknown";

export interface LayaTarget {
  id: string;
  mode: "center" | "gate";
  gate_id?: number;
  name: string;
  host?: string;
  online: boolean;
  arch?: string;
  mem_total?: number;
  disk_free?: number;
  status: LayaTargetStatus;
  status_label: string;
  reason?: string;
  can_activate: boolean;
  can_deploy: boolean;
  active: boolean;
  selected: boolean;
  deployed: boolean;
  prepared: boolean;
  version?: string;
  model?: string;
  endpoint?: string;
}

export interface LayaTargetsResponse {
  targets: LayaTarget[];
  active_id?: string;
  external?: { url: string; model: string; enabled: boolean } | null;
}

export function layaTargetTone(status: LayaTargetStatus): "ok" | "warn" | "bad" | "neutral" {
  switch (status) {
    case "active":
      return "ok";
    case "ready":
    case "stopped":
    case "prepared":
    case "deploying":
      return "warn";
    case "ineligible":
      return "neutral";
    default:
      return "neutral";
  }
}
