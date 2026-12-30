// 关系视图 SSE 数据流状态与文案唯一真源（独立于顶栏控制台事件流 /api/v1/me/events）。
export type LinkMapStreamState = "connecting" | "live" | "reconnecting" | "disconnected";
export type LinkMapStreamRange = "live" | "1h" | "24h";

export const LINKMAP_STREAM_LABELS: Record<LinkMapStreamState, string> = {
  connecting: "关系视图数据流连接中",
  live: "关系视图数据流正常",
  reconnecting: "关系视图数据流重连中",
  disconnected: "关系视图数据流中断",
};

export const LINKMAP_STREAM_DISCONNECTED = LINKMAP_STREAM_LABELS.disconnected;

export interface LinkMapStreamSnapshot {
  connected: boolean;
  streamState: LinkMapStreamState;
}

export function resolveLinkMapStreamState(store: LinkMapStreamSnapshot): LinkMapStreamState {
  if (store.connected) return "live";
  return store.streamState === "live" ? "disconnected" : store.streamState;
}

export function linkMapStreamStatusText(
  range: LinkMapStreamRange,
  stateOrConnected: LinkMapStreamState | boolean,
): string {
  if (range !== "live") return "关系视图当前为历史窗口，未开启实时数据流";
  const state: LinkMapStreamState =
    typeof stateOrConnected === "boolean"
      ? stateOrConnected
        ? "live"
        : "disconnected"
      : stateOrConnected;
  return LINKMAP_STREAM_LABELS[state];
}
