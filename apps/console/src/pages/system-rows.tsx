// 设置页的行：按 9 个分区排布。开关立刻保存，要填的项打开同名弹窗；行尾只写需要关注的状态。
import { useState } from "react";
import { useNavigate } from "react-router-dom";
import { Badge, Notice, SwitchField, useConfirm } from "@weir/ui";
import { useQueryClient } from "@tanstack/react-query";
import { api, clause, formError } from "../api";
import { useQuery } from "../lib/query";
import { pushAccountAppearance, readAppearance, writeAppearance } from "../appearance";
import { useBrandQuery } from "../lib/brand";
import { useLogo } from "../components/brand-mark";
import type { DshView } from "../components/dsh";
import { useCerts } from "../components/cert-manager";
import { countCloudflareStaleRecords, useCloudflareSettings } from "../components/cloudflare-settings";
import { missingOptimizationPrereqs, resolveTodayUsageSummary, useAIOptimization, useAIUsage } from "../components/ai-optimization";
import { useUpdateStatus } from "../components/update-watcher";
import { formatHost, usePrivacy } from "../lib/privacy";
import { alertKinds, normalizeAlertRules, type AlertRulesConfig } from "../components/alert-rules";
import { client as clientApi } from "../lib/client";
import { date } from "../lib/models";
import { systemSettingItems } from "../shell/navigation";

type Open = (key: string) => void;
// 行尾状态：plain 为灰字，warn / bad / ok 为状态标签；没有值时行尾不显示
export type RowState = { text: string; tone?: "plain" | "warn" | "bad" | "ok" } | null;

const plain = (text: string): RowState => ({ text, tone: "plain" });
const warn = (text: string): RowState => ({ text, tone: "warn" });

// 统一查询的三种情况：读取中、读取失败（写明原因）、读到数据后由调用方给出状态
function read<T>(q: { isPending: boolean; error: unknown; data?: T }, ok: (data: T) => RowState): RowState {
  if (q.error) return { text: `读取失败：${clause(q.error)}`, tone: "bad" };
  if (q.isPending || q.data === undefined) return plain("正在读取");
  return ok(q.data);
}

// 行名与弹窗标题同源：传 setting 时行名取自 systemSettingItems
function title(setting: string) {
  return systemSettingItems.find((item) => item.key === setting)?.title ?? setting;
}

function ValueRow({ setting, label, detail, state, onOpen }: { setting?: string; label?: string; detail?: string; state: RowState; onOpen: () => void }) {
  return <button type="button" className="weir-set-row settings-value" onClick={onOpen}>
    <span className="min-w-0"><strong>{label ?? title(setting ?? "")}</strong>{detail ? <small className="block text-[var(--weir-ink-3)]">{detail}</small> : null}</span>
    {state && (state.tone === "plain"
      ? <span className="shrink-0 tabular-nums text-meta text-[var(--weir-ink-3)]">{state.text}</span>
      : <Badge variant="status" tone={state.tone} className="shrink-0 tabular-nums">{state.text}</Badge>)}
  </button>;
}

// 1. me：我的账号
export function AccountRows({ open }: { open: Open }) {
  const me = useQuery({ queryKey: ["me"], queryFn: () => api("/me") as Promise<{ totp_enrolled?: boolean; password_weak?: boolean }> });
  const keys = useQuery({ queryKey: ["self-passkeys"], queryFn: () => api("/security/passkeys") as Promise<{ items: { id: number }[] }> });
  const sessions = useQuery({ queryKey: ["self-sessions", "summary"], queryFn: () => api("/sessions?page=1&page_size=1") as Promise<{ all_total?: number }> });
  // 一行说清账户安全：先说要处理的，再说登录设备数
  const security = read(me, (data) => {
    if (data.password_weak) return warn("密码强度偏弱");
    if (!data.totp_enrolled && keys.data && keys.data.items.length === 0) return warn("未开启两步验证或通行密钥");
    if (!data.totp_enrolled) return warn("未开启两步验证");
    return null;
  });
  const devices = read(sessions, (data) => data.all_total == null ? null : plain(`${data.all_total} 台设备已登录`));
  return <>
    <ValueRow setting="account" detail="密码、两步验证、通行密钥与已登录设备" state={security ?? devices} onOpen={() => open("account")} />
    <AppearanceRows open={open} />
  </>;
}

