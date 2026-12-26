// VPS 与节点：每台 VPS 一张卡片，最上面是在不在线，直接显示主机观测；它上面的每个节点一行，点开看细节；
// 「＋ 协议」直接在这台 VPS 上建节点。VPS 用 SSH 一次装好，或复制安装命令自己执行。
import { useState } from "react";
import { Button, Dialog, DialogContent, DialogDescription, DialogFooter, DialogTitle, Field, Form, FormSection, Input } from "@weir/ui";
import { api } from "../api";
import { useFormAction } from "../lib/action";
import { field, useConsoleContext } from "../lib/console-context";
import { expiryDateInput, type Gate, type RenewalCycle } from "../lib/core";
import {
  ASSETS_SUMMARY_QUERY_KEY,
  AssetRenewDialog,
  ExpiryFields,
  buildAssetFieldsPatch,
  formatMinorInput,
  validateAssetFields,
} from "./expiry-fields";

export function GateEdit({ gate, close, saved }: { gate: Gate; close: () => void; saved: () => void }) {
  const [name, setName] = useState(gate.name);
  const [host, setHost] = useState(gate.public_host);
  const [baselineExpDate, setBaselineExpDate] = useState(() => expiryDateInput(gate));
  const [baselineExpAt, setBaselineExpAt] = useState<string | null>(() => gate.expires_at ?? null);
  const [baselineGate, setBaselineGate] = useState<Gate>(gate);
  const [expiresAt, setExpiresAt] = useState(baselineExpDate);
  const [billingNote, setBillingNote] = useState(gate.billing_note ?? "");
  const [providerName, setProviderName] = useState(gate.provider_name ?? "");
  const [providerUrl, setProviderUrl] = useState(gate.provider_url ?? "");
  const [renewalCycle, setRenewalCycle] = useState<RenewalCycle | "">(gate.renewal_cycle ?? "");
  const [renewalAmountInput, setRenewalAmountInput] = useState(() =>
    formatMinorInput(gate.renewal_amount_minor, gate.renewal_currency),
  );
  const [renewalCurrency, setRenewalCurrency] = useState((gate.renewal_currency ?? "").toUpperCase());
  const [renewOpen, setRenewOpen] = useState(false);

  const assetDraft = {
    providerName,
    providerUrl,
    renewalCycle,
    renewalAmountInput,
    renewalCurrency,
  };

  const buildPatch = () => {
    const patch: Record<string, unknown> = {};
    if (name.trim() !== baselineGate.name) patch.name = name.trim();
    if (host.trim() !== baselineGate.public_host) patch.public_host = host.trim();
    if (expiresAt !== baselineExpDate) patch.expires_at = expiresAt || null;
    if (billingNote.trim() !== (baselineGate.billing_note ?? "")) patch.billing_note = billingNote.trim();
    Object.assign(patch, buildAssetFieldsPatch(assetDraft, baselineGate));
    return patch;
  };

  const save = useFormAction(() => api("/admin/gates/" + gate.id, "PATCH", buildPatch()), {
    fields: {
      invalid_name: "name",
      invalid_public_host: "public_host",
      public_host_not_public: "public_host",
      public_host_unresolved: "public_host",
      public_host_lookup_failed: "public_host",
      invalid_expires_at: "expires_at",
      invalid_billing_note: "billing_note",
      invalid_provider_name: "provider_name",
      invalid_provider_url: "provider_url",
      invalid_renewal_cycle: "renewal_cycle",
      invalid_renewal_amount: "renewal_amount_minor",
      invalid_renewal_currency: "renewal_currency",
      invalid_renewal_pricing: "renewal_amount_minor",
    },
    invalidate: [["notices"], ["gates"], ASSETS_SUMMARY_QUERY_KEY],
    onSuccess: saved,
  });

  useConsoleContext({
    object: { type: "gate", name: gate.name, id: gate.id },
    dialog: { title: "编辑 VPS" },
    form: [field("name", "名称", name), field("public_host", "公网地址", host), field("expires_at", "到期日期", expiresAt || "未设置")],
  });

  const handleSubmit = (formEl: HTMLFormElement) => {
    const localErrors = validateAssetFields(assetDraft);
    if (Object.keys(localErrors).length > 0) {
      formEl.querySelector<HTMLElement>("[aria-invalid=true]")?.focus();
      return;
    }
    if (Object.keys(buildPatch()).length === 0) {
      close();
      return;
    }
    void save.submit();
  };

  return (
    <Dialog open onOpenChange={(o) => !o && !save.busy && close()}>
      <DialogContent size="md">
        <DialogTitle>编辑 {gate.name}</DialogTitle>
        <DialogDescription>改名称与公网地址不会重启内核（客户端更新订阅后生效）；仅改到期日期、服务商或财务字段不下发、不重载配置。</DialogDescription>
        <Form busy={save.busy} errors={save.errors} onSubmit={(e) => handleSubmit(e.currentTarget)}>
          <FormSection title="基本信息">
            <Field label="名称" name="name"><Input required maxLength={100} value={name} onChange={(e) => setName(e.target.value)} /></Field>
            <Field
              label="公网地址"
              name="public_host"
              hint={
                gate.public_host_hint && !host ? (
                  <span>
                    本机识别 IP 为 <code className="font-mono">{gate.public_host_hint}</code>（
                    <Button
                      type="button"
                      variant="link"
                      size="xs"
                      className="h-auto p-0 align-baseline font-semibold"
                      onClick={() => setHost(gate.public_host_hint ?? "")}
                    >
                      点击填入
                    </Button>
                    ）；域名开了 CDN 代理时请改填直连 IP。
                  </span>
                ) : "填写公网 IP 或直连域名；域名开启 CDN 代理时节点端口无法直连。"
              }
            >
              <Input value={host} placeholder={gate.public_host_hint} onChange={(e) => setHost(e.target.value)} />
            </Field>
          </FormSection>
          <FormSection
            title="到期、服务商与财务"
            actions={
              <Button type="button" size="sm" variant="outline" disabled={save.busy} onClick={() => setRenewOpen(true)}>
                我已续费
              </Button>
            }
          >
            <ExpiryFields
              expiresAt={expiresAt}
              onExpiresAt={setExpiresAt}
              billingNote={billingNote}
              onBillingNote={setBillingNote}
              providerName={providerName}
              onProviderName={setProviderName}
              providerUrl={providerUrl}
              onProviderUrl={setProviderUrl}
              renewalCycle={renewalCycle}
              onRenewalCycle={setRenewalCycle}
              renewalAmountInput={renewalAmountInput}
              onRenewalAmountInput={setRenewalAmountInput}
              renewalCurrency={renewalCurrency}
              onRenewalCurrency={setRenewalCurrency}
              disabled={save.busy}
            />
          </FormSection>
          <DialogFooter error={save.error}>
            <Button type="button" variant="ghost" disabled={save.busy} onClick={close}>取消</Button>
            <Button type="submit" disabled={save.busy} busy={save.busy} busyText="正在保存…">保存</Button>
          </DialogFooter>
        </Form>
        {renewOpen && (
          <AssetRenewDialog
            target={{
              kind: "gate",
              id: gate.id,
              name: name.trim() || gate.name,
              expires_at: baselineExpAt,
              expires_date: baselineExpDate,
              expiry_status: baselineGate.expiry_status,
              expiry_days_left: baselineGate.expiry_days_left,
              renewal_cycle: renewalCycle,
              renewal_amount_minor: baselineGate.renewal_amount_minor,
              renewal_currency: renewalCurrency || baselineGate.renewal_currency,
              provider_name: providerName.trim() || baselineGate.provider_name,
              provider_url: providerUrl.trim() || baselineGate.provider_url,
            }}
            close={() => setRenewOpen(false)}
            onRenewed={(updated) => {
              const nextGate = updated as Gate;
              const nextDate = expiryDateInput(nextGate);
              setBaselineGate(nextGate);
              setBaselineExpAt(nextGate.expires_at ?? null);
              setBaselineExpDate(nextDate);
              setExpiresAt(nextDate);
            }}
            onConflictRefresh={async () => {
              const fresh = (await api("/admin/gates/" + gate.id)) as Gate;
              const freshDate = expiryDateInput(fresh);
              setBaselineGate(fresh);
              setBaselineExpAt(fresh.expires_at ?? null);
              setBaselineExpDate(freshDate);
              setExpiresAt(freshDate);
            }}
          />
        )}
      </DialogContent>
    </Dialog>
  );
}
