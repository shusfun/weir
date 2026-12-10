// Cloudflare 账号托管与 DNS-01 泛域名证书设置组件（系统设置「域名与证书」弹窗与页内通用）。
// API Token 留空提交时不发送该键，保留服务端已存凭据；绝不把 Token 原文回传给前端或 dsh 上下文。
import { useState } from "react";
import { Link } from "react-router-dom";
import { useQueryClient } from "@tanstack/react-query";
import {
  ActionButton,
  ActionGroup,
  Badge,
  Button,
  Chip,
  Collapsible,
  Field,
  Form,
  FormGrid,
  Input,
  InsetRow,
  InsetRows,
  Notice,
  PasswordInput,
  StatusLamp,
  SwitchField,
  TextLink,
  useConfirm,
  useToast,
  type ActionState,
} from "@weir/ui";
import { api, ApiError } from "../api";
import { useFormAction, useRowAction } from "../lib/action";
import { field, useConsoleContext } from "../lib/console-context";
import { useDraft } from "../lib/dirty";
import { date } from "../lib/models";
import { useQuery } from "../lib/query";
import { State } from "./feedback";
import { ObjectLink } from "./object-link";
import { Section } from "./system-settings";
import { ActionsWait, WaitText } from "./wait";

export interface CloudflareManagedRecord {
  hostname?: string;
  record_id?: string;
  ip?: string;
  gate_id?: number;
  gate_name?: string;
  orphaned?: boolean;
  manual_origin?: boolean;
  updated_at?: string;
}

export interface CloudflareSettings {
  enabled: boolean;
  token_set: boolean;
  zone_id: string;
  zone_name: string;
  subdomain_prefix: string;
  wildcard_cert_id?: number | null;
  wildcard_cert_health?: string | null;
  wildcard_not_after?: string | null;
  verified_at?: string | null;
  managed_records_count?: number | null;
  orphaned_records_count?: number | null;
  managed_records?: Record<string, CloudflareManagedRecord> | null;
  last_error?: string | null;
}

interface CloudflareZoneOption {
  id: string;
  name: string;
}

interface CloudflareTestResponse {
  ok: boolean;
  need_zone?: boolean;
  zone_id?: string;
  zone_name?: string;
  zones?: CloudflareZoneOption[];
  error?: string;
}

interface WildcardIssueResponse {
  cert_id?: number;
  domain?: string;
  not_after?: string;
  health?: string;
  settings?: CloudflareSettings;
}

const wildcardHealthMap: Record<string, { label: string; tone: "ok" | "warn" | "bad" | "neutral" }> = {
  ready: { label: "正常", tone: "ok" },
  renewing: { label: "续签中", tone: "warn" },
  pending: { label: "申请中", tone: "neutral" },
  failed: { label: "签发失败", tone: "bad" },
  expired: { label: "已过期", tone: "bad" },
  unknown: { label: "未知", tone: "neutral" },
};

export function useCloudflareSettings(enabled = true) {
  return useQuery({
    queryKey: ["cloudflare-settings"],
    queryFn: () => api("/admin/settings/cloudflare") as Promise<CloudflareSettings>,
    enabled,
  });
}

function wildcardPattern(prefix: string, zoneName: string) {
  const cleanPrefix = prefix.trim().replace(/^\*\./, "").replace(/\.$/, "");
  const cleanZone = zoneName.trim().replace(/\.$/, "");
  if (cleanPrefix && cleanZone) return `*.${cleanPrefix}.${cleanZone}`;
  if (cleanZone) return `*.${cleanZone}`;
  if (cleanPrefix) return `*.${cleanPrefix}`;
  return "";
}

export function CloudflareSettingsCard() {
  const q = useCloudflareSettings(true);
  return (
    <Section
      title="Cloudflare 托管与泛域名证书"
      description="统一管理 VPS 子域名记录与 DNS-01 泛域名证书签发，避免为每台节点单独申请解析与暴露回源配置。"
    >
      {q.isPending || q.error || !q.data ? (
        <State loading={q.isPending} error={q.error} onRetry={() => void q.refetch()} />
      ) : (
        <CloudflareSettingsForm value={q.data} refetch={() => void q.refetch()} />
      )}
    </Section>
  );
}

