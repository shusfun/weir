export type ClientPlatform = "macos" | "windows" | "linux" | "ios" | "android";
export type ClientFormat = "mihomo" | "singbox";

export interface ClientOperator {
  asn: number;
  org: string;
}

export interface ClientPushState {
  last_push_at: string | null;
  last_pull_at: string | null;
  pulled_digest: string | null;
  center_digest: string | null;
  behind: boolean | null;
}

export interface ClientDeviceView {
  id: number;
  name: string;
  platform: ClientPlatform | string;
  format: ClientFormat | string | null;
  user_id?: number;
  user_name?: string;
  link_id: number;
  link_name: string;
  created_at: string;
  revoked_at: string | null;
  online: boolean;
  last_seen_at: string | null;
  operator: ClientOperator | null;
  push: ClientPushState | null;
}

export interface ClientDevicesReply {
  devices: ClientDeviceView[];
}

export interface PairCodeReply {
  code: string;
  expires_at: string;
  link_id: number;
}

export type DiagnoseActionName = "refetch_config" | "speedtest_line" | "report_errors";
export type DiagnoseStatus = "pending" | "done" | "expired";

export interface DiagnoseErrorDigest {
  stage: string;
  code: string;
  count: number;
  last_at: string;
}

export interface DiagnoseResult {
  id: string;
  action: DiagnoseActionName | string;
  ok: boolean;
  latency_ms?: number | null;
  errors?: DiagnoseErrorDigest[];
}

export interface DiagnoseView {
  id: string;
  action: DiagnoseActionName | string;
  line?: string;
  requested_at: string;
  status: DiagnoseStatus | string;
  result: DiagnoseResult | null;
}

export interface ClientDeviceDetailReply extends ClientDeviceView {
  diagnose: DiagnoseView | null;
}

export interface DiagnoseSubmitReply {
  id: string;
}

export type QualityHours = 1 | 6 | 24 | 168;

export interface QualityRow {
  asn: number | null;
  org: string | null;
  line: string;
  devices: number;
  attempts: number;
  successes: number;
  drops: number;
  success_rate: number | null;
  p50_ms: number | null;
  p90_ms: number | null;
  p90_over?: boolean;
  insufficient: boolean;
}

export interface QualityView {
  hours: number;
  min_samples: number;
  rows: QualityRow[];
}

export interface OperatorQualityGroup {
  key: string;
  asn: number | null;
  org: string | null;
  heading: string;
  rows: QualityRow[];
}

export interface PushLabelMeta {
  label: "已同步" | "落后" | "未知";
  tone: "ok" | "warn" | "neutral";
}

export interface QualityCellDisplay {
  successRate: string;
  p50: string;
  p90: string;
  insufficient: boolean;
}
