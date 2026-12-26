// 审计记录的展示规则：结果串翻成中文、区分发起方。页面与测试共用，不依赖 React。

export const resultLabels: Record<string, string> = {
  all: "全部结果",
  ok: "成功",
  denied: "拒绝",
  failed: "失败",
  queued: "已排队",
};

// 结果串里「键=值」附加信息的中文名；没登记的键不在正文里猜，只留在详情的原始记录
const resultExtras: Record<string, string> = { chains: "链式代理", nodes: "节点", users: "用户", links: "链接", gates: "VPS", count: "数量", version: "版本", attempts: "尝试次数" };

// 把「ok chains=0」翻成 { label: "成功", extras: ["链式代理 0"] }
export function describeResult(result: string, formatText?: (text: string) => string) {
  const [code = "", ...rest] = result.split(" ").filter(Boolean);
  const extras = rest.flatMap((piece) => {
    const [key, value] = piece.split("=");
    if (value === undefined || !resultExtras[key]) return [];
    const displayValue = formatText ? formatText(value) : value;
    return [`${resultExtras[key]} ${displayValue}`];
  });
  const label = code === "all" ? "其他结果" : resultLabels[code] ?? (code ? "其他结果" : "未记录");
  return { label: formatText ? formatText(label) : label, extras };
}

// 列表结果列用人话描述动作结果，避免只出现光秃秃的「成功」。
export function describeAuditOutcome(action: string, result: string, formatText?: (text: string) => string): string {
  const [code = ""] = result.split(" ").filter(Boolean);
  const desc = describeResult(result, formatText);
  if (code === "ok") {
    let base = "已完成";
    if (/(^|\.)(login|signin|auth)\b/.test(action)) base = "登录通过";
    else if (/(^|\.)(logout|signout)\b/.test(action)) base = "已退出";
    else if (/(^|\.)(delete|remove|purge|revoke)\b/.test(action)) base = "已移除";
    else if (/(^|\.)(create|add|import)\b/.test(action)) base = "已创建";
    else if (action.endsWith(".restart") || action === "gate.kernel.restart") base = "已下发重启";
    else if (/(^|\.)(test|probe|verify|check)\b/.test(action)) base = "实测通过";
    else if (/(^|\.)(update|put|patch|save|set|apply)\b/.test(action)) base = "已生效";
    const text = desc.extras.length > 0 ? `${base} · ${desc.extras.join("、")}` : base;
    return formatText ? formatText(text) : text;
  }
  if (code === "denied") return formatText ? formatText("已拦截") : "已拦截";
  if (code === "failed") return formatText ? formatText("执行失败") : "执行失败";
  if (code === "queued") {
    const text = desc.extras.length > 0 ? `已排队 · ${desc.extras.join("、")}` : "已排队等待下发";
    return formatText ? formatText(text) : text;
  }
  return desc.label;
}

// 当天显示 HH:mm:ss，非当天显示 M/D HH:mm，与直方图时间口径一致。
export function formatAuditTime(iso: string, now = new Date()): string {
  const d = new Date(iso);
  if (!Number.isFinite(d.getTime())) return "未知";
  const sameDay =
    d.getFullYear() === now.getFullYear() &&
    d.getMonth() === now.getMonth() &&
    d.getDate() === now.getDate();
  if (sameDay) {
    return d.toLocaleTimeString("zh-CN", { hour: "2-digit", minute: "2-digit", second: "2-digit", hour12: false });
  }
  const hhmm = d.toLocaleTimeString("zh-CN", { hour: "2-digit", minute: "2-digit", hour12: false });
  return `${d.getMonth() + 1}/${d.getDate()} ${hhmm}`;
}

export function formatHeatStep(fromIso: string, toIso: string, bucketCount: number): string {
  if (!Number.isFinite(bucketCount) || bucketCount <= 0) return "未知";
  const spanMs = Date.parse(toIso) - Date.parse(fromIso);
  if (!Number.isFinite(spanMs) || spanMs <= 0) return "未知";
  const mins = Math.max(1, Math.round(spanMs / bucketCount / 60_000));
  if (mins >= 60 && mins % 60 === 0) return `${mins / 60} 小时`;
  if (mins >= 60) return `${(mins / 60).toFixed(1)} 小时`;
  return `${mins} 分钟`;
}

// 发起方：dsh 起草的业务修改带 ai. / ops. 前缀；有管理员编号表示经管理员确认，没有表示 dsh 在护栏内自动执行
export type Origin = { kind: "dsh-confirmed" | "dsh-auto" | "admin" | "system"; label: string };
export function originOf(a: { action: string; actor: number; actor_name: string }): Origin {
  const dsh = a.action.startsWith("ai.") || a.action.startsWith("ops.");
  if (dsh) return a.actor ? { kind: "dsh-confirmed", label: `dsh 起草 · ${a.actor_name || "管理员"}确认` } : { kind: "dsh-auto", label: "dsh 自动执行" };
  return a.actor ? { kind: "admin", label: a.actor_name || "管理员" } : { kind: "system", label: "系统" };
}

export interface AuditTargetView {
  label: string;
  href?: string;
  objectRef?: { type: "user"; id: number; name?: string };
}

// 后端只落了设置 key 或裸 ID 的审计目标，前端补齐人话名称与跳转地址。
const staticAuditTargets: Record<string, { label: string; href: string }> = {
  "global-announcement": {
    label: "全局公告",
    href: "/system?tab=site&setting=announcements",
  },
};

export function resolveAuditTarget(a: {
  action: string;
  target: string;
  target_name?: string;
  actor?: number;
  actor_name?: string;
}): AuditTargetView | null {
  const target = (a.target ?? "").trim();
  const targetName = (a.target_name ?? "").trim();
  if (!target && !targetName) return null;

  const mapped = staticAuditTargets[target] ?? staticAuditTargets[targetName];
  if (mapped) {
    return { label: mapped.label, href: mapped.href };
  }

  // 审计导出后端写入 "rows=N" 或 "rows=N truncated"，此处翻成中文条数。
  const rowsMatch = /^rows=(\d+)(\s+truncated)?$/.exec(target);
  if (rowsMatch) {
    const count = rowsMatch[1];
    return { label: rowsMatch[2] ? `${count} 条（已截断）` : `${count} 条` };
  }

  // 登录审计后端直接写入裸用户 ID（如 "1"），此处还原为用户对象链接。
  if (/(^|\.)(login|signin|auth)\b/.test(a.action) && /^\d+$/.test(target)) {
    const uid = Number(target);
    if (Number.isSafeInteger(uid) && uid > 0) {
      const display = a.actor === uid && a.actor_name?.trim()
        ? a.actor_name.trim()
        : targetName && targetName !== target
          ? targetName
          : `用户 #${uid}`;
      return {
        label: display,
        objectRef: { type: "user", id: uid, name: display },
      };
    }
  }

  return null;
}

export const originText: Record<Origin["kind"], string> = { "dsh-confirmed": "dsh 起草，管理员确认", "dsh-auto": "dsh 自动执行（受护栏限制）", admin: "管理员", system: "系统 / 未登录" };
