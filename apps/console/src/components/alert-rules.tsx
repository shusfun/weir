// 统一提醒规则矩阵（GET/PUT /admin/settings/alert-rules）：管理各类事件的站内铃铛/Telegram 渠道、VPS 流量预警与泄漏阈值、到期与用量阈值及恢复通知。
import { Button, Checkbox, Field, Form, FormGrid, Input, Notice, SwitchField, Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@weir/ui";
import { api } from "../api";
import { useFormAction } from "../lib/action";
import type { NotifySettings } from "../lib/core";
import { useDraft } from "../lib/dirty";
import { useQuery } from "../lib/query";
import { State } from "./feedback";
import { Section } from "./system-settings";

export const alertKinds = [
  "gate_offline",
  "gate_traffic",
  "user_quota",
  "user_expiry",
  "source_expiry",
  "source_failed",
  "gate_expiry",
  "exit_expiry",
  "cert_expiry",
  "cert_failed",
  "task_failed",
  "ai_down",
  "update_failed",
  "security_tighten",
  "traffic_leak",
  "sub.pull_gap",
  "sub.protected_direct",
  "cf.ranges_stale",
  "cf.edge.gate_resolve",
  "pool.single_point",
  "auto_optimize.circuit_open",
  "auto_optimize.rollback_failed",
  "auto_optimize.rolled_back",
] as const;

export type AlertKind = (typeof alertKinds)[number];

export interface AlertChannelRule {
  bell: boolean;
  telegram: boolean;
  email: boolean;
}

export interface AlertRulesConfig {
  rules: Record<AlertKind, AlertChannelRule>;
  vps_traffic_warn_percent: number;
  vps_traffic_crit_percent: number;
  traffic_leak_threshold_mib: number;
  recovery_notify: boolean;
}

const alertMeta: Record<AlertKind, { title: string; detail: string }> = {
  gate_offline: { title: "VPS 离线", detail: "节点设备心跳超时失联" },
  gate_traffic: { title: "VPS 月流量预警", detail: "达到下方配置的预警/紧急阈值" },
  user_quota: { title: "用户流量预警", detail: "用户月用量达到下方通知阈值" },
  user_expiry: { title: "用户即将到期", detail: "临近账户有效期结束" },
  source_expiry: { title: "外部订阅源到期", detail: "上游机场报告订阅临近到期" },
  source_failed: { title: "订阅源拉取失败", detail: "自动或手动刷新订阅源失败" },
  gate_expiry: { title: "VPS 租期到期", detail: "临近 VPS 到期日期" },
  exit_expiry: { title: "外部出口到期", detail: "临近外购出口代理到期日期" },
  cert_expiry: { title: "证书即将到期", detail: "节点 TLS 证书接近续签或过期窗口" },
  cert_failed: { title: "证书续签失败", detail: "ACME 签发或自动续签异常" },
  task_failed: { title: "后台任务失败", detail: "VPS 异步任务或探测任务失败" },
  ai_down: { title: "AI 服务异常", detail: "dsh 或 Laya 运行时不可用" },
  update_failed: { title: "更新检查或升级失败", detail: "中心或 VPS 自更新异常" },
  security_tighten: { title: "自动安全收紧", detail: "触发防线收紧或高危事件处置" },
  traffic_leak: { title: "停用/超额后流量泄漏", detail: "凭据撤销生效并过宽限期后仍持续产生流量" },
  "sub.pull_gap": { title: "订阅推测断档", detail: "订阅链接超过 2 倍刷新间隔未成功拉取" },
  "sub.protected_direct": { title: "中心域名直连条目", detail: "用户清单里有直连规则指向中心域名，已被系统忽略" },
  "cf.ranges_stale": { title: "Cloudflare IP 段更新异常", detail: "拉取 Cloudflare IP 段失败，正在沿用上次成功的数据" },
  "cf.edge.gate_resolve": { title: "VPS 公网域名解析失败", detail: "中心解析不到 VPS 的公网域名，开启 Cloudflare 接入后这些 VPS 的心跳可能被拦" },
  "pool.single_point": { title: "自动池只剩一台 VPS", detail: "自动选择或 AI 专线的可用 VPS 只剩 1 台，存在单点故障风险" },
  "auto_optimize.circuit_open": { title: "自优化熔断", detail: "自动执行连续失败或回退失败，熔断器已打开等待人工复位" },
  "auto_optimize.rollback_failed": { title: "自优化回退失败", detail: "自动优化复测未改善且回退失败，需要人工介入核对" },
  "auto_optimize.rolled_back": { title: "自优化复测回退", detail: "自动优化复测未改善，已自动回退到原状态" },
};

const defaultRule: AlertChannelRule = { bell: true, telegram: false, email: false };

export function normalizeAlertRules(raw?: Partial<AlertRulesConfig> | null): AlertRulesConfig {
  const rules = {} as Record<AlertKind, AlertChannelRule>;
  const src = (raw?.rules ?? {}) as Record<string, Partial<AlertChannelRule> | undefined>;
  for (const kind of alertKinds) {
    const item = src[kind];
    rules[kind] = {
      bell: item?.bell ?? defaultRule.bell,
      telegram: item?.telegram ?? defaultRule.telegram,
      email: item?.email ?? defaultRule.email,
    };
  }
  const warn = typeof raw?.vps_traffic_warn_percent === "number" && Number.isFinite(raw.vps_traffic_warn_percent) ? raw.vps_traffic_warn_percent : 80;
  const crit = typeof raw?.vps_traffic_crit_percent === "number" && Number.isFinite(raw.vps_traffic_crit_percent) ? raw.vps_traffic_crit_percent : 95;
  const leakThreshold = typeof raw?.traffic_leak_threshold_mib === "number" && Number.isFinite(raw.traffic_leak_threshold_mib) && raw.traffic_leak_threshold_mib > 0 ? raw.traffic_leak_threshold_mib : 20;
  return {
    rules,
    vps_traffic_warn_percent: warn,
    vps_traffic_crit_percent: crit,
    traffic_leak_threshold_mib: leakThreshold,
    recovery_notify: raw?.recovery_notify ?? true,
  };
}

type NotifyView = NotifySettings & { token_set?: boolean };

export function AlertRulesCard() {
  const q = useQuery({
    queryKey: ["alert-rules"],
    queryFn: () => api("/admin/settings/alert-rules") as Promise<AlertRulesConfig>,
  });
  const notify = useQuery({
    queryKey: ["notify-settings"],
    queryFn: () => api("/admin/settings/notify") as Promise<NotifyView>,
  });
  if (q.isPending || q.error) {
    return (
      <Section title="提醒规则矩阵" description="统一配置站内铃铛与 Telegram 的事件触发通道、通知阈值与恢复通知。">
        <State loading={q.isPending} error={q.error} onRetry={() => void q.refetch()} />
      </Section>
    );
  }
  const notifyReadyKey = notify.isPending ? "loading" : notify.data ? "ready" : "missing";
  return (
    <AlertRulesForm
      key={notifyReadyKey}
      value={normalizeAlertRules(q.data)}
      notify={notify.data ?? null}
      notifyError={notify.error}
      saved={() => {
        void q.refetch();
        if (notify.data) void notify.refetch();
      }}
    />
  );
}

type DraftShape = {
  rules: Record<AlertKind, AlertChannelRule>;
  warn: string;
  crit: string;
  leakThreshold: string;
  recovery_notify: boolean;
  gate_offline: boolean;
  user_quota_percent: string;
  user_expiry_days: string;
  source_expiry_days: string;
  gate_expiry_days: string;
  exit_expiry_days: string;
};

function AlertRulesForm({
  value,
  notify,
  notifyError,
  saved,
}: {
  value: AlertRulesConfig;
  notify: NotifyView | null;
  notifyError: unknown;
  saved: () => void;
}) {
  const telegramEnabled = Boolean(notify?.enabled && notify?.token_set);
  const toDraft = (v: AlertRulesConfig, n: NotifyView | null): DraftShape => ({
    rules: v.rules,
    warn: String(v.vps_traffic_warn_percent),
    crit: String(v.vps_traffic_crit_percent),
    leakThreshold: String(v.traffic_leak_threshold_mib),
    recovery_notify: v.recovery_notify,
    gate_offline: Boolean(n?.gate_offline),
    user_quota_percent: n ? String(n.user_quota_percent ?? 0) : "",
    user_expiry_days: n ? String(n.user_expiry_days ?? 0) : "",
    source_expiry_days: n ? String(n.source_expiry_days ?? 0) : "",
    gate_expiry_days: n ? String(n.gate_expiry_days ?? 3) : "",
    exit_expiry_days: n ? String(n.exit_expiry_days ?? 3) : "",
  });
  const draft = useDraft(toDraft(value, notify));
  const f = draft.value;
  const dirty = draft.changed;

  const warnNum = f.warn === "" ? NaN : Number(f.warn);
  const critNum = f.crit === "" ? NaN : Number(f.crit);
  const leakNum = f.leakThreshold === "" ? NaN : Number(f.leakThreshold);
  const warnErr = f.warn === ""
    ? "请输入预警阈值"
    : !Number.isInteger(warnNum) || warnNum < 0 || warnNum > 99
      ? "须为 0–99 的整数（0 表示关闭）"
      : warnNum > 0 && critNum > 0 && warnNum >= critNum
        ? "预警阈值须小于紧急阈值"
        : "";
  const critErr = f.crit === ""
    ? "请输入紧急阈值"
    : !Number.isInteger(critNum) || critNum < 0 || critNum > 100
      ? "须为 0–100 的整数（0 表示关闭）"
      : warnNum > 0 && critNum > 0 && critNum <= warnNum
        ? "紧急阈值须大于预警阈值"
        : "";
  const leakErr = f.leakThreshold === ""
    ? "请输入流量泄漏检测阈值"
    : !Number.isInteger(leakNum) || leakNum < 1 || leakNum > 10240
      ? "须为 1–10240 MiB 的整数"
      : "";

  const notifyThresholdErr = (raw: string, max?: number) => {
    if (!notify) return "";
    if (raw === "") return "请输入数值";
    const num = Number(raw);
    if (!Number.isInteger(num) || num < 0) return "须为非负整数";
    if (max !== undefined && num > max) return `不能大于 ${max}`;
    return "";
  };
  const userQuotaErr = notifyThresholdErr(f.user_quota_percent, 100);
  const userExpiryErr = notifyThresholdErr(f.user_expiry_days);
  const sourceExpiryErr = notifyThresholdErr(f.source_expiry_days);
  const gateExpiryErr = notifyThresholdErr(f.gate_expiry_days);
  const exitExpiryErr = notifyThresholdErr(f.exit_expiry_days);

  const hasValidationError = Boolean(
    warnErr || critErr || leakErr || userQuotaErr || userExpiryErr || sourceExpiryErr || gateExpiryErr || exitExpiryErr,
  );

  const notifyChanged = Boolean(
    notify && (
      f.gate_offline !== Boolean(notify.gate_offline) ||
      Number(f.user_quota_percent) !== Number(notify.user_quota_percent ?? 0) ||
      Number(f.user_expiry_days) !== Number(notify.user_expiry_days ?? 0) ||
      Number(f.source_expiry_days) !== Number(notify.source_expiry_days ?? 0) ||
      Number(f.gate_expiry_days) !== Number(notify.gate_expiry_days ?? 3) ||
      Number(f.exit_expiry_days) !== Number(notify.exit_expiry_days ?? 3)
    ),
  );

  const save = useFormAction(
    async () => {
      await api("/admin/settings/alert-rules", "PUT", {
        rules: f.rules,
        vps_traffic_warn_percent: Number(f.warn),
        vps_traffic_crit_percent: Number(f.crit),
        traffic_leak_threshold_mib: Number(f.leakThreshold),
        recovery_notify: f.recovery_notify,
      } satisfies AlertRulesConfig);
      if (notify && notifyChanged) {
        await api("/admin/settings/notify", "PUT", {
          enabled: notify.enabled,
          bot_token: "",
          chat_id: notify.chat_id,
          api_base: notify.api_base,
          gate_offline: f.gate_offline,
          user_quota_percent: Number(f.user_quota_percent),
          user_expiry_days: Number(f.user_expiry_days),
          source_expiry_days: Number(f.source_expiry_days),
          gate_expiry_days: Number(f.gate_expiry_days),
          exit_expiry_days: Number(f.exit_expiry_days),
          interactive_enabled: Boolean(notify.interactive_enabled),
          admin_tg_user_ids: notify.admin_tg_user_ids ?? [],
        });
      }
    },
    {
      ok: "提醒规则与阈值已保存",
      invalidate: [["alert-rules"], ["notify-settings"]],
      fields: { invalid_alert_rules: "vps_traffic_warn_percent" },
      onSuccess: () => {
        draft.commit();
        saved();
      },
    },
  );

  const toggleChannel = (kind: AlertKind, channel: "bell" | "telegram", checked: boolean) => {
    draft.set((prev) => ({
      ...prev,
      rules: {
        ...prev.rules,
        [kind]: { ...prev.rules[kind], [channel]: checked },
      },
    }));
  };

  const notifyThresholdField = (
    key: "user_quota_percent" | "user_expiry_days" | "source_expiry_days" | "gate_expiry_days" | "exit_expiry_days",
    label: string,
    hint: string,
    error: string,
  ) => (
    <Field label={label} name={key} customError={error} hint={hint}>
      <Input
        inputMode="numeric"
        className="tabular-nums"
        value={f[key]}
        disabled={save.busy || !notify}
        onChange={(e) => draft.set({ ...f, [key]: e.target.value.replace(/\D/g, "") })}
      />
    </Field>
  );

  return (
    <Section title="提醒规则矩阵" description="统一配置每类告警在站内铃铛与 Telegram 的通知策略及全部阈值；Telegram 消息不含节点凭据与订阅地址。">
      <div className="stack">
        {notifyError ? (
          <Notice tone="bad">读取 Telegram 阈值设置失败，保存时将保留原有阈值不变。</Notice>
        ) : !telegramEnabled && notify ? (
          <Notice tone="info">
            当前尚未开启或未配置 Telegram 通知，勾选的 Telegram 规则会在开启 Bot 推送后自动生效。
          </Notice>
        ) : null}
        <Form
          busy={save.busy}
          errors={save.errors}
          onSubmit={() => {
            if (hasValidationError) return;
            void save.submit();
          }}
        >
          <div className="overflow-x-auto rounded-[var(--weir-radius)] border border-[var(--weir-line-soft)]">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>事件类型</TableHead>
                  <TableHead className="w-[97px] text-center whitespace-nowrap">站内铃铛</TableHead>
                  <TableHead className="w-[97px] text-center whitespace-nowrap">Telegram</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {alertKinds.map((kind) => {
                  const meta = alertMeta[kind];
                  const rule = f.rules[kind] ?? defaultRule;
                  return (
                    <TableRow key={kind}>
                      <TableCell className="min-w-48">
                        <strong className="block text-body">{meta.title}</strong>
                        <small className="block text-meta text-[var(--weir-ink-3)]">{meta.detail}</small>
                      </TableCell>
                      <TableCell className="text-center">
                        <div className="flex justify-center">
                          <Checkbox
                            aria-label={`${meta.title} · 站内铃铛`}
                            checked={rule.bell}
                            disabled={save.busy}
                            onCheckedChange={(v) => toggleChannel(kind, "bell", Boolean(v))}
                          />
                        </div>
                      </TableCell>
                      <TableCell className="text-center">
                        <div className="flex justify-center">
                          <Checkbox
                            aria-label={`${meta.title} · Telegram`}
                            checked={rule.telegram}
                            disabled={save.busy}
                            onCheckedChange={(v) => toggleChannel(kind, "telegram", Boolean(v))}
                          />
                        </div>
                      </TableCell>
                    </TableRow>
                  );
                })}
              </TableBody>
            </Table>
          </div>

          <FormGrid>
            <Field label="VPS 月流量预警阈值（%）" name="vps_traffic_warn_percent" customError={warnErr} hint="默认 80%，填 0 关闭预警。">
              <Input
                inputMode="numeric"
                className="tabular-nums"
                value={f.warn}
                disabled={save.busy}
                onChange={(e) => draft.set({ ...f, warn: e.target.value.replace(/\D/g, "") })}
              />
            </Field>
            <Field label="VPS 月流量紧急阈值（%）" name="vps_traffic_crit_percent" customError={critErr} hint="默认 95%，填 0 关闭紧急提醒。">
              <Input
                inputMode="numeric"
                className="tabular-nums"
                value={f.crit}
                disabled={save.busy}
                onChange={(e) => draft.set({ ...f, crit: e.target.value.replace(/\D/g, "") })}
              />
            </Field>
            <Field label="流量泄漏提醒阈值（MiB）" name="traffic_leak_threshold_mib" customError={leakErr} hint="默认 20 MiB，范围 1–10240 MiB。">
              <Input
                inputMode="numeric"
                className="tabular-nums"
                value={f.leakThreshold}
                disabled={save.busy}
                onChange={(e) => draft.set({ ...f, leakThreshold: e.target.value.replace(/\D/g, "") })}
              />
            </Field>
            {notify && (
              <>
                {notifyThresholdField("user_quota_percent", "用户用量提醒（%）", "0 表示不提醒，上限 100%。", userQuotaErr)}
                {notifyThresholdField("user_expiry_days", "用户到期前提醒（天）", "0 表示不提醒。", userExpiryErr)}
                {notifyThresholdField("source_expiry_days", "订阅源到期前提醒（天）", "按机场报告的到期时间，0 表示不提醒。", sourceExpiryErr)}
                {notifyThresholdField("gate_expiry_days", "VPS 到期前提醒（天）", "只发编号与到期日，不含财务备注。", gateExpiryErr)}
                {notifyThresholdField("exit_expiry_days", "外部出口到期前提醒（天）", "只发编号与到期日，不含财务备注。", exitExpiryErr)}
              </>
            )}
          </FormGrid>

          <div className="settings-group">
            {notify && (
              <SwitchField
                placement="end"
                label="VPS 离线超过 5 分钟时提醒"
                checked={f.gate_offline}
                disabled={save.busy}
                onCheckedChange={(gate_offline) => draft.set({ ...f, gate_offline })}
              />
            )}
            <SwitchField
              placement="end"
              label="故障或告警恢复时发送恢复通知"
              description="当 VPS 恢复在线、证书续签成功或异常解除时通过已启用的通道发送恢复消息。"
              checked={f.recovery_notify}
              disabled={save.busy}
              onCheckedChange={(recovery_notify) => draft.set({ ...f, recovery_notify })}
            />
          </div>

          <div className="actions">
            <Button type="submit" disabled={save.busy || !dirty || hasValidationError} busy={save.busy} busyText="正在保存…">
              保存规则
            </Button>
            {dirty && (
              <Button type="button" variant="ghost" disabled={save.busy} onClick={draft.reset}>
                放弃修改
              </Button>
            )}
          </div>
          {save.error && <Notice tone="bad">{save.error}</Notice>}
        </Form>
      </div>
    </Section>
  );
}
