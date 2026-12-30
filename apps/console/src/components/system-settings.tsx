// 系统设置卡片：安全策略、邮件服务、通知、WebDAV 备份、订阅备份导入导出、API 令牌。
// 设置保存直接生效；导入或恢复备份、创建 API 令牌要重新输入密码。
import { createContext, useContext, useId, useRef, useState, type ReactNode } from "react";
import { Link } from "react-router-dom";
import { liveRefetch, useQuery } from "../lib/query";
import { Badge, Button, Collapsible, CopyField, Dialog, DialogContent, DialogDescription, DialogFooter, DialogTitle, Field, FilePicker, Form, FormGrid, Input, Notice, PageState, PasswordInput, SplitButton, StatusLamp, SwitchField, Textarea, TextLink, useConfirm, InsetGroup } from "@weir/ui";
import { Download, Plus, Trash2 } from "lucide-react";
import { api, reauthFields } from "../api";
import { useFormAction, useRowAction } from "../lib/action";
import { ActionsWait } from "./wait";
import { saveBlob } from "../lib/download";
import { date } from "../lib/models";
import { State } from "./feedback";
import { useDraft } from "../lib/dirty";
import type { NotifySettings } from "../lib/core";
import {
  buildNotifyDraft,
  buildNotifyPayload,
  isDailyBriefMissing,
  validateDailyBriefTime,
  type DailyBriefConfig,
} from "../lib/notify-settings";
import { usePrivacy } from "../lib/privacy";
import { securityPolicyFields, type SecurityPolicyFlags } from "../lib/security-policy";
import { useSettingsSaveFooter } from "./save-status";

export type ReauthValue = { password: string; code: string };
export const emptyReauth: ReauthValue = { password: "", code: "" };

// Reauth 是各卡片共用的「当前密码 + 二次验证码」输入；放在 <Form> 里，服务端的验证错误标在对应字段下方。
// 只用于导入或恢复备份、创建 API 令牌；reason：为什么要验证（显示在字段下方）。
export function Reauth({ value, onChange, reason }: { value: ReauthValue; onChange: (v: ReauthValue) => void; reason?: string }) {
  const me = useQuery({ queryKey: ["me"], queryFn: () => api("/me") as Promise<{ email?: string; totp_enrolled?: boolean }> });
  return (
    <>
      {/* 隐藏只读账号字段，让浏览器将 current-password 绑定到此字段，避免误把前面的名称框填成登录邮箱 */}
      <input
        type="text"
        name="username"
        autoComplete="username"
        readOnly
        tabIndex={-1}
        aria-hidden="true"
        value={me.data?.email ?? ""}
        className="sr-only"
      />
      <FormGrid>
        <Field label="当前密码" name="password" hint={reason}>
          <PasswordInput autoComplete="current-password" required value={value.password} onChange={(e) => onChange({ ...value, password: e.target.value })} />
        </Field>
        <Field label="二次验证码（如已开启）" name="code">
          <Input inputMode="numeric" autoComplete="one-time-code" value={value.code} onChange={(e) => onChange({ ...value, code: e.target.value })} />
        </Field>
      </FormGrid>
    </>
  );
}

// 需要重新验证身份的保存：在 useFormAction 的基础上把密码 / 验证码错误对应到 Reauth 的字段
export function useReauthAction<T>(fn: Parameters<typeof useFormAction<T>>[0], opts: Parameters<typeof useFormAction<T>>[1] = {}) {
  return useFormAction<T>(fn, { ...opts, fields: { ...reauthFields, ...opts.fields } });
}

const SettingsDialogContext = createContext(false);
export const SettingsDialogProvider = SettingsDialogContext.Provider;

export function Section({ title, description, sub = false, children }: { title?: string; description?: string; sub?: boolean; children: ReactNode }) {
  const inDialog = useContext(SettingsDialogContext);
  if (inDialog && !sub) {
    return <div className="stack">{children}</div>;
  }
  return (
    <InsetGroup title={title} description={description}>
      {children}
    </InsetGroup>
  );
}

const portError = (v: string) => (v && (Number(v) < 1 || Number(v) > 65535) ? "端口须在 1–65535 之间" : "");
const rangeError = (v: string, min: number, max: number, unit: string) => (v && (Number(v) < min || Number(v) > max) ? `须在 ${min}–${max} ${unit}之间` : "");

