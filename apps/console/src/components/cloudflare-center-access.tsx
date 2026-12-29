// Cloudflare「中心接入」卡片：按灰度顺序完成 WAF 跳过规则、测试子域名与主域名橙云切换。
// 仅管理员可见；WAF 未装时仅禁用主域名开启，已开启时随时可关闭回滚；卸载 WAF 与关闭主域名均需二次确认。
import { useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import {
  ActionGroup,
  Badge,
  Button,
  Field,
  Form,
  Input,
  InsetRow,
  InsetRows,
  Notice,
  StatusLamp,
  SwitchField,
  useConfirm,
  type LampTone,
} from "@weir/ui";
import { api, ApiError } from "../api";
import { useFormAction, useRowAction } from "../lib/action";
import { useDraft } from "../lib/dirty";
import { date } from "../lib/models";
import { formatHost, maskSensitiveText, usePrivacy } from "../lib/privacy";
import { useQuery } from "../lib/query";
import { useIsAdmin } from "../lib/role";
import { State } from "./feedback";
import { Section } from "./system-settings";

export interface CFCenterRecord {
  hostname: string;
  record_id: string;
  created: boolean;
  original_proxied: boolean;
  proxied: boolean;
  ip: string;
  updated_at: string;
}

export interface CFCenterAccess {
  configured: boolean;
  hostname: string;
  test_hostname: string;
  main: CFCenterRecord | null;
  test: CFCenterRecord | null;
  waf: {
    status: "not_installed" | "installed" | "missing" | "error";
    rule_id: string;
    ruleset_id: string;
    hosts: string[];
    installed_at: string | null;
    error: string;
    notes: string[];
  };
  zone: {
    plan: string;
    ssl_mode: string;
  };
  missing: string[];
  checked_at: string | null;
  last_error: string;
}

interface ActionErrorState {
  message: string;
  missing: string[];
}

function asStringArray(v: unknown): string[] {
  if (!Array.isArray(v)) return [];
  return v.filter((item): item is string => typeof item === "string" && item.trim().length > 0).map((s) => s.trim());
}

function extractApiErrorDetail(err: unknown): ActionErrorState {
  const fallback = err instanceof Error ? err.message : String(err);
  if (!(err instanceof ApiError)) return { message: fallback, missing: [] };
  const detail = err.extra?.detail;
  const missingFromExtra = asStringArray(err.extra?.missing);
  const missingFromDetail =
    detail && typeof detail === "object" ? asStringArray((detail as Record<string, unknown>).missing) : [];
  return {
    message: err.message,
    missing: missingFromExtra.length > 0 ? missingFromExtra : missingFromDetail,
  };
}

export const TEST_HOSTNAME_ERROR_FIELDS = {
  invalid_test_hostname: "test_hostname",
  cf_host_out_of_zone: "test_hostname",
  cf_test_record_active: "test_hostname",
} as const;

export function isMainProxySwitchDisabled(opts: {
  busy: boolean;
  hasHostname: boolean;
  wafInstalled: boolean;
  proxied: boolean;
}): boolean {
  return opts.busy || !opts.hasHostname || (!opts.wafInstalled && !opts.proxied);
}

export function isTestProxySwitchDisabled(opts: {
  busy: boolean;
  testDirty: boolean;
  hasSavedHost: boolean;
  proxied: boolean;
}): boolean {
  return opts.busy || (!opts.proxied && (opts.testDirty || !opts.hasSavedHost));
}

export function sslModeMeta(mode: string | null | undefined): { label: string; isInsecure: boolean } {
  const raw = (mode ?? "").trim();
  const lower = raw.toLowerCase();
  if (!raw || lower === "unknown") return { label: "未知", isInsecure: false };
  if (lower === "full" || lower === "strict") return { label: raw, isInsecure: false };
  return { label: raw, isInsecure: true };
}

function wafStatusMeta(status: string | null | undefined): {
  label: string;
  tone: "ok" | "warn" | "bad" | "neutral";
  lamp: LampTone;
} {
  switch (status) {
    case "installed":
      return { label: "已安装", tone: "ok", lamp: "ok" };
    case "not_installed":
      return { label: "未安装", tone: "neutral", lamp: "off" };
    case "missing":
      return { label: "规则已在 CF 上被删除", tone: "warn", lamp: "warn" };
    case "error":
      return { label: "异常", tone: "bad", lamp: "bad" };
    default:
      return { label: "未知", tone: "neutral", lamp: "unknown" };
  }
}

export function CloudflareCenterAccess() {
  const isAdmin = useIsAdmin();
  const q = useQuery({
    queryKey: ["cloudflare-center-access"],
    queryFn: () => api("/admin/settings/cloudflare/center-access") as Promise<CFCenterAccess>,
    enabled: isAdmin,
  });

  if (!isAdmin) return null;

  return (
    <Section
      sub
      title="中心接入"
      description="按灰度顺序把控制中心接入 Cloudflare 橙云，并在下方单独配置 VPS 灰云直连地址。"
    >
      {q.isPending || q.error || !q.data ? (
        <State loading={q.isPending} error={q.error} onRetry={() => void q.refetch()} />
      ) : (
        <CloudflareCenterAccessBody value={q.data} refetch={() => void q.refetch()} />
      )}
    </Section>
  );
}

function CloudflareCenterAccessBody({ value, refetch }: { value: CFCenterAccess; refetch: () => void }) {
  const client = useQueryClient();
  const confirm = useConfirm();
  const { masked } = usePrivacy();
  const [actionError, setActionError] = useState<ActionErrorState | null>(null);
  const [testFormMissing, setTestFormMissing] = useState<string[]>([]);

  const testDraft = useDraft({ test_hostname: value.test_hostname ?? "" });
  const testDirty = testDraft.changed;

  const { run, isBusy } = useRowAction<string>();

  const applyUpdate = (next: CFCenterAccess) => {
    client.setQueryData<CFCenterAccess>(["cloudflare-center-access"], next);
    testDraft.commit({ test_hostname: next.test_hostname ?? "" });
    refetch();
  };

  const invalidateAccess = async () => {
    try {
      await client.invalidateQueries({ queryKey: ["cloudflare-center-access"] });
    } catch {
      // 保留原始业务错误，不让缓存失效异常覆盖它
    }
  };

  const saveTest = useFormAction(
    () =>
      api("/admin/settings/cloudflare/center-access", "PUT", {
        test_hostname: testDraft.value.test_hostname.trim(),
      }) as Promise<CFCenterAccess>,
    {
      ok: "测试子域名已保存",
      fields: TEST_HOSTNAME_ERROR_FIELDS,
      onSuccess: (saved) => {
        setActionError(null);
        setTestFormMissing([]);
        applyUpdate(saved);
      },
      onError: (err) => {
        setActionError(null);
        const detail = extractApiErrorDetail(err);
        setTestFormMissing(detail.missing);
        void invalidateAccess();
      },
    },
  );

  const runAccessAction = async (
    key: string,
    fn: () => Promise<CFCenterAccess>,
    okText: string,
    failText: string,
  ) => {
    setActionError(null);
    await run(
      key,
      async () => {
        try {
          const next = await fn();
          applyUpdate(next);
          return next;
        } catch (err) {
          setActionError(extractApiErrorDetail(err));
          await invalidateAccess();
          throw err;
        }
      },
      okText,
      { fail: failText },
    );
  };

  const handleCheck = () =>
    runAccessAction(
      "check",
      () => api("/admin/settings/cloudflare/center-access/check", "POST", {}) as Promise<CFCenterAccess>,
      "已重新检查中心接入状态",
      "检查中心接入状态失败",
    );

  const handleWaf = async (action: "install" | "uninstall") => {
    if (action === "uninstall") {
      const ok = await confirm({
        title: "卸载订阅路由 WAF 跳过规则？",
        description: "卸载后订阅请求可能被 Cloudflare WAF 或人机质询拦截；若主域名仍开启橙云，请先确认影响。",
        confirmText: "卸载",
        tone: "danger",
      });
      if (!ok) return;
    }
    await runAccessAction(
      action === "install" ? "waf-install" : "waf-uninstall",
      () =>
        api("/admin/settings/cloudflare/center-access/waf", "POST", { action }) as Promise<CFCenterAccess>,
      action === "install" ? "已安装订阅路由 WAF 跳过规则" : "已卸载订阅路由 WAF 跳过规则",
      action === "install" ? "安装 WAF 跳过规则失败" : "卸载 WAF 跳过规则失败",
    );
  };

  const handleProxy = async (target: "test" | "main", proxied: boolean) => {
    if (target === "main" && !proxied) {
      const created = Boolean(value.main?.created);
      const restoreLabel = value.main?.original_proxied ? "橙云代理" : "灰云直连";
      const ok = await confirm({
        title: "关闭主域名经 Cloudflare 接入？",
        description: created
          ? "该 DNS 记录由 Weir 新建，关闭后将删除 Weir 新建的记录。"
          : `关闭后将恢复主域名记录原来的代理状态（${restoreLabel}）。`,
        confirmText: "确认关闭",
        tone: "danger",
      });
      if (!ok) return;
    }
    await runAccessAction(
      `proxy-${target}`,
      () =>
        api("/admin/settings/cloudflare/center-access/proxy", "POST", {
          target,
          proxied,
        }) as Promise<CFCenterAccess>,
      proxied
        ? `${target === "main" ? "主域名" : "测试子域名"}已开启经 CF`
        : `${target === "main" ? "主域名" : "测试子域名"}已关闭经 CF`,
      "切换 Cloudflare 代理状态失败",
    );
  };

  const busy = saveTest.busy || isBusy();
  const planText = value.zone?.plan?.trim() && value.zone.plan.trim().toLowerCase() !== "unknown" ? value.zone.plan.trim() : "未知";
  const ssl = sslModeMeta(value.zone?.ssl_mode);
  const wafMeta = wafStatusMeta(value.waf?.status);
  const wafInstalled = value.waf?.status === "installed";
  const wafHosts = Array.isArray(value.waf?.hosts) ? value.waf.hosts.filter(Boolean) : [];
  const wafNotes = Array.isArray(value.waf?.notes) ? value.waf.notes.filter(Boolean) : [];
  const missingItems = Array.isArray(value.missing) ? value.missing.filter(Boolean) : [];
  const mainHostText = value.hostname ? formatHost(value.hostname, masked) : "未知";
  const testSavedHost = value.test_hostname?.trim() ?? "";
  const testProxied = Boolean(value.test?.proxied);
  const mainProxied = Boolean(value.main?.proxied);

  const testBadge = value.test?.proxied
    ? { label: "经 CF", tone: "ok" as const, lamp: "ok" as LampTone }
    : value.test
      ? { label: "未经 CF", tone: "neutral" as const, lamp: "off" as LampTone }
      : { label: "未记录", tone: "neutral" as const, lamp: "unknown" as LampTone };

  const mainBadge = value.main?.proxied
    ? { label: "经 CF", tone: "ok" as const, lamp: "ok" as LampTone }
    : value.main
      ? { label: "未经 CF", tone: "neutral" as const, lamp: "off" as LampTone }
      : { label: "未记录", tone: "neutral" as const, lamp: "unknown" as LampTone };

  return (
    <div className="stack">
      {!value.configured ? (
        <Notice tone="info">当前 Cloudflare 账号尚未完成中心接入配置，请先完善上方凭据与域名并保存。</Notice>
      ) : (
        <>
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1.5 text-meta">
              <span className="text-[var(--weir-ink-2)]">
                套餐：<strong className="font-medium text-[var(--weir-ink)]">{planText}</strong>
              </span>
              <span className="inline-flex flex-wrap items-center gap-1.5 text-[var(--weir-ink-2)]">
                SSL 模式：
                <strong className={ssl.isInsecure ? "font-medium text-[var(--weir-bad-ink)]" : "font-medium text-[var(--weir-ink)]"}>
                  {ssl.label}
                </strong>
                {ssl.isInsecure && (
                  <Badge variant="soft" tone="bad">
                    需改为 Full 或 Full (strict)
                  </Badge>
                )}
              </span>
              <span className="text-[var(--weir-ink-3)]">
                最近检查：{value.checked_at ? date(value.checked_at) : "未知"}
              </span>
            </div>
            <Button
              type="button"
              size="sm"
              variant="outline"
              disabled={busy}
              busy={isBusy("check")}
              busyText="正在检查…"
              onClick={() => void handleCheck()}
            >
              重新检查
            </Button>
          </div>

          {ssl.isInsecure && (
            <Notice tone="bad">
              当前 Cloudflare SSL/TLS 模式为 <strong>{ssl.label}</strong>，需改为 <strong>Full</strong> 或 <strong>Full (strict)</strong>。
            </Notice>
          )}

          {value.last_error && (
            <Notice tone="bad">最近一次中心接入异常：{maskSensitiveText(value.last_error, masked)}</Notice>
          )}

          {actionError && (
            <Notice tone="bad">
              <div className="stack-tight">
                <span>{maskSensitiveText(actionError.message, masked)}</span>
                {actionError.missing.length > 0 && (
                  <ul className="m-0 list-disc pl-5">
                    {actionError.missing.map((item) => (
                      <li key={item}>{item}</li>
                    ))}
                  </ul>
                )}
              </div>
            </Notice>
          )}

          {missingItems.length > 0 && (
            <Notice tone="warn">
              <div className="stack-tight">
                <strong>检测到以下缺项或待补权限：</strong>
                <ul className="m-0 list-disc pl-5">
                  {missingItems.map((item) => (
                    <li key={item}>{item}</li>
                  ))}
                </ul>
              </div>
            </Notice>
          )}

          <InsetRows className="rounded-[var(--weir-radius)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] px-[var(--weir-space-4)]">
            <InsetRow className="flex flex-col gap-2 sm:flex-row sm:items-start sm:justify-between">
              <div className="min-w-0 flex-1 stack-tight">
                <div className="flex flex-wrap items-center gap-2">
                  <strong className="text-body">第 1 步 · 订阅路由 WAF 跳过规则</strong>
                  <Badge variant="status" tone={wafMeta.tone}>
                    <StatusLamp size="sm" tone={wafMeta.lamp} />
                    {wafMeta.label}
                  </Badge>
                </div>
                {wafInstalled && (
                  <small className="block text-[var(--weir-ink-3)]">
                    作用主机：{wafHosts.length > 0 ? wafHosts.map((h) => formatHost(h, masked)).join("、") : "未知"}
                    {" · "}安装于 {value.waf.installed_at ? date(value.waf.installed_at) : "未知"}
                  </small>
                )}
                {value.waf?.error && (
                  <small className="block text-[var(--weir-bad-ink)]">
                    {maskSensitiveText(value.waf.error, masked)}
                  </small>
                )}
                {wafNotes.map((note, idx) => (
                  <small key={idx} className="block text-[var(--weir-ink-3)]">
                    {maskSensitiveText(note, masked)}
                  </small>
                ))}
              </div>
              <div className="shrink-0 self-start sm:self-center">
                {wafInstalled ? (
                  <Button
                    type="button"
                    size="sm"
                    variant="outline"
                    disabled={busy}
                    busy={isBusy("waf-uninstall")}
                    busyText="正在卸载…"
                    onClick={() => void handleWaf("uninstall")}
                  >
                    卸载
                  </Button>
                ) : (
                  <Button
                    type="button"
                    size="sm"
                    disabled={busy}
                    busy={isBusy("waf-install")}
                    busyText="正在安装…"
                    onClick={() => void handleWaf("install")}
                  >
                    {value.waf?.status === "missing" ? "重新安装" : "安装"}
                  </Button>
                )}
              </div>
            </InsetRow>

            <InsetRow className="stack-tight">
              <div className="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <strong className="text-body">第 2 步 · 测试子域名</strong>
                    <Badge variant="status" tone={testBadge.tone}>
                      <StatusLamp size="sm" tone={testBadge.lamp} />
                      {testBadge.label}
                    </Badge>
                  </div>
                  {value.test?.proxied && (
                    <small className="block text-[var(--weir-ink-3)]">
                      记录 IP：{value.test.ip ? formatHost(value.test.ip, masked) : "未知"}
                      {" · "}更新于 {value.test.updated_at ? date(value.test.updated_at) : "未知"}
                    </small>
                  )}
                </div>
                <SwitchField
                  placement="end"
                  className="shrink-0 gap-3"
                  label="经 CF"
                  description={
                    testProxied
                      ? undefined
                      : testDirty
                        ? "请先保存测试子域名"
                        : !testSavedHost
                          ? "请先填写并保存测试子域名"
                          : undefined
                  }
                  checked={testProxied}
                  disabled={isTestProxySwitchDisabled({
                    busy,
                    testDirty,
                    hasSavedHost: Boolean(testSavedHost),
                    proxied: testProxied,
                  })}
                  onCheckedChange={(proxied) => void handleProxy("test", proxied)}
                />
              </div>

              <Form
                busy={saveTest.busy}
                errors={saveTest.errors}
                onSubmit={() => {
                  setTestFormMissing([]);
                  void saveTest.submit();
                }}
              >
                <div className="flex flex-col gap-2 sm:flex-row sm:items-end">
                  <div className="min-w-0 flex-1">
                    <Field label="测试子域名" name="test_hostname">
                      <Input
                        autoComplete="off"
                        className="font-[family-name:var(--weir-mono)]"
                        placeholder="test.example.com"
                        disabled={busy}
                        value={testDraft.value.test_hostname}
                        onChange={(e) => testDraft.set({ test_hostname: e.target.value })}
                      />
                    </Field>
                  </div>
                  <ActionGroup className="shrink-0">
                    <Button
                      type="submit"
                      size="sm"
                      variant="outline"
                      disabled={busy || !testDirty}
                      busy={saveTest.busy}
                      busyText="正在保存…"
                    >
                      保存
                    </Button>
                    {testDirty && (
                      <Button type="button" size="sm" variant="ghost" disabled={busy} onClick={testDraft.reset}>
                        放弃
                      </Button>
                    )}
                  </ActionGroup>
                </div>
                {saveTest.error && (
                  <Notice tone="bad">
                    <div className="stack-tight">
                      <span>{saveTest.error}</span>
                      {testFormMissing.length > 0 && (
                        <ul className="m-0 list-disc pl-5">
                          {testFormMissing.map((item) => (
                            <li key={item}>{item}</li>
                          ))}
                        </ul>
                      )}
                    </div>
                  </Notice>
                )}
              </Form>
            </InsetRow>

            <InsetRow className="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
              <div className="min-w-0 flex-1">
                <div className="flex flex-wrap items-center gap-2">
                  <strong className="text-body">
                    第 3 步 · 主域名{" "}
                    <code className="font-[family-name:var(--weir-mono)] text-meta font-normal text-[var(--weir-ink-2)]">
                      {mainHostText}
                    </code>
                  </strong>
                  <Badge variant="status" tone={mainBadge.tone}>
                    <StatusLamp size="sm" tone={mainBadge.lamp} />
                    {mainBadge.label}
                  </Badge>
                </div>
                {!wafInstalled ? (
                  <small className="block text-[var(--weir-warn-ink)]">
                    {mainProxied ? "WAF 跳过规则未就绪；可关闭经 CF 回滚，或先重新安装第 1 步。" : "先完成第 1 步"}
                  </small>
                ) : mainProxied ? (
                  <small className="block text-[var(--weir-ink-3)]">
                    记录 IP：{value.main?.ip ? formatHost(value.main.ip, masked) : "未知"}
                    {" · "}更新于 {value.main?.updated_at ? date(value.main.updated_at) : "未知"}
                  </small>
                ) : null}
              </div>
              <SwitchField
                placement="end"
                className="shrink-0 gap-3"
                label="经 CF"
                checked={mainProxied}
                disabled={isMainProxySwitchDisabled({
                  busy,
                  hasHostname: Boolean(value.hostname),
                  wafInstalled,
                  proxied: mainProxied,
                })}
                onCheckedChange={(proxied) => void handleProxy("main", proxied)}
              />
            </InsetRow>
          </InsetRows>
        </>
      )}
    </div>
  );
}