function AppearanceRows({ open }: { open: Open }) {
  const client = useQueryClient();
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const current = readAppearance();
  const theme = current.theme === "dark" ? "暗色" : current.theme === "light" ? "明亮" : "跟随系统";
  const motion = current.motion === "full" ? "完整动效" : current.motion === "lite" ? "省电" : "均衡";
  async function toggle(patch: Partial<ReturnType<typeof readAppearance>>) {
    const previous = readAppearance();
    const next = { ...previous, ...patch };
    setBusy(true);
    setError("");
    writeAppearance(next);
    const why = await pushAccountAppearance(next);
    setBusy(false);
    if (why) {
      writeAppearance(previous);
      setError(why);
    }
    void client.invalidateQueries({ queryKey: ["me-appearance"] });
  }
  return <>
    {error && <Notice tone="bad">{error}</Notice>}
    <ValueRow setting="appearance" state={plain(`${theme} · ${motion}`)} onOpen={() => open("appearance")} />
    <SwitchField placement="end" label="背景地球" description="右下角显示节点状态，手机上不显示" checked={current.globe} disabled={busy} onCheckedChange={(on) => void toggle({ globe: on })} />
  </>;
}

// 2. site：站点与分发
export function SiteRows({ open }: { open: Open }) {
  const brand = useBrandQuery();
  const logo = useLogo();
  const catalog = useQuery({ queryKey: ["client-catalog-admin"], queryFn: () => clientApi.catalog(true) });
  const announcement = useQuery({ queryKey: ["announcement-admin"], queryFn: () => api("/admin/announcement") as Promise<{ announcement: { enabled: boolean; title: string } }> });
  const brandState = read(brand, (data) => {
    const iconState = logo.data?.configured ? "已传图标" : "默认图标";
    return plain(`${data.name} · ${iconState}`);
  });
  return <>
    <ValueRow setting="logo" detail="站点名称、支持地址与登录页/控制台图标" state={brandState} onOpen={() => open("logo")} />
    <ValueRow setting="clients" detail="订阅一键导入页提供的各平台客户端目录" state={read(catalog, (data) => plain(`${data.clients.filter((c) => c.enabled).length} 个已启用`))} onOpen={() => open("clients")} />
    <ValueRow setting="announcements" detail="面向登录用户或公开页面的全局横幅通知" state={read(announcement, (data) => data.announcement.enabled ? plain(data.announcement.title || "已发布") : plain("未开启"))} onOpen={() => open("announcements")} />
  </>;
}

// 3. login：注册与登录
export function LoginRows({ open }: { open: Open }) {
  const client = useQueryClient();
  const confirm = useConfirm();
  const security = useQuery({ queryKey: ["security-settings"], queryFn: () => api("/admin/settings/security") as Promise<Record<string, boolean>> });
  const smtp = useQuery({ queryKey: ["smtp-settings"], queryFn: () => api("/admin/settings/smtp") as Promise<{ configured: boolean; host?: string }> });
  const me = useQuery({ queryKey: ["me"], queryFn: () => api("/me") as Promise<{ totp_enrolled?: boolean }> });
  const turnstile = useQuery({ queryKey: ["turnstile-settings"], queryFn: () => api("/admin/settings/turnstile") as Promise<{ configured?: boolean }> });
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const flags = security.data;
  async function toggle(key: string, on: boolean) {
    if (!flags) return;
    if (key === "require_admin_mfa" && on && !me.data?.totp_enrolled && !(await confirm({ title: "当前管理员还没有绑定两步验证", description: "保存后需要先完成两步验证，未完成前不能继续管理后台。", confirmText: "继续" }))) return;
    setBusy(true);
    setError("");
    try {
      await api("/admin/settings/security", "PUT", { ...flags, [key]: on });
      await client.invalidateQueries({ queryKey: ["security-settings"] });
    } catch (e) {
      setError(formError(e, {}).message);
    } finally {
      setBusy(false);
    }
  }
  const mailReason = !smtp.data?.configured ? "需要先在「通知与提醒」配置邮件服务" : !flags?.registration_enabled ? "需要先允许自助注册" : "";
  return <>
    {security.error ? <Notice tone="bad">读取登录与注册开关失败：{clause(security.error)}</Notice> : null}
    {error && <Notice tone="bad">{error}</Notice>}
    <SwitchField placement="end" label="允许自助注册" description="未附带套餐的新用户没有流量与节点" checked={!!flags?.registration_enabled} disabled={busy || !flags} onCheckedChange={(on) => void toggle("registration_enabled", on)} />
    <SwitchField placement="end" label="注册时验证邮箱" description={mailReason || "注册时向邮箱发送验证码"} checked={!!flags?.email_verification} disabled={busy || !flags || !!mailReason} onCheckedChange={(on) => void toggle("email_verification", on)} />
    <ValueRow setting="accounts" detail="邀请码、兑换码、邮箱后缀与发信限额" state={null} onOpen={() => open("accounts")} />
    <SwitchField placement="end" label="允许两步验证" description="关闭后已绑定用户仍可使用现有验证器" checked={!!flags?.totp_enabled} disabled={busy || !flags} onCheckedChange={(on) => void toggle("totp_enabled", on)} />
    <SwitchField placement="end" label="允许通行密钥登录" description="关闭后不能绑定或用通行密钥登录" checked={!!flags?.passkey_enabled} disabled={busy || !flags} onCheckedChange={(on) => void toggle("passkey_enabled", on)} />
    <SwitchField placement="end" label="管理员必须开启两步验证" description={flags && !flags.totp_enabled ? "需要先允许两步验证" : undefined} checked={!!flags?.require_admin_mfa} disabled={busy || !flags || !flags.totp_enabled} onCheckedChange={(on) => void toggle("require_admin_mfa", on)} />
    <ValueRow setting="security" detail="完整登录与注册策略配置" state={null} onOpen={() => open("security")} />
    <ValueRow setting="turnstile" detail="注册、发码、找回密码与连续登录失败时要求验证" state={read(turnstile, (data) => data.configured ? { text: "已配置", tone: "ok" } : plain("未配置"))} onOpen={() => open("turnstile")} />
  </>;
}