export function SecurityCard() {
  const formId = useId();
  const q = useQuery({ queryKey: ["security-settings"], queryFn: () => api("/admin/settings/security") as Promise<SecurityPolicyFlags> });
  const smtp = useQuery({ queryKey: ["smtp-settings"], queryFn: () => api("/admin/settings/smtp") as Promise<{ configured: boolean }> });
  const me = useQuery({ queryKey: ["me"], queryFn: () => api("/me") as Promise<{ totp_enrolled?: boolean }> });
  const confirm = useConfirm();
  const draft = useDraft<SecurityPolicyFlags>(q.data ?? {});
  const v = draft.value, dirty = draft.changed;
  const save = useFormAction(() => api("/admin/settings/security", "PUT", v), {
    ok: "已保存",
    onSuccess: () => {
      draft.commit();
      void q.refetch();
    },
  });
  const ready = !q.isPending && !q.error && Boolean(v);
  useSettingsSaveFooter(formId, { dirty, busy: save.busy, onReset: draft.reset, active: ready });
  return (
    <Section title="安全策略" description="登录与注册方式。">
      {!ready ? (
        <State loading={q.isPending} error={q.error} onRetry={() => q.refetch()} />
      ) : (
        <Form id={formId} busy={save.busy} errors={save.errors} onSubmit={() => void save.submit()}>
          <div className="settings-group">
            {securityPolicyFields.map(({ key: k, label, description, disabledReason }) => {
              const disabled = (k === "email_verification" && (!smtp.data?.configured || !v.registration_enabled)) || (k === "require_admin_mfa" && !v.totp_enabled);
              const detail = k === "email_verification" && disabled ? (!smtp.data?.configured ? "需要先配置邮件服务。" : "需要先允许自助注册。") : (k === "require_admin_mfa" && disabled ? disabledReason : description);
              return <SwitchField placement="end" key={k} label={label} description={detail || undefined} disabled={disabled} checked={!!v[k]} onCheckedChange={async (on) => {
                if (k === "require_admin_mfa" && on && !me.data?.totp_enrolled && !(await confirm({ title: "当前管理员还没有绑定二次验证", description: "保存后管理员需要先完成二次验证设置，未完成前不能继续管理后台。", confirmText: "继续" }))) return;
                draft.set({ ...v, [k]: on });
              }} />;
            })}
          </div>
          {save.error && <Notice tone="bad">{save.error}</Notice>}
        </Form>
      )}
    </Section>
  );
}

interface SMTPView { host: string; port: number; username: string; password_set: boolean; from: string; from_name: string; use_tls: boolean; configured: boolean }

export function SMTPCard() {
  const q = useQuery({ queryKey: ["smtp-settings"], queryFn: () => api("/admin/settings/smtp") as Promise<SMTPView> });
  if (q.isPending || q.error)
    return (
      <Section title="邮件服务" description="用于找回密码与注册验证。">
        <State loading={q.isPending} error={q.error} onRetry={() => q.refetch()} />
      </Section>
    );
  return <SMTPForm value={q.data} saved={() => q.refetch()} />;
}

function SMTPForm({ value, saved }: { value: SMTPView; saved: () => void }) {
  const formId = useId();
  const initial = { host: value.host, port: String(value.port || 465), username: value.username, password: "", from: value.from, from_name: value.from_name, use_tls: value.use_tls || !value.host };
  const draft = useDraft(initial);
  const f = draft.value, setF = draft.set, dirty = draft.changed;
  const set = (p: Partial<typeof f>) => setF(previous => ({ ...previous, ...p }));
  const save = useFormAction(() => api("/admin/settings/smtp", "PUT", { ...f, port: Number(f.port) || 0 }), { ok: "已保存", onSuccess: () => { draft.commit(); saved(); } });
  const { run, isBusy, waitFor } = useRowAction();
  useSettingsSaveFooter(formId, { dirty, busy: save.busy, onReset: () => setF(initial) });
  return (
    <Section title="邮件服务" description={value.configured ? "已配置，可发送找回密码与注册验证邮件。" : "未配置：登录页不提供找回密码。"}>
      <Form id={formId} busy={save.busy} errors={save.errors} onSubmit={() => void save.submit()}>
        <FormGrid>
          <Field label="SMTP 服务器"><Input value={f.host} onChange={(e) => set({ host: e.target.value })} /></Field>
          <Field label="端口" customError={portError(f.port)}><Input inputMode="numeric" value={f.port} onChange={(e) => set({ port: e.target.value.replace(/\D/g, "") })} /></Field>
          <Field label="用户名"><Input autoComplete="off" value={f.username} onChange={(e) => set({ username: e.target.value })} /></Field>
          <Field label="密码" hint={value.password_set ? "已保存；留空则沿用。" : undefined}><PasswordInput autoComplete="new-password" value={f.password} onChange={(e) => set({ password: e.target.value })} /></Field>
          <Field label="发件地址"><Input type="email" value={f.from} onChange={(e) => set({ from: e.target.value })} /></Field>
          <Field label="发件人名称"><Input value={f.from_name} onChange={(e) => set({ from_name: e.target.value })} /></Field>
        </FormGrid>
        <div className="settings-group">
          <SwitchField placement="end" label="使用 TLS" description="465 端口直接 TLS，其他端口 STARTTLS。" checked={f.use_tls} onCheckedChange={(use_tls) => set({ use_tls })} />
        </div>
        {value.configured && (
          <div className="actions">
            <Button type="button" variant="outline" disabled={isBusy() || dirty} busy={isBusy("test")} busyText="正在发送…" onClick={() => void run("test", () => api("/admin/settings/smtp/test", "POST", {}), "测试邮件已发出", { wait: { label: `正在经 ${value.host || "SMTP 服务器"} 发送测试邮件`, max: 25 } })}>发送测试邮件</Button>
            <ActionsWait wait={waitFor("test")} />
          </div>
        )}
        {dirty && <small className="text-[var(--weir-ink-3)]">未保存；先保存，再测试。</small>}
        {save.error && <Notice tone="bad">{save.error}</Notice>}
      </Form>
    </Section>
  );
}