function CloudflareSettingsForm({ value, refetch }: { value: CloudflareSettings; refetch: () => void }) {
  const client = useQueryClient();
  const confirm = useConfirm();
  const toast = useToast();
  const draft = useDraft({
    enabled: value.enabled,
    api_token: "",
    zone_id: value.zone_id ?? "",
    zone_name: value.zone_name ?? "",
    subdomain_prefix: value.subdomain_prefix ?? "",
  });
  const f = draft.value;
  const setF = draft.set;
  const dirty = draft.changed;

  const [testOutcome, setTestOutcome] = useState<{ tone: "ok" | "warn" | "bad"; text: string; zones?: CloudflareZoneOption[] } | null>(null);
  const [issueOutcome, setIssueOutcome] = useState<{ tone: "ok" | "bad"; text: string } | null>(null);
  const [cleanupError, setCleanupError] = useState<string | null>(null);

  useConsoleContext({
    form: [
      field("enabled", "启用 Cloudflare 托管", f.enabled ? "已开启" : "已停用"),
      field("api_token", "API Token", f.api_token || (value.token_set ? "set" : ""), true),
      field("zone_id", "Zone ID", f.zone_id),
      field("zone_name", "根域名", f.zone_name),
      field("subdomain_prefix", "子域名前缀", f.subdomain_prefix),
    ],
  });

  const refreshRelated = async () => {
    await Promise.all([
      client.invalidateQueries({ queryKey: ["cloudflare-settings"] }),
      client.invalidateQueries({ queryKey: ["certs"] }),
      client.invalidateQueries({ queryKey: ["gates"] }),
    ]);
    refetch();
  };

  const save = useFormAction(
    () => {
      const payload: {
        enabled: boolean;
        api_token?: string;
        zone_id: string;
        zone_name: string;
        subdomain_prefix: string;
      } = {
        enabled: f.enabled,
        zone_id: f.zone_id.trim(),
        zone_name: f.zone_name.trim(),
        subdomain_prefix: f.subdomain_prefix.trim(),
      };
      if (f.api_token.trim()) payload.api_token = f.api_token.trim();
      return api("/admin/settings/cloudflare", "PUT", payload) as Promise<CloudflareSettings>;
    },
    {
      ok: "Cloudflare 托管配置已保存",
      fields: {
        invalid_dns_provider: "zone_id",
        invalid_domain: "zone_name",
        invalid_edge_domain: "subdomain_prefix",
      },
      onSuccess: async () => {
        draft.commit({
          enabled: f.enabled,
          api_token: "",
          zone_id: f.zone_id.trim(),
          zone_name: f.zone_name.trim(),
          subdomain_prefix: f.subdomain_prefix.trim(),
        });
        await refreshRelated();
      },
    },
  );

  const { run, isBusy, waitFor } = useRowAction<string>();

  const testState: ActionState = isBusy("test")
    ? "busy"
    : testOutcome?.tone === "ok"
      ? "ok"
      : testOutcome?.tone === "bad"
        ? "error"
        : "idle";

  const handleTestClick = async () => {
    setTestOutcome(null);
    const body: { api_token?: string; zone_id?: string } = {};
    if (f.api_token.trim()) body.api_token = f.api_token.trim();
    if (f.zone_id.trim()) body.zone_id = f.zone_id.trim();
    let capturedError = "";
    const ok = await run(
      "test",
      async (track) => {
        try {
          const res = (await api("/admin/settings/cloudflare/test", "POST", body, track)) as CloudflareTestResponse;
          if (!res.ok) {
            if (res.need_zone) {
              const warnText =
                res.error || "检测到多个可用域名，请先点击下方域名芯片选择目标域名，再重新测通 DNS 读写权限。";
              setTestOutcome({
                tone: "warn",
                text: warnText,
                zones: res.zones,
              });
              toast("请先选择目标域名后再测通", { tone: "warn", description: warnText });
              return res;
            }
            throw new Error(res.error || "Token 或域名权限校验未通过");
          }
          if (res.zone_id && !f.zone_id.trim()) setF((prev) => ({ ...prev, zone_id: res.zone_id! }));
          if (res.zone_name && !f.zone_name.trim()) setF((prev) => ({ ...prev, zone_name: res.zone_name! }));
          setTestOutcome({
            tone: "ok",
            text: `权限校验通过：${res.zone_name || f.zone_name.trim() || "域名就绪"}${res.zone_id ? `（Zone ${res.zone_id}）` : ""}`,
            zones: res.zones,
          });
          toast("Cloudflare 权限测试通过", { tone: "ok" });
          await client.invalidateQueries({ queryKey: ["cloudflare-settings"] });
          return res;
        } catch (err) {
          capturedError = err instanceof Error ? err.message : String(err);
          throw err;
        }
      },
      undefined,
      {
        fail: "Cloudflare 测通失败",
        wait: { label: "正在验证 Cloudflare Token 与 DNS 权限", max: 20 },
      },
    );
    if (!ok && capturedError) {
      setTestOutcome({ tone: "bad", text: capturedError });
    }
  };

  const handleIssueWildcard = async () => {
    setIssueOutcome(null);
    let capturedError = "";
    const ok = await run(
      "wildcard",
      async (track) => {
        try {
          const res = (await api("/admin/settings/cloudflare/issue-wildcard", "POST", {}, track)) as WildcardIssueResponse;
          const domain = res.domain || wildcardPattern(value.subdomain_prefix, value.zone_name) || "泛域名";
          const expiryText = res.not_after ? `，有效期至 ${date(res.not_after)}` : "";
          setIssueOutcome({
            tone: "ok",
            text: `DNS-01 泛域名证书已签发 / 续期：${domain}${expiryText}`,
          });
          await refreshRelated();
          return res;
        } catch (err) {
          capturedError = err instanceof Error ? err.message : String(err);
          throw err;
        }
      },
      "泛域名证书已签发",
      {
        fail: "泛域名证书签发未完成",
        wait: { label: "正在通过 Cloudflare DNS-01 申请泛域名证书", max: 180 },
      },
    );
    if (!ok && capturedError) {
      setIssueOutcome({ tone: "bad", text: capturedError });
    }
  };

  const handleDelete = async () => {
    const first = await confirm({
      title: "停用并解绑 Cloudflare 托管？",
      description: "将清除已保存的 Cloudflare API Token 与托管配置；不会自动删除 Cloudflare 侧已创建的 DNS 记录。",
      confirmText: "解绑并停用",
      tone: "danger",
    });
    if (!first) return;

    await run(
      "delete",
      async () => {
        try {
          await api("/admin/settings/cloudflare", "DELETE");
        } catch (err) {
          if (err instanceof ApiError && err.status === 409) {
            const forced = await confirm({
              title: "存在仍由系统记录的 VPS 托管解析，仍要解绑？",
              description: `${err.message} 强制解绑后，这些 VPS 将不再由本面板自动更新 DNS，已有节点使用的泛域名证书不受影响。`,
              confirmText: "强制解绑",
              tone: "danger",
            });
            if (!forced) return;
            await api("/admin/settings/cloudflare?force=true", "DELETE");
          } else {
            throw err;
          }
        }
        setTestOutcome(null);
        setIssueOutcome(null);
        setCleanupError(null);
        await refreshRelated();
        toast("Cloudflare 托管已停用并解绑", { tone: "ok" });
      },
      undefined,
      { fail: "解绑失败" },
    );
  };

  const handleCleanupRecord = async (gateKey: string, gateId: number, rec: CloudflareManagedRecord) => {
    setCleanupError(null);
    const label = rec.hostname || rec.gate_name || `VPS #${gateId}`;
    await run(
      `cleanup:${gateKey}`,
      async (track) => {
        try {
          await api(`/admin/settings/cloudflare/records/${gateId}`, "DELETE", undefined, track);
          await refreshRelated();
        } catch (err) {
          const msg = err instanceof Error ? err.message : String(err);
          setCleanupError(`${label}：${msg}`);
          if (err instanceof ApiError && err.code === "cf_record_not_found") {
            await refreshRelated();
          }
          throw err;
        }
      },
      "已清理遗留的 Cloudflare DNS 记录",
      {
        fail: "清理 Cloudflare DNS 记录失败",
        wait: { label: `正在清理 ${label} 的 Cloudflare DNS 记录`, max: 20 },
      },
    );
  };

  const recordsMap = value.managed_records ?? null;
  const recordEntries = recordsMap ? Object.entries(recordsMap) : [];
  const recordsCount =
    typeof value.managed_records_count === "number"
      ? value.managed_records_count
      : recordsMap
        ? recordEntries.length
        : null;
  const orphanedEntriesCount = recordEntries.filter(([, rec]) => Boolean(rec.orphaned)).length;
  const orphanedCount =
    typeof value.orphaned_records_count === "number"
      ? value.orphaned_records_count
      : orphanedEntriesCount;
  const sortedRecordEntries = [...recordEntries].sort(
    ([, a], [, b]) => Number(Boolean(b.orphaned)) - Number(Boolean(a.orphaned)),
  );

  const certHealthKey = value.wildcard_cert_health || (value.wildcard_cert_id ? "unknown" : "");
  const certHealth = certHealthKey ? wildcardHealthMap[certHealthKey] ?? wildcardHealthMap.unknown : null;
  const domainPreview = wildcardPattern(f.subdomain_prefix, f.zone_name);
  const savedDomainPreview = wildcardPattern(value.subdomain_prefix, value.zone_name);
  const canIssueWildcard =
    value.enabled &&
    value.token_set &&
    !!value.zone_id &&
    !!value.zone_name &&
    !dirty &&
    !isBusy() &&
    !save.busy;

  return (
    <div className="stack">
      <Notice tone="info">
        最小权限要求：请在 Cloudflare 控制台创建仅限目标域名的自定义 API Token，只需授予 <strong>Zone:DNS:Edit</strong> 与 <strong>Zone:Read</strong>；无需全局 API Key，面板也不会在非 DNS 解析 / DNS-01 证书验证之外使用该 Token。
      </Notice>

      {value.last_error && (
        <Notice tone="bad">最近一次托管或签发异常：{value.last_error}</Notice>
      )}

      <InsetRows className="rounded-[var(--weir-radius)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] px-[var(--weir-space-4)]">
        <InsetRow className="flex flex-wrap items-center justify-between gap-2">
          <div className="min-w-0">
            <strong className="text-body">托管状态</strong>
            <small className="block text-[var(--weir-ink-3)]">
              最近校验：{value.verified_at ? date(value.verified_at) : "未知"}
            </small>
          </div>
          <Badge variant="status" tone={value.enabled && value.token_set ? "ok" : "neutral"}>
            <StatusLamp size="sm" tone={value.enabled && value.token_set ? "ok" : "off"} />
            {value.enabled && value.token_set ? "已启用" : value.enabled ? "待配置凭据" : "未启用"}
          </Badge>
        </InsetRow>

        <InsetRow className="flex flex-wrap items-center justify-between gap-2">
          <div className="min-w-0">
            <strong className="text-body">泛域名证书{savedDomainPreview ? `（${savedDomainPreview}）` : ""}</strong>
            <small className="block text-[var(--weir-ink-3)]">
              到期时间：{value.wildcard_not_after ? date(value.wildcard_not_after) : "未知"}
              {value.wildcard_cert_id ? ` · 证书 #${value.wildcard_cert_id}` : ""}
            </small>
          </div>
          {certHealth ? (
            <Badge variant="status" tone={certHealth.tone}>
              <StatusLamp size="sm" tone={certHealth.tone === "neutral" ? "unknown" : certHealth.tone} />
              {certHealth.label}
            </Badge>
          ) : (
            <Badge variant="status" tone="neutral">
              <StatusLamp size="sm" tone="unknown" />
              未知
            </Badge>
          )}
        </InsetRow>

        <InsetRow className="flex flex-wrap items-center justify-between gap-2">
          <div className="min-w-0">
            <strong className="text-body">已托管 VPS 记录</strong>
            <small className="block text-[var(--weir-ink-3)]">
              托管记录数由 VPS 绑定自动维护 ·{" "}
              <TextLink render={<Link to="/gates" />}>前往 VPS 与节点管理记录</TextLink>
            </small>
          </div>
          <div className="flex flex-wrap items-center gap-1.5">
            {orphanedCount > 0 && (
              <Badge variant="soft" tone="warn" className="tabular-nums">
                {orphanedCount} 条待清理
              </Badge>
            )}
            <Badge variant="soft" tone="neutral" className="tabular-nums">
              {recordsCount === null ? "未知" : `${recordsCount} 条`}
            </Badge>
          </div>
        </InsetRow>
      </InsetRows>

      {orphanedCount > 0 && (
        <Notice tone="warn">
          有 {orphanedCount} 条原 VPS 已删除但尚未清理的 Cloudflare DNS 记录，可点击下方对应记录右侧的「重试清理 DNS」移除。
        </Notice>
      )}

      {recordEntries.length > 0 && (
        <Collapsible
          variant="section"
          defaultOpen={orphanedCount > 0}
          title="已托管的 VPS DNS 记录"
          summary={orphanedCount > 0 ? `${recordEntries.length} 条记录（含 ${orphanedCount} 条待清理）` : `${recordEntries.length} 台 VPS`}
        >
          <InsetRows>
            {sortedRecordEntries.map(([gateKey, rec]) => {
              const parsedKey = Number(gateKey);
              const gateId =
                typeof rec.gate_id === "number" && rec.gate_id > 0
                  ? rec.gate_id
                  : Number.isInteger(parsedKey) && parsedKey > 0
                    ? parsedKey
                    : undefined;
              const isOrphaned = Boolean(rec.orphaned);
              const cleanupKey = `cleanup:${gateKey}`;
              const wait = waitFor(cleanupKey);
              return (
                <InsetRow key={gateKey} className="stack-tight">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="min-w-0 flex-1">
                      <div className="flex flex-wrap items-center gap-2">
                        {isOrphaned ? (
                          <strong className="text-body">{rec.gate_name || (gateId ? `VPS #${gateId}` : gateKey)}</strong>
                        ) : gateId ? (
                          <ObjectLink to={{ type: "gate", id: gateId, name: rec.gate_name || `VPS #${gateId}` }} />
                        ) : (
                          <strong>{rec.gate_name || gateKey}</strong>
                        )}
                        {isOrphaned && (
                          <Badge variant="soft" tone="warn">
                            原 VPS 已删除 · 待清理
                          </Badge>
                        )}
                        {rec.hostname && (
                          <code className="text-meta text-[var(--weir-ink-2)]">{rec.hostname}</code>
                        )}
                      </div>
                      <small className="block text-[var(--weir-ink-3)]">
                        解析 IP：{rec.ip || "未知"} · 更新于 {rec.updated_at ? date(rec.updated_at) : "未知"}
                      </small>
                    </div>
                    {isOrphaned && (
                      <Button
                        type="button"
                        size="sm"
                        variant="outline"
                        disabled={save.busy || isBusy("delete") || !gateId}
                        busy={isBusy(cleanupKey)}
                        busyText="正在清理…"
                        onClick={() => {
                          if (gateId) void handleCleanupRecord(gateKey, gateId, rec);
                        }}
                      >
                        重试清理 DNS
                      </Button>
                    )}
                  </div>
                  {wait && (
                    <small className="block text-[var(--weir-ink-3)]">
                      <WaitText wait={wait} />
                    </small>
                  )}
                </InsetRow>
              );
            })}
          </InsetRows>
        </Collapsible>
      )}

      {cleanupError && (
        <Notice tone="bad">清理遗留 DNS 记录失败：{cleanupError}</Notice>
      )}

      <Form busy={save.busy} errors={save.errors} onSubmit={() => void save.submit()}>
        <div className="settings-group">
          <SwitchField
            placement="end"
            label="启用 Cloudflare 域名托管与 DNS-01 泛域名证书"
            description="开启后可为 VPS 自动分配托管子域名，并通过 DNS-01 统一签发泛域名证书供 CDN 节点使用。"
            checked={f.enabled}
            onCheckedChange={(enabled) => setF((prev) => ({ ...prev, enabled }))}
          />
        </div>

        <FormGrid>
          <Field
            label="API Token"
            name="api_token"
            hint={value.token_set ? "已保存 Token；留空则沿用原值，仅在更换时填写。" : "仅需目标域名的 Zone:DNS:Edit + Zone:Read 权限。"}
          >
            <PasswordInput
              autoComplete="new-password"
              data-1p-ignore
              data-lpignore="true"
              placeholder={value.token_set ? "留空保留已保存 Token" : "粘贴 Cloudflare API Token"}
              value={f.api_token}
              onChange={(e) => setF((prev) => ({ ...prev, api_token: e.target.value }))}
            />
          </Field>

          <Field label="Zone ID" name="zone_id" hint="32 位 Cloudflare 区域 ID；可先填 Token 后点测通自动读取。">
            <Input
              autoComplete="off"
              className="font-[family-name:var(--weir-mono)]"
              placeholder="例如 023e105f4ecef8ad9ca31a8372d0c353"
              value={f.zone_id}
              onChange={(e) => setF((prev) => ({ ...prev, zone_id: e.target.value.trim() }))}
            />
          </Field>

          <Field label="根域名（Zone Name）" name="zone_name" hint="填写你在 Cloudflare 托管的根域名，如 example.com。">
            <Input
              autoComplete="off"
              placeholder="example.com"
              value={f.zone_name}
              onChange={(e) => setF((prev) => ({ ...prev, zone_name: e.target.value.trim() }))}
            />
          </Field>

          <Field
            label="子域名前缀（Subdomain Prefix）"
            name="subdomain_prefix"
            hint={domainPreview ? `泛域名证书将申请 ${domainPreview}` : "留空则直接申请根域泛域名；建议填 edge 或 nodes。"}
          >
            <Input
              autoComplete="off"
              placeholder="edge"
              value={f.subdomain_prefix}
              onChange={(e) => setF((prev) => ({ ...prev, subdomain_prefix: e.target.value.trim() }))}
            />
          </Field>
        </FormGrid>

        <ActionGroup>
          <Button type="submit" disabled={save.busy || !dirty} busy={save.busy} busyText="正在保存…">
            保存设置
          </Button>
          {dirty && (
            <Button type="button" variant="ghost" disabled={save.busy} onClick={draft.reset}>
              放弃修改
            </Button>
          )}
          <ActionButton
            type="button"
            variant="outline"
            state={testState}
            busyText="正在测通…"
            disabled={save.busy || isBusy()}
            onClick={() => void handleTestClick()}
          >
            测通 Token 与域名权限
          </ActionButton>
          <Button
            type="button"
            variant="outline"
            disabled={!canIssueWildcard}
            busy={isBusy("wildcard")}
            busyText="正在申请证书…"
            onClick={() => void handleIssueWildcard()}
          >
            {value.wildcard_cert_id ? "续期泛域名证书" : "申请泛域名证书"}
          </Button>
          {(value.enabled || value.token_set || value.zone_id) && (
            <Button
              type="button"
              variant="destructive"
              disabled={save.busy || isBusy()}
              busy={isBusy("delete")}
              busyText="正在解绑…"
              onClick={() => void handleDelete()}
            >
              解绑并停用
            </Button>
          )}
        </ActionGroup>

        <ActionsWait wait={waitFor("test") || waitFor("wildcard")} />

        {dirty && (
          <small className="text-[var(--weir-ink-3)]">
            有未保存的修改；请先保存设置，再申请或续期泛域名证书。
          </small>
        )}
        {save.error && <Notice tone="bad">{save.error}</Notice>}
        {testOutcome && (
          <div className="stack-tight">
            <Notice tone={testOutcome.tone}>{testOutcome.text}</Notice>
            {testOutcome.zones && testOutcome.zones.length > 0 && (
              <div className="flex flex-wrap items-center gap-2">
                <small className="text-[var(--weir-ink-3)]">可用域名（点击填入）：</small>
                {testOutcome.zones.map((z) => (
                  <Chip
                    key={z.id}
                    selected={f.zone_id === z.id}
                    meta={z.id.slice(0, 8)}
                    onClick={() => setF((prev) => ({ ...prev, zone_id: z.id, zone_name: z.name }))}
                  >
                    {z.name}
                  </Chip>
                ))}
              </div>
            )}
          </div>
        )}
        {issueOutcome && <Notice tone={issueOutcome.tone}>{issueOutcome.text}</Notice>}
      </Form>
    </div>
  );
}