// 4. domain：域名与证书
export function DomainRows({ open }: { open: Open }) {
  const { masked } = usePrivacy();
  const certs = useCerts();
  const cf = useCloudflareSettings(true);
  const cfState = read(cf, (data) => {
    if (data.last_error) return { text: "最近操作有报错", tone: "bad" };
    if (!data.enabled && !data.token_set) return plain("未配置");
    if (!data.enabled) return plain("已保存凭据 · 未启用");
    const zone = data.zone_name ? formatHost(data.zone_name, masked) : "已启用";
    const legacyCount = data.legacy_records?.length ?? 0;
    const staleCount = countCloudflareStaleRecords(data);
    if (data.migration_pending || legacyCount > 0 || staleCount > 0) {
      const parts = [
        legacyCount > 0 ? `待迁移 ${legacyCount} 条旧记录` : "",
        staleCount > 0 ? `待清理 ${staleCount} 条旧 DNS` : "",
      ].filter(Boolean);
      return warn(parts.length > 0 ? `${zone} · ${parts.join(" · ")}` : `${zone} · 待完成迁移`);
    }
    const activeRecords = Object.values(data.managed_records ?? {}).filter((r) => !r.orphaned);
    const certBad = activeRecords.some((r) => r.cert_health === "failed" || r.cert_health === "expired");
    if (certBad) return { text: `${zone} · 精确证书异常`, tone: "bad" };
    const certRenewing = activeRecords.some((r) => r.cert_health === "renewing");
    if (certRenewing) return warn(`${zone} · 精确证书续签中`);
    return {
      text: activeRecords.length > 0 ? `${zone} · ${activeRecords.length} 台精确托管` : `${zone} · 已启用`,
      tone: "ok",
    };
  });
  // 四段健康汇总：异常（failed/expired）、即将到期/待续签（renewing）、自签降级（degraded/self_signed）、正常（ready 且非 degraded）
  const certState = read(certs, (items) => {
    if (!items.length) return plain("还没有证书");
    const bad = items.filter((c) => c.health === "failed" || c.health === "expired").length;
    const renewing = items.filter((c) => c.health === "renewing").length;
    const degraded = items.filter((c) => c.health !== "failed" && c.health !== "expired" && c.health !== "renewing" && (c.degraded || c.source === "self_signed")).length;
    const unknown = items.filter((c) => !c.degraded && c.source !== "self_signed" && (!c.health || c.health === "unknown" || c.health === "pending")).length;
    const ok = items.filter((c) => c.health === "ready" && !c.degraded && c.source !== "self_signed").length;
    const parts = [
      bad > 0 ? `${bad} 异常` : "",
      renewing > 0 ? `${renewing} 即将到期` : "",
      degraded > 0 ? `${degraded} 自签降级` : "",
      unknown > 0 ? `${unknown} 待确认` : "",
      ok > 0 ? `${ok} 正常` : "",
    ].filter(Boolean);
    const tone: "bad" | "warn" | "ok" | "plain" = bad > 0 ? "bad" : (renewing > 0 || degraded > 0 || unknown > 0) ? "warn" : "ok";
    return { text: parts.join(" · "), tone };
  });
  return <>
    <ValueRow setting="cloudflare" detail="Cloudflare API 凭据、一级子域名与按 VPS 精确证书" state={cfState} onOpen={() => open("cloudflare")} />
    <ValueRow setting="certs" detail="节点 TLS 证书、兜底域名与 ACME 签发配置" state={certState} onOpen={() => open("certs")} />
  </>;
}