type NotifyView = NotifySettings & {
  token_set: boolean;
  daily_brief?: DailyBriefConfig | null;
};

function parseAdminTgUserIDs(raw: string): { ids: number[]; error: string } {
  const tokens = raw
    .split(/[\s,，]+/)
    .map((s) => s.trim())
    .filter(Boolean);
  const seen = new Set<number>();
  const ids: number[] = [];
  for (const tok of tokens) {
    if (!/^[1-9]\d*$/.test(tok)) {
      return { ids: [], error: `「${tok}」不是有效的正整数 Telegram 用户 ID` };
    }
    const n = Number(tok);
    if (!Number.isSafeInteger(n) || n <= 0) {
      return { ids: [], error: `「${tok}」超出有效正整数范围` };
    }
    if (!seen.has(n)) {
      seen.add(n);
      ids.push(n);
    }
    if (ids.length > 20) {
      return { ids: [], error: "最多填写 20 个管理员 Telegram 用户 ID" };
    }
  }
  return { ids, error: "" };
}

export function NotifyCard() {
  const q = useQuery({
    queryKey: ["notify-settings"],
    queryFn: () => api("/admin/settings/notify") as Promise<NotifyView>,
    refetchInterval: (query) => (query.state.data?.interactive_enabled ? liveRefetch(15_000, 60_000) : false),
  });
  if (q.isPending || q.error)
    return (
        <Section title="Telegram 通知" description="Telegram 提醒只包含名称与数值，不含订阅地址或凭据。">
        <State loading={q.isPending} error={q.error} onRetry={() => q.refetch()} />
      </Section>
    );
  return <NotifyForm value={q.data} saved={() => q.refetch()} />;
}

