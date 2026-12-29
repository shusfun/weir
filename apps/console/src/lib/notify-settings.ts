// 通知设置（Telegram 与每日简报）的纯表单转换、校验与载荷构造逻辑。
export interface DailyBriefConfig {
  enabled?: boolean;
  time?: string;
}

export const DAILY_BRIEF_TIME_RE = /^(?:[01]\d|2[0-3]):[0-5]\d$/;

export function isDailyBriefMissing(dailyBrief?: DailyBriefConfig | null): boolean {
  return (
    dailyBrief == null ||
    typeof dailyBrief.enabled !== "boolean" ||
    typeof dailyBrief.time !== "string" ||
    !dailyBrief.time.trim()
  );
}

export interface NotifyDraftFields {
  enabled: boolean;
  bot_token: string;
  chat_id: string;
  api_base: string;
  interactive_enabled: boolean;
  admin_tg_user_ids_text: string;
  daily_brief_enabled: boolean;
  daily_brief_time: string;
  daily_brief_touched: boolean;
}

export function buildNotifyDraft(v: {
  enabled: boolean;
  chat_id: string;
  api_base: string;
  interactive_enabled?: boolean;
  admin_tg_user_ids?: number[];
  daily_brief?: DailyBriefConfig | null;
}): NotifyDraftFields {
  const missing = isDailyBriefMissing(v.daily_brief);
  return {
    enabled: v.enabled,
    bot_token: "",
    chat_id: v.chat_id,
    api_base: v.api_base,
    interactive_enabled: Boolean(v.interactive_enabled),
    admin_tg_user_ids_text: (v.admin_tg_user_ids ?? []).join(", "),
    daily_brief_enabled: !missing ? Boolean(v.daily_brief?.enabled) : false,
    daily_brief_time: !missing ? v.daily_brief!.time!.trim() : "",
    daily_brief_touched: false,
  };
}

export function validateDailyBriefTime(
  time: string,
  opts: { missing: boolean; touched: boolean },
): string {
  const trimmed = time.trim();
  // 后端未返回每日简报且用户尚未修改该项时，不提交 daily_brief，也不阻塞其他通知设置保存。
  if (opts.missing && !opts.touched && !trimmed) {
    return "";
  }
  return DAILY_BRIEF_TIME_RE.test(trimmed) ? "" : "每日简报时间须为 HH:MM（00:00–23:59）";
}

export function buildNotifyPayload(
  draft: NotifyDraftFields,
  value: {
    gate_offline: boolean;
    user_quota_percent: number;
    user_expiry_days: number;
    source_expiry_days: number;
    gate_expiry_days: number;
    exit_expiry_days: number;
    daily_brief?: DailyBriefConfig | null;
  },
  adminTgUserIds: number[],
): Record<string, unknown> {
  const missing = isDailyBriefMissing(value.daily_brief);
  const {
    admin_tg_user_ids_text: _raw,
    daily_brief_enabled,
    daily_brief_time,
    daily_brief_touched,
    ...rest
  } = draft;
  const payload: Record<string, unknown> = {
    ...rest,
    gate_offline: value.gate_offline,
    user_quota_percent: value.user_quota_percent,
    user_expiry_days: value.user_expiry_days,
    source_expiry_days: value.source_expiry_days,
    gate_expiry_days: value.gate_expiry_days,
    exit_expiry_days: value.exit_expiry_days,
    admin_tg_user_ids: adminTgUserIds,
  };
  // 缺失态且用户未改动每日简报时，不回填或提交该字段，避免覆盖服务端现有配置。
  if (!missing || daily_brief_touched) {
    payload.daily_brief = {
      enabled: daily_brief_enabled,
      time: daily_brief_time.trim(),
    };
  }
  return payload;
}
