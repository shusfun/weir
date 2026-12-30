// 断线时间线纯展示排序：最新事件排在顶部，缺失或零值时间排在末尾，不改原数组与后端契约。
export function sortKernelEventsDesc<T extends { at?: string | null }>(events: readonly T[]): T[] {
  return events
    .map((event, index) => ({ event, index, time: parseEventTime(event.at) }))
    .sort((a, b) => {
      if (a.time !== null && b.time !== null && a.time !== b.time) {
        return b.time - a.time;
      }
      if (a.time !== null && b.time === null) return -1;
      if (a.time === null && b.time !== null) return 1;
      return b.index - a.index;
    })
    .map((entry) => entry.event);
}

function parseEventTime(raw?: string | null): number | null {
  if (!raw || raw.startsWith("0001")) return null;
  const ms = Date.parse(raw);
  return Number.isFinite(ms) ? ms : null;
}