function NotifyForm({ value, saved }: { value: NotifyView; saved: () => void }) {
  const formId = useId();
  const dailyBriefMissing = isDailyBriefMissing(value.daily_brief);
  const toDraft = (v: NotifyView) => buildNotifyDraft(v);
  const draft = useDraft(toDraft(value));
  const f = draft.value, setF = draft.set, dirty = draft.changed;
  const set = (p: Partial<typeof f>) => setF(previous => ({ ...previous, ...p }));
  const parsedTgIDs = parseAdminTgUserIDs(f.admin_tg_user_ids_text);
  const tgIDsError = parsedTgIDs.error || (f.interactive_enabled && parsedTgIDs.ids.length === 0 ? "启用快捷操作按钮时至少填写 1 个管理员 Telegram 用户 ID" : "");
  const dailyBriefTimeError = validateDailyBriefTime(f.daily_brief_time, {
    missing: dailyBriefMissing,
    touched: f.daily_brief_touched,
  });
  const interactiveMissingCreds = f.interactive_enabled && (!f.enabled || !f.chat_id.trim() || (!value.token_set && !f.bot_token.trim()));
  const save = useFormAction(
    () =>
      // 保留已在「提醒规则矩阵」里维护的阈值与离线开关；每日简报缺失且未改动时不提交该字段，避免覆盖服务端值。
      api("/admin/settings/notify", "PUT", buildNotifyPayload(f, value, parsedTgIDs.ids)),
    {
      ok: "已保存",
      invalidate: [["notify-settings"]],
      fields: {
        invalid_admin_tg_user_ids: "admin_tg_user_ids",
        invalid_daily_brief_time: "daily_brief_time",
      },
      onSuccess: () => { draft.commit(); saved(); },
    },
  );
  const { run, isBusy, waitFor } = useRowAction();
  const poller = value.poller_status;
  const saveDisabled = save.busy || !dirty || !!tgIDsError || !!dailyBriefTimeError || interactiveMissingCreds;
  const briefUnknown = dailyBriefMissing && !f.daily_brief_touched;
  const interactiveDesc = !f.enabled ? (
    <>先开启上面的 Telegram 通知。<br />
      <span className="whitespace-nowrap">仅出站长轮询</span>，<span className="whitespace-nowrap">不开放入站 Webhook</span>。
    </>
  ) : (
    <>
      通过<span className="whitespace-nowrap">出站长轮询</span>向 Telegram 拉取按钮点击，
      <span className="whitespace-nowrap">不开放入站 Webhook</span>；{"支持在消息中直接点按"}
      <span className="whitespace-nowrap">快捷处置按钮</span>。
    </>
  );
  const briefDesc = !f.enabled ? (briefUnknown ? "先开启上面的 Telegram 通知。（当前配置未知）" : "先开启上面的 Telegram 通知。") : briefUnknown ? "未知：后端尚未返回每日简报配置，未修改时保存其他设置不会提交此项。" : "每天按指定时间向管理员发送线路、自优化与待办摘要。";
  const briefHint = !f.enabled ? "先开启上面的 Telegram 通知。" : briefUnknown ? "当前状态未知 · 24 小时制 HH:MM（00:00–23:59）" : "24 小时制 HH:MM（00:00–23:59）";
  useSettingsSaveFooter(formId, { dirty, disabled: saveDisabled, busy: save.busy, onReset: () => setF(toDraft(value)) });
  return (
    <Section title="Telegram 通知" description="提醒只包含名称与数值，不含订阅地址或凭据；同一事件 24 小时内只提醒一次。">
      <Form id={formId} busy={save.busy} errors={save.errors} onSubmit={() => { if (tgIDsError || dailyBriefTimeError || interactiveMissingCreds) return; void save.submit(); }}>
        <Notice tone="info">
          各事件通道开关、VPS 离线与到期/用量通知阈值已统一并入 <TextLink render={<Link to="/system?tab=notify&setting=alert-rules" />}>提醒规则矩阵</TextLink>。
        </Notice>
        <div className="settings-group">
          <SwitchField placement="end" label="开启 Telegram 通知" checked={f.enabled} onCheckedChange={(enabled) => set({ enabled, ...(enabled ? {} : { interactive_enabled: false }) })} />
        </div>
        <FormGrid>
          <Field label="Bot Token" hint={value.token_set ? "已保存；留空则沿用。" : undefined}><PasswordInput autoComplete="off" disabled={!f.enabled} value={f.bot_token} onChange={(e) => set({ bot_token: e.target.value })} /></Field>
          <Field label="Chat ID"><Input disabled={!f.enabled} value={f.chat_id} onChange={(e) => set({ chat_id: e.target.value })} /></Field>
          <Field label="接口地址" hint="默认 https://api.telegram.org，可填自建反代。"><Input disabled={!f.enabled} value={f.api_base} onChange={(e) => set({ api_base: e.target.value })} /></Field>
        </FormGrid>
        <div className="settings-group">
          <SwitchField
            placement="end"
            label="Telegram 快捷操作按钮"
            description={interactiveDesc}
            checked={f.interactive_enabled}
            disabled={!f.enabled}
            onCheckedChange={(interactive_enabled) => set({ interactive_enabled })}
          />
        </div>
        <Field
          label="管理员 Telegram 用户 ID 白名单"
          name="admin_tg_user_ids"
          required={f.interactive_enabled}
          hint="用逗号、空格或换行分隔正整数 ID，最多 20 个；仅白名单内用户可执行快捷操作按钮。"
          customError={tgIDsError}
        >
          <Textarea
            mono
            rows={2}
            disabled={!f.enabled}
            placeholder="例如：123456789, 987654321"
            value={f.admin_tg_user_ids_text}
            onChange={(e) => set({ admin_tg_user_ids_text: e.target.value })}
          />
        </Field>
        {interactiveMissingCreds && <Notice tone="warn">启用快捷操作按钮须先开启 Telegram 通知并填写 Bot Token 与 Chat ID。</Notice>}
        <div className="settings-group">
          <SwitchField
            placement="end"
            label="每日简报"
            description={briefDesc}
            checked={f.daily_brief_enabled}
            disabled={!f.enabled}
            onCheckedChange={(daily_brief_enabled) => set({ daily_brief_enabled, daily_brief_touched: true })}
          />
        </div>
        <Field label="每日简报时间" name="daily_brief_time" hint={briefHint} customError={dailyBriefTimeError}>
          <Input
            type="text"
            inputMode="numeric"
            disabled={!f.enabled}
            placeholder={dailyBriefMissing && !f.daily_brief_touched ? "未知（HH:MM）" : "09:00"}
            value={f.daily_brief_time}
            onChange={(e) => set({ daily_brief_time: e.target.value, daily_brief_touched: true })}
          />
        </Field>
        {poller && (
          <div className="stack gap-2 rounded-[var(--weir-radius)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] p-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="text-meta font-medium text-[var(--weir-ink-2)]">出站长轮询状态</span>
              <Badge
                variant="status"
                tone={poller.webhook_conflict || poller.last_error ? "bad" : poller.running ? "ok" : "neutral"}
              >
                <StatusLamp tone={poller.webhook_conflict || poller.last_error ? "bad" : poller.running ? "ok" : "off"} />
                {poller.webhook_conflict ? "409 Webhook 冲突" : poller.running ? "运行中" : poller.last_error ? "轮询异常" : value.interactive_enabled ? "未运行" : "未启用"}
              </Badge>
            </div>
            <small className="text-fine text-[var(--weir-ink-3)]">
              最近更新：{poller.updated_at ? date(poller.updated_at) : "尚无记录"}
            </small>
            {poller.webhook_conflict ? (
              <Notice tone="bad">
                检测到 409 Webhook 冲突：该 Bot 当前已配置 Webhook，Telegram 不允许同时启用 getUpdates 长轮询。请先清除 Webhook 后再保存重启。
                {poller.last_error ? `（${poller.last_error}）` : ""}
              </Notice>
            ) : poller.last_error ? (
              <Notice tone="warn">最近轮询异常：{poller.last_error}</Notice>
            ) : null}
          </div>
        )}
        {value.enabled && value.token_set && (
          <div className="actions">
            <Button type="button" variant="outline" disabled={isBusy() || dirty} busy={isBusy("test")} busyText="正在发送…" onClick={() => void run("test", () => api("/admin/settings/notify/test", "POST", {}), "测试通知已发出", { wait: { label: "正在发送测试通知", max: 15 } })}>发送测试通知</Button>
            <ActionsWait wait={waitFor("test")} />
          </div>
        )}
        {dirty && <small className="text-[var(--weir-ink-3)]">未保存；先保存，再测试。</small>}
        {save.error && <Notice tone="bad">{save.error}</Notice>}
      </Form>
    </Section>
  );
}

