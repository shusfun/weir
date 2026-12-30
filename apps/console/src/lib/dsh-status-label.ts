// 任务状态与 dsh 状态中文标签映射（零运行时依赖，供 node --test 直接导入校验）。
export const taskStatus: Record<string, string> = {
  pending: "等待执行",
  leased: "执行中",
  cancelling: "取消中",
  cancelled: "已取消",
  timed_out: "已超时",
  timeout: "已超时",
  succeeded: "已完成",
  failed: "失败",
  unknown: "未知",
  expired: "已过期",
};

// blocked：判断模型未判定需要分析（结论 unknown 或置信度低于阈值，code judge_not_actionable），未派发给 dsh
export const dshStatusLabel: Record<string, string> = {
  ...taskStatus,
  running: "分析中",
  queued: "等待分析",
  not_requested: "未调用",
  not_applicable: "不调用 dsh",
  paused: "已暂停",
  blocked: "已拦下",
};