// 5. notify：通知与提醒
export function NotifyRows({ open }: { open: Open }) {
  const client = useQueryClient();
  const notify = useQuery({
    queryKey: ["notify-settings"],
    queryFn: () => api("/admin/settings/notify") as Promise<{
      enabled?: boolean;
      token_set?: boolean;
      chat_id?: string;
      user_quota_percent?: number;
      user_expiry_days?: number;
      gate_expiry_days?: number;
      exit_expiry_days?: number;
      [k: string]: unknown;
    }>,
  });
  const smtp = useQuery({ queryKey: ["smtp-settings"], queryFn: () => api("/admin/settings/smtp") as Promise<{ configured: boolean; host?: string }> });
  const security = useQuery({ queryKey: ["security-settings"], queryFn: () => api("/admin/settings/security") as Promise<Record<string, boolean>> });
  const alertRules = useQuery({ queryKey: ["alert-rules"], queryFn: () => api("/admin/settings/alert-rules") as Promise<AlertRulesConfig> });
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  async function toggleTelegram(on: boolean) {
    if (!notify.data) return;
    setBusy(true);
    setError("");
    try {
      await api("/admin/settings/notify", "PUT", { ...notify.data, bot_token: "", enabled: on });
      await client.invalidateQueries({ queryKey: ["notify-settings"] });
    } catch (e) {
      setError(formError(e, {}).message);
    } finally {
      setBusy(false);
    }
  }

  const tg = notify.data;
  const tgBlocked = tg && !tg.enabled && !tg.token_set ? "需要先在下方填写 Bot Token 与 Chat ID" : "";
  const tgThresholds = tg
    ? [
        tg.user_quota_percent ? `用户流量 ≥${tg.user_quota_percent}%` : "",
        tg.user_expiry_days ? `用户到期前 ${tg.user_expiry_days} 天` : "",
        tg.gate_expiry_days ? `VPS 到期前 ${tg.gate_expiry_days} 天` : "",
        tg.exit_expiry_days ? `出口到期前 ${tg.exit_expiry_days} 天` : "",
      ].filter(Boolean).join(" · ")
    : "";
  const notifyState = read(notify, (d) => !d.enabled ? plain("未开启") : !d.token_set ? warn("缺少 Bot Token") : { text: "已开启", tone: "ok" });
  const mail = read(smtp, (data) => data.configured ? { text: data.host ? `已配置 · ${data.host}` : "已配置", tone: "ok" } : security.data?.email_verification ? warn("未配置，邮箱验证无法发码") : plain("未配置，登录页不提供找回密码"));

  const normalizedRules = alertRules.data ? normalizeAlertRules(alertRules.data) : null;
  const alertDetail = normalizedRules
    ? `VPS 流量预警 ${normalizedRules.vps_traffic_warn_percent}% / ${normalizedRules.vps_traffic_crit_percent}% · ${normalizedRules.recovery_notify ? "含恢复通知" : "无恢复通知"}`
    : "按事件配置铃铛与 Telegram 通道、VPS 流量阈值与恢复通知";
  const alertState = read(alertRules, (raw) => {
    const cfg = normalizeAlertRules(raw);
    const bellCount = alertKinds.filter((k) => cfg.rules[k].bell).length;
    const tgCount = alertKinds.filter((k) => cfg.rules[k].telegram).length;
    return plain(`铃铛 ${bellCount}/${alertKinds.length} · TG ${tgCount}/${alertKinds.length}`);
  });

  return <>
    {notify.error ? <Notice tone="bad">读取 Telegram 通知设置失败：{clause(notify.error)}</Notice> : null}
    {error && <Notice tone="bad">{error}</Notice>}
    <SwitchField
      placement="end"
      label="开启 Telegram 通知"
      description={tgBlocked || "启用后按提醒规则矩阵推送，不含订阅地址或节点凭据"}
      checked={!!tg?.enabled}
      disabled={busy || !tg || !!tgBlocked}
      onCheckedChange={(on) => void toggleTelegram(on)}
    />
    <ValueRow setting="notify" detail={tgThresholds || "Bot Token、Chat ID 与到期/用量通知阈值"} state={notifyState} onOpen={() => open("notify")} />
    <ValueRow setting="smtp" state={mail} onOpen={() => open("smtp")} />
    <ValueRow setting="alert-rules" detail={alertDetail} state={alertState} onOpen={() => open("alert-rules")} />
  </>;
}