interface WebdavView { revision: string; url: string; username: string; password_set: boolean; keep: number; auto: boolean; hours: number; last_run_at?: string | null; last_error?: string }
interface WebdavFile { name: string; size: number; modified?: string }
interface ImportStats { sources: number; nodes: number; profiles: number; templates: number; skipped: string[] | null }
interface BackupPreview { preview_token: string; digest: string; expires_at: string; added: ImportStats; overwritten: number; deleted: number }

function BackupPreviewNotice({ value }: { value: BackupPreview }) {
  const s = value.added;
  return <Notice>
    将新增 {s.sources} 个订阅源、{s.nodes} 个手动节点、{s.profiles} 个订阅组、{s.templates} 个模板。
    覆盖 {value.overwritten} 项，删除 {value.deleted} 项。现有对象与订阅地址保持不变。
    <br />预览有效至 {date(value.expires_at)}；数据或文件变化后需要重新预览。
    <br />文件摘要：<code className="break-all">{value.digest}</code>
    {!!s.skipped?.length && <><br />跳过 {s.skipped.length} 项：{s.skipped.join("；")}</>}
  </Notice>;
}

// 备份只有一个入口「立即备份」：已保存 WebDAV 时上传到 WebDAV，否则下载到本机；下载到本机始终在右侧菜单里。
// 立即备份使用已保存的 WebDAV 设置，正在编辑的设置不影响它。
export function BackupCard() {
  const q = useQuery({ queryKey: ["webdav"], queryFn: () => api("/admin/backup/webdav") as Promise<WebdavView> });
  const { run, isBusy, waitFor } = useRowAction();
  const [webdavOpen, setWebdavOpen] = useState(false);
  const remote = !!q.data?.url;
  const download = () => void run("export", exportBackup, "备份文件已下载", { fail: "导出失败" });
  const upload = () => void run("run", (track) => api("/admin/backup/webdav/run", "POST", {}, track), "备份已上传", { wait: { label: "正在上传备份到 WebDAV", max: 30 } }).then((ok) => { if (ok) void q.refetch(); });
  const last = q.data ? (q.data.last_error ? `上次 WebDAV 备份失败：${q.data.last_error}` : q.data.last_run_at ? `上次 WebDAV 备份：${date(q.data.last_run_at)}` : remote ? "WebDAV 还没有备份过" : "未配置 WebDAV，立即备份会下载到本机") : "";
  return (
    <Section title="备份与恢复" description="订阅源、手动节点、订阅组与规则模板。导入只新增，不删除现有数据；用户与 VPS 不在备份里。">
      <div className="actions">
        <SplitButton size="default" variant="default" disabled={isBusy() || q.isPending} menuLabel="其他备份方式"
          main={<Button disabled={isBusy() || q.isPending} busy={isBusy("run") || isBusy("export")} busyText="正在备份…" onClick={remote ? upload : download}><Download />立即备份</Button>}
          items={[{ label: "下载备份文件到本机", icon: <Download />, onSelect: download, disabled: !remote }]} />
        <ActionsWait wait={waitFor("run") || waitFor("export")} />
      </div>
      {q.error ? <Notice tone="bad">读取 WebDAV 设置失败：{q.error instanceof Error ? q.error.message : String(q.error)}</Notice> : last && <small className={q.data?.last_error ? "text-[var(--weir-bad-ink)]" : "text-[var(--weir-ink-3)]"}>{last}</small>}
      <Collapsible variant="section" title="WebDAV 自动备份" open={webdavOpen} onOpenChange={setWebdavOpen} summary={q.data ? (q.data.url ? (q.data.auto ? `每 ${q.data.hours} 小时` : "未开启自动") : "未配置") : undefined}>
        {q.isPending || q.error ? <State loading={q.isPending} error={q.error} onRetry={() => q.refetch()} /> : <WebdavForm value={q.data} active={webdavOpen} saved={() => q.refetch()} />}
      </Collapsible>
      <Collapsible variant="section" title="从文件恢复">
        <ImportForm />
      </Collapsible>
    </Section>
  );
}

