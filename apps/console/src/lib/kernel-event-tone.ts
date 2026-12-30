// 内核时间线事件色调判定（零运行时依赖，供 node --test 直接导入校验）。
import type { TimelineTone } from "@weir/ui";

export function kernelEventTone(kind?: string): TimelineTone {
  if (kind === "crash" || kind === "hot_users_failed") return "fail";
  // TimelineTone 暂无 warn（黄）色板，降级为重启暂用中性色避免误报红
  if (kind === "stop" || kind === "hot_users_fallback") return "neutral";
  if (kind === "hot_users_succeeded" || kind === "start" || kind === "recover") return "hot";
  return "unknown";
}