// 6. update：版本与下载
export function UpdateRows({ open }: { open: Open }) {
  const status = useUpdateStatus();
  const localGate = useQuery({
    queryKey: ["local-gate"],
    queryFn: () => api("/admin/center/local-gate") as Promise<{ state: string; reason?: string; gate_id?: number; can_enable?: boolean }>,
  });
  const sources = useQuery({ queryKey: ["github-sources-admin"], queryFn: () => api("/admin/github-sources") as Promise<{ sources?: unknown[] }> });
  const version = read(status, (data) => {
    const current = data.current || "版本未知";
    if (data.update_status === "available") return warn(`${current} → ${data.latest?.version ?? "新版本"}`);
    if (data.update_status === "failed") return { text: `${current} · 检查更新失败`, tone: "bad" };
    if (data.update_status === "stale") return warn(`${current} · 检查结果已过期`);
    if (data.update_status === "unavailable") return warn(`${current} · 新发布不可用`);
    return plain(current);
  });
  const localGateState = read(localGate, (data) => {
    switch (data.state) {
      case "enabled":
        return { text: "已启用", tone: "ok" };
      case "retired":
        return warn("已移除 · 可重新启用");
      case "pending":
        return warn("等待上线");
      case "conflict":
        return { text: "身份冲突", tone: "bad" };
      case "disabled":
        return plain("未启用");
      case "unavailable":
        return plain("此环境不支持");
      default:
        return plain("未知");
    }
  });
  return <>
    <ValueRow setting="update" state={version} onOpen={() => open("update")} />
    <ValueRow setting="local-gate" detail="在中心主机上启用或退役后重新启用本机执行端，查看中心资源占用" state={localGateState} onOpen={() => open("local-gate")} />
    <ValueRow setting="github" detail="内核与更新包的 GitHub 下载加速来源" state={read(sources, (data) => data.sources?.length ? plain(`已配 ${data.sources.length} 项`) : plain("使用默认来源"))} onOpen={() => open("github")} />
  </>;
}