function StatsNotice({ s }: { s: ImportStats }) {
  return (
    <Notice tone="ok">
      已导入：{s.sources} 个订阅源、{s.nodes} 个手动节点、{s.profiles} 个订阅组、{s.templates} 个模板。
      {(s.skipped ?? []).length > 0 && (
        <>
          <br />跳过 {s.skipped!.length} 项：{s.skipped!.slice(0, 5).join("；")}
          {s.skipped!.length > 5 ? "…" : ""}
        </>
      )}
    </Notice>
  );
}

async function exportBackup() {
  const res = await fetch("/api/v1/admin/backup/export", { credentials: "same-origin" });
  if (!res.ok) throw new Error("导出失败，请重试。");
  const name = /filename="([^"]+)"/.exec(res.headers.get("Content-Disposition") ?? "")?.[1] ?? "weir-subscriptions.json";
  saveBlob(await res.blob(), name);
}

function ImportForm() {
  const confirm = useConfirm();
  const [content, setContent] = useState("");
  const [fileError, setFileError] = useState("");
  const [re, setRe] = useState(emptyReauth);
  const [stats, setStats] = useState<ImportStats | null>(null);
  const [preview, setPreview] = useState<BackupPreview | null>(null);
  const parse = useFormAction(() => api("/admin/backup/import/preview", "POST", { content }) as Promise<BackupPreview>, { onSuccess: setPreview });
  const changeContent = (value: string) => { setContent(value); setPreview(null); setStats(null); };
  const save = useReauthAction(() => api("/admin/backup/import", "POST", { content, preview_token: preview?.preview_token, ...re }) as Promise<ImportStats>, {
    ok: "导入完成",
    fields: { invalid_backup: "content", invalid_inventory: "content" },
    onSuccess: (result) => { setStats(result); setPreview(null); setRe(emptyReauth); },
    onError: () => setPreview(null),
  });
  return (
    <Form busy={save.busy || parse.busy} errors={preview ? save.errors : parse.errors} onSubmit={async () => {
      if (!preview) { await parse.submit(); return; }
      if (await confirm({ title: "确认导入预览中的备份？", description: "按上述清单新增数据；执行失败会完整回滚。", confirmText: "确认导入" })) await save.submit();
    }}>
      <Field label="导入备份" name="content" hint="粘贴备份文件内容，或在下方选择文件。" customError={content && !content.trim() ? "请输入备份内容" : ""}>
        <Textarea required rows={4} className="font-mono text-meta" value={content} onChange={(e) => changeContent(e.target.value)} />
      </Field>
      <Field label="选择备份文件" error={fileError}>
        <FilePicker accept="application/json,.json" onError={setFileError} onFile={async (file) => { setFileError(""); changeContent(await file.text()); }}>
          选择备份文件（.json），或拖到这里
        </FilePicker>
      </Field>
      {preview && <><BackupPreviewNotice value={preview} /><Reauth value={re} onChange={setRe} /></>}
      <div className="actions">
        <Button type="submit" disabled={save.busy || parse.busy} busy={save.busy || parse.busy} busyText={preview ? "正在导入…" : "正在解析…"}>{preview ? "确认导入" : "解析预览"}</Button>
      </div>
      {parse.error && <Notice tone="bad">{parse.error}</Notice>}
      {save.error && <Notice tone="bad">{save.error}</Notice>}
      {stats && <StatsNotice s={stats} />}
    </Form>
  );
}