// 7. ai：AI
export function AIRows({ open }: { open: Open }) {
  const client = useQueryClient();
  const q = useQuery({ queryKey: ["dsh"], queryFn: () => api("/admin/dsh") as Promise<DshView> });
  const laya = useQuery({ queryKey: ["laya"], queryFn: () => api("/admin/defense/laya") as Promise<{ enabled: boolean; verified?: boolean; mode?: string; gate_id?: number; url: string; model: string; warmup_seconds?: number }> });
  const notices = useQuery({ queryKey: ["notices"], queryFn: () => api("/admin/notices") as Promise<{ notices: { id: string }[] }> });
  const optimization = useAIOptimization(true);
  const usage = useAIUsage(30, true);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  async function toggleDsh(patch: Partial<DshView["settings"]>) {
    if (!q.data) return;
    setBusy(true);
    setError("");
    try {
      await api("/admin/dsh/settings", "PUT", { ...q.data.settings, ...patch });
      await Promise.all([
        client.invalidateQueries({ queryKey: ["dsh"] }),
        client.invalidateQueries({ queryKey: ["ai-optimization"] }),
      ]);
    } catch (e) {
      setError(formError(e, {}).message);
    } finally {
      setBusy(false);
    }
  }
  async function toggleLaya(on: boolean) {
    if (!laya.data) return;
    setBusy(true);
    setError("");
    try {
      await api("/admin/defense/laya", "PUT", { mode: laya.data.mode, gate_id: laya.data.gate_id, enabled: on, url: laya.data.url, model: laya.data.model, warmup_seconds: laya.data.warmup_seconds ?? 300, key: "" });
      await Promise.all([
        client.invalidateQueries({ queryKey: ["laya"] }),
        client.invalidateQueries({ queryKey: ["ai-optimization"] }),
      ]);
    } catch (e) {
      setError(formError(e, {}).message);
    } finally {
      setBusy(false);
    }
  }
  async function toggleOptimization(on: boolean) {
    if (!optimization.data) return;
    setBusy(true);
    setError("");
    try {
      await api("/admin/ai/optimization", "PUT", { ...optimization.data.settings, enabled: on });
      await client.invalidateQueries({ queryKey: ["ai-optimization"] });
    } catch (e) {
      setError(formError(e, {}).message);
    } finally {
      setBusy(false);
    }
  }
  const settings = q.data?.settings;
  // 开关已说明开没开，行尾只写开了却没跑起来的情况
  const dshState = read(q, (data) => data.settings.enabled && !data.ready
    ? data.status.state === "failed" ? { text: "启动失败", tone: "bad" } : plain("正在启动")
    : !data.settings.version ? plain("未下载") : null);
  const layaIdle = !!notices.data?.notices?.some((n) => n.id === "laya-deployed-disabled");
  const layaState = read(laya, (data) => data.enabled ? null : layaIdle ? warn("已部署 · 未启用") : data.verified ? warn("已实测 · 未启用") : plain("未启用"));
  const dshBlocked = settings && !settings.enabled && !settings.domain ? "先在「dsh 服务与版本」里下载并填写地址" : "";
  const layaBlocked = laya.data && !laya.data.enabled && !laya.data.verified ? (layaIdle ? "已检测到运行中的 Laya，点下方「Laya 推理与部署」一键实测启用" : "先在「Laya 推理与部署」保存并通过实测") : "";
  const missingPrereqs = missingOptimizationPrereqs(optimization.data?.readiness);
  const optActiveBuckets =
    typeof optimization.data?.readiness.active_buckets_count === "number" &&
    Number.isFinite(optimization.data.readiness.active_buckets_count)
      ? optimization.data.readiness.active_buckets_count
      : null;
  const optDegradedBuckets =
    typeof optimization.data?.readiness.degraded_buckets_count === "number" &&
    Number.isFinite(optimization.data.readiness.degraded_buckets_count)
      ? optimization.data.readiness.degraded_buckets_count
      : null;
  const bucketSummary =
    optActiveBuckets != null && optDegradedBuckets != null
      ? `活跃桶 ${optActiveBuckets} 个${optDegradedBuckets > 0 ? `，劣化 ${optDegradedBuckets} 个` : ""}`
      : "分桶观测未知";
  const optDescription = !optimization.data
    ? "定时监测活跃网络桶劣化信号并生成待确认优化草稿"
    : missingPrereqs.length > 0
      ? `缺少前置条件：${missingPrereqs.join("、")}`
      : optimization.data.settings.max_daily_runs === 0
        ? `仅执行非 AI 规则升降级，单日上限为 0 不自动外呼模型（${bucketSummary}）`
        : `定时监测活跃网络桶劣化信号并生成待确认优化草稿（${bucketSummary}）`;
  const optCostState = read(usage, (data) => {
    const today = resolveTodayUsageSummary(data);
    const runsPart = `今日自动 ${today.autoRuns}/${today.autoLimit} 次`;
    if (!today.cost.known) {
      return warn(`${runsPart} · 费用未知`);
    }
    return plain(`${runsPart} · 估算 ${today.cost.text}`);
  });
  return <>
    {q.error ? <Notice tone="bad">读取 dsh 状态失败：{clause(q.error)}</Notice> : null}
    {laya.error ? <Notice tone="bad">读取 Laya 状态失败：{clause(laya.error)}</Notice> : null}
    {optimization.error ? <Notice tone="bad">读取持续优化状态失败：{clause(optimization.error)}</Notice> : null}
    {error && <Notice tone="bad">{error}</Notice>}
    <SwitchField placement="end" label="启用 AI 助手 dsh" description={dshBlocked || "在控制台里对话、分析事件并生成待确认草稿"} checked={!!settings?.enabled} disabled={busy || !settings || !!dshBlocked} onCheckedChange={(on) => void toggleDsh({ enabled: on })} />
    <ValueRow setting="dsh" state={dshState} onOpen={() => open("dsh")} />
    <SwitchField placement="end" label="启用 Laya 自动初筛" description={layaBlocked || "初筛安全事件与 VPS 运维异常"} checked={!!laya.data?.enabled} disabled={busy || !laya.data || !!layaBlocked} onCheckedChange={(on) => void toggleLaya(on)} />
    <ValueRow setting="laya" state={layaState} onOpen={() => open("laya")} />
    <SwitchField placement="end" label="Laya 判为可疑的事件自动交给 dsh 分析" description={settings?.auto_analyze && laya.data && !laya.data.enabled ? "当前 Laya 未启用，需先启用 Laya 自动初筛才会触发" : undefined} checked={!!settings?.auto_analyze} disabled={busy || !settings || !settings.enabled} onCheckedChange={(on) => void toggleDsh({ auto_analyze: on })} />
    <SwitchField placement="end" label="启用 CF 优选持续自动优化" description={optDescription} checked={!!optimization.data?.settings.enabled} disabled={busy || !optimization.data} onCheckedChange={(on) => void toggleOptimization(on)} />
    <ValueRow setting="ai-optimization" detail="巡检间隔、单日上限、模型单价与近 30 天用量" state={optCostState} onOpen={() => open("ai-optimization")} />
    <ValueRow setting="ai-profile" state={null} onOpen={() => open("ai-profile")} />
  </>;
}

// 8. defense：安全护栏
export function DefenseRows({ open }: { open: Open }) {
  const navigate = useNavigate();
  const policy = useQuery({ queryKey: ["protection-policy"], queryFn: () => api("/admin/defense/policy") as Promise<{ policy?: { effective?: { enabled?: boolean } }; hourly_used?: number; hourly_limit?: number }> });
  const events = useQuery({ queryKey: ["defense-events"], queryFn: () => api("/admin/defense/events") as Promise<{ events: { status: string }[] }> });
  const pending = read(events, (data) => {
    const n = data.events.filter((e) => e.status === "new").length;
    return n > 0 ? warn(`${n} 条待处理`) : null;
  });
  const guardrail = read(policy, (data) => !data.policy ? plain("未配置，只生成草稿") : data.policy.effective?.enabled
    ? data.hourly_used != null && data.hourly_limit != null && data.hourly_used >= data.hourly_limit ? warn(`本小时已用满 ${data.hourly_limit} 次`) : { text: "已开启", tone: "ok" }
    : plain("只生成草稿"));
  return <>
    <ValueRow setting="protection" detail="临时收紧上限、保护网段与域名" state={guardrail} onOpen={() => open("protection")} />
    <ValueRow label="安全事件与封禁名单" detail="前往运行观测处理可疑来源与临时封禁" state={pending} onOpen={() => navigate("/ops/observe?tab=security")} />
  </>;
}

// 9. data：数据
export function DataRows({ open }: { open: Open }) {
  const retention = useQuery({ queryKey: ["retention-policy"], queryFn: () => api("/admin/settings/retention") as Promise<{ policy?: { observation_days?: number } }> });
  const webdav = useQuery({
    queryKey: ["webdav"],
    queryFn: () => api("/admin/backup/webdav") as Promise<{ url?: string; auto?: boolean; hours?: number; last_run_at?: string | null; last_error?: string }>,
  });
  const tokens = useQuery({ queryKey: ["api-tokens"], queryFn: async () => (await api("/admin/api-tokens")).items as { id: number }[] });
  const backup = read(webdav, (data) => {
    if (data.last_error) return { text: "上次自动备份失败", tone: "bad" };
    if (!data.url) return plain("只能手动导出");
    if (!data.auto) return plain("未开启自动备份");
    const period = `每 ${data.hours || 24} 小时`;
    if (data.last_run_at && !data.last_run_at.startsWith("0001")) {
      return plain(`上次 ${date(data.last_run_at)} · ${period}`);
    }
    return plain(`等待首次备份 · ${period}`);
  });
  return <>
    <ValueRow setting="retention" state={read(retention, (data) => data.policy?.observation_days == null ? null : plain(`观测保留 ${data.policy.observation_days} 天`))} onOpen={() => open("retention")} />
    <ValueRow setting="backup" state={backup} onOpen={() => open("backup")} />
    <ValueRow setting="api" state={read(tokens, (items) => items.length ? plain(`${items.length} 个`) : null)} onOpen={() => open("api")} />
  </>;
}