function WebdavForm({ value, active, saved }: { value: WebdavView; active: boolean; saved: () => void }) {
  const formId = useId();
  const confirm = useConfirm();
  // 从 WebDAV 导入备份单独一个表单，要求当前密码；保存设置不需要
  const restoreForm = useRef<HTMLFormElement>(null);
  const draft=useDraft({url:value.url,username:value.username,password:"",keep:String(value.keep),auto:value.auto,hours:String(value.hours)});
 const f=draft.value,setF=draft.set;
  const [re, setRe] = useState(emptyReauth);
  const [files, setFiles] = useState<WebdavFile[] | null>(null);
  const [stats, setStats] = useState<ImportStats | null>(null);
  const dirty=draft.changed;
  const [revision, setRevision] = useState("");
  const set = (p: Partial<typeof f>) => { setF({ ...f, ...p }); setFiles(null); setRevision(""); };
  const save = useFormAction(() => api("/admin/backup/webdav", "PUT", { ...f, keep: Number(f.keep) || 10, hours: Number(f.hours) || 24 }), {
    ok: "已保存",
    fields: { invalid_webdav_url: "url" },
    onSuccess: () => { const clean = { ...f, password: "" }; draft.commit(clean); setFiles(null); setRevision(""); saved(); },
  });
  // 要导入的文件：用 ref 传给请求，避免读到上一次渲染的值；state 只用于按钮文案
  const target = useRef("");
  const [restoring, setRestoring] = useState("");
  const [preview, setPreview] = useState<BackupPreview | null>(null);
  const parse = useFormAction(() => api("/admin/backup/webdav/restore/preview", "POST", { file: target.current, revision }) as Promise<BackupPreview>, { onSuccess: setPreview });
  const restore = useReauthAction(() => api("/admin/backup/webdav/restore", "POST", { file: target.current, revision, preview_token: preview?.preview_token, ...re }) as Promise<ImportStats>, {
    ok: "导入完成", onSuccess: (result) => { setStats(result); setPreview(null); setRe(emptyReauth); }, onError: () => setPreview(null),
  });
  const { run, isBusy, waitFor } = useRowAction();
  const busy = save.busy || restore.busy || parse.busy || isBusy();
  useSettingsSaveFooter(formId, { dirty, disabled: busy || !dirty, busy: save.busy, active });
  return (
    <>
      <Form id={formId} busy={busy} errors={save.errors} onSubmit={() => void save.submit()}>
        <FormGrid>
          <Field label="目录地址" name="url" hint="例如 https://dav.example.com/backup"><Input type="url" value={f.url} onChange={(e) => set({ url: e.target.value })} /></Field>
          <Field label="用户名"><Input autoComplete="off" value={f.username} onChange={(e) => set({ username: e.target.value })} /></Field>
          <Field label="密码" hint={value.password_set ? "已保存；留空则沿用。" : undefined}><PasswordInput autoComplete="new-password" value={f.password} onChange={(e) => set({ password: e.target.value })} /></Field>
          <Field label="保留份数" customError={rangeError(f.keep, 1, 100, "份")}><Input inputMode="numeric" value={f.keep} onChange={(e) => set({ keep: e.target.value.replace(/\D/g, "") })} /></Field>
          <Field label="自动备份间隔（小时）" customError={rangeError(f.hours, 1, 720, "小时")}><Input inputMode="numeric" value={f.hours} onChange={(e) => set({ hours: e.target.value.replace(/\D/g, "") })} /></Field>
        </FormGrid>
        <div className="settings-group">
          <SwitchField placement="end" label="自动备份" checked={f.auto} onCheckedChange={(auto) => set({ auto })} />
        </div>
        {save.error && <Notice tone="bad">{save.error}</Notice>}
        {value.url && (
          <div className="actions">
            <Button type="button" variant="outline" disabled={busy || dirty} busy={isBusy("files")} busyText="正在读取…" onClick={() => void run("files", async () => { const result = await api("/admin/backup/webdav/files"); setFiles(result.files); setRevision(result.revision); }, undefined, { wait: { label: "正在读取 WebDAV 目录", max: 30 } })}>从 WebDAV 恢复</Button>
            <ActionsWait wait={waitFor("files")} />
          </div>
        )}
      </Form>
      {dirty && value.url && <small className="text-[var(--weir-ink-3)]">恢复读取的是已保存的目录；改了地址先保存。</small>}
      {files &&
        (files.length === 0 ? (
          <State empty="目录里还没有备份" />
        ) : (
          <Form ref={restoreForm} busy={restore.busy || parse.busy} errors={restore.errors} onSubmit={async () => {
            if (!preview || dirty) return;
            if (await confirm({ title: `从 ${target.current} 导入？`, description: "将按预览清单新增数据，执行失败会完整回滚。", confirmText: "确认导入" })) await restore.submit();
          }}>
            <ul className="stack">
              {files.map((file) => (
                <li key={file.name} className="flex items-center justify-between gap-2">
                  <span className="min-w-0"><code className="text-meta">{file.name}</code><small className="block text-[var(--weir-ink-3)]">{file.modified || "时间未知"} · {file.size ? `${Math.round(file.size / 1024)} KiB` : "大小未知"}</small></span>
                  <Button
                    type="button"
                    size="sm"
                    variant="outline"
                    disabled={busy || dirty || !revision}
                    onClick={async () => {
                      target.current = file.name;
                      setRestoring(file.name);
                      setPreview(null);
                      setStats(null);
                      void parse.submit();
                    }}
                    busy={parse.busy && restoring === file.name}
                    busyText="正在解析…"
                  >
                    预览这份
                  </Button>
                </li>
              ))}
            </ul>
            {parse.error && <Notice tone="bad">{parse.error}</Notice>}
            {preview && <>
              <BackupPreviewNotice value={preview} />
              <Reauth value={re} onChange={setRe} reason="确认导入前验证管理员身份。" />
              <Button type="submit" disabled={busy || dirty} busy={restore.busy} busyText="正在导入…">确认导入</Button>
            </>}
            {restore.error && <Notice tone="bad">{restore.error}</Notice>}
            {stats && <StatsNotice s={stats} />}
          </Form>
        ))}
    </>
  );
}

interface APIToken { id: number; name: string; created_at: string; last_used_at?: string }

export function APITokensCard() {
  const confirm = useConfirm();
  const { masked } = usePrivacy();
  const q = useQuery({ queryKey: ["api-tokens"], queryFn: async () => (await api("/admin/api-tokens")).items as APIToken[] });
  const [name, setName] = useState("");
  const [re, setRe] = useState(emptyReauth);
  const [created, setCreated] = useState("");
  const [open, setOpen] = useState(false);
  const { run, isBusy } = useRowAction<number>({ refetch: q.refetch });
  const create = useReauthAction(() => api("/admin/api-tokens", "POST", { name: name.trim(), ...re }) as Promise<{ token: string }>, {
    ok: "已创建",
    refetch: q.refetch,
    onSuccess: (r) => {
      setCreated(r.token);
      setName("");
      setOpen(true);
    },
  });
  return (
    <Section title="API 令牌" description="脚本可用 Authorization: Bearer <令牌> 调用 /api/ext/v1 管理订阅源、手动节点与订阅组；不能访问用户、VPS 与系统设置。">
      {q.isPending || q.error ? (
        <State loading={q.isPending} error={q.error} onRetry={() => q.refetch()} />
      ) : q.data.length === 0 ? (
        <PageState
          kind="empty"
          title="还没有 API 令牌"
          detail="给脚本或其他程序调用 Weir 接口时才需要。"
          action={<Button onClick={() => setOpen(true)}><Plus />新建令牌</Button>}
        />
      ) : (
        <>
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span className="text-meta text-[var(--weir-ink-3)]">共 {q.data.length} 个令牌</span>
            <Button size="sm" onClick={() => setOpen(true)}><Plus />新建令牌</Button>
          </div>
          <ul className="stack">
            {q.data.map((t) => (
              <li key={t.id} className="flex items-center justify-between gap-2">
                <span>
                  {t.name}
                  <small className="block text-[var(--weir-ink-3)]">创建 {date(t.created_at)} · 最近使用 {t.last_used_at ? date(t.last_used_at) : "从未使用"}</small>
                </span>
                <Button
                  size="icon-sm"
                  variant="destructive"
                  aria-label={"撤销 " + t.name}
                  disabled={isBusy()}
                  busy={isBusy(t.id)}
                  busyText="正在撤销"
                  onClick={async () => (await confirm({ title: `撤销令牌「${t.name}」？`, description: "使用它的脚本会立即失效。", confirmText: "撤销", tone: "danger" })) && run(t.id, () => api("/admin/api-tokens/" + t.id, "DELETE"), "已撤销")}
                >
                  <Trash2 />
                </Button>
              </li>
            ))}
          </ul>
        </>
      )}
      <Dialog open={open} onOpenChange={(v) => !v && !create.busy && setOpen(false)}>
        <DialogContent>
          <DialogTitle>{created ? "令牌已创建" : "新建令牌"}</DialogTitle>
          <DialogDescription>{created ? "令牌只显示这一次，请复制保存后确认关闭。" : "令牌只能访问订阅数据接口。"}</DialogDescription>
          {created ? <CopyField label="新令牌" value={created} displayValue={masked ? "••••••••" : created} /> : <Form busy={create.busy} errors={create.errors} onSubmit={() => void create.submit()}>
            <Field label="新令牌名称" customError={name && !name.trim() ? "请输入新令牌名称" : ""}><Input required maxLength={100} autoComplete="off" data-1p-ignore data-lpignore="true" value={name} onChange={(e) => setName(e.target.value)} /></Field>
            <Reauth value={re} onChange={setRe} />
            <DialogFooter error={create.error}><Button type="button" variant="outline" disabled={create.busy} onClick={() => setOpen(false)}>取消</Button><Button type="submit" disabled={create.busy} busy={create.busy} busyText="正在创建…">创建令牌</Button></DialogFooter>
          </Form>}
          {created && <DialogFooter><Button onClick={() => { setCreated(""); setRe(emptyReauth); setOpen(false); }}>我已保存</Button></DialogFooter>}
        </DialogContent>
      </Dialog>
    </Section>
  );
}
