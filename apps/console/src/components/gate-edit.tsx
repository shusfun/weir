// VPS 与节点：每台 VPS 一张卡片，最上面是在不在线，直接显示主机观测；它上面的每个节点一行，点开看细节；
// 「＋ 协议」直接在这台 VPS 上建节点。VPS 用 SSH 一次装好，或复制安装命令自己执行。
import { useState } from "react";
import { Button, Dialog, DialogContent, DialogDescription, DialogFooter, DialogTitle, Field, Form, FormSection, Input } from "@weir/ui";
import { api } from "../api";
import { useFormAction } from "../lib/action";
import { field, useConsoleContext } from "../lib/console-context";
import { expiryDateInput, type Gate } from "../lib/core";
import { ExpiryFields } from "./expiry-fields";

export function GateEdit({ gate, close, saved }: { gate: Gate; close: () => void; saved: () => void }) {
  const [name, setName] = useState(gate.name);
  const [host, setHost] = useState(gate.public_host);
  const initExp = expiryDateInput(gate);
  const [expiresAt, setExpiresAt] = useState(initExp);
  const [billingNote, setBillingNote] = useState(gate.billing_note ?? "");
  const buildPatch = () => {
    const patch: Record<string, unknown> = {};
    if (name.trim() !== gate.name) patch.name = name.trim();
    if (host.trim() !== gate.public_host) patch.public_host = host.trim();
    if (expiresAt !== initExp) patch.expires_at = expiresAt || null;
    if (billingNote.trim() !== (gate.billing_note ?? "")) patch.billing_note = billingNote.trim();
    return patch;
  };
  const save = useFormAction(() => api("/admin/gates/" + gate.id, "PATCH", buildPatch()), {
    fields: { invalid_name: "name", invalid_public_host: "public_host", public_host_not_public: "public_host", public_host_unresolved: "public_host", public_host_lookup_failed: "public_host", invalid_expires_at: "expires_at", invalid_billing_note: "billing_note" },
    invalidate: [["notices"], ["gates"]],
    onSuccess: saved,
  });
  useConsoleContext({
    object: { type: "gate", name: gate.name, id: gate.id },
    dialog: { title: "编辑 VPS" },
    form: [field("name", "名称", name), field("public_host", "公网地址", host), field("expires_at", "到期日期", expiresAt || "未设置")],
  });
  return (
    <Dialog open onOpenChange={(o) => !o && !save.busy && close()}>
      <DialogContent size="md">
        <DialogTitle>编辑 {gate.name}</DialogTitle>
        <DialogDescription>改名称与公网地址不会重启内核（客户端更新订阅后生效）；仅改到期日期与财务备注不下发、不重载配置。</DialogDescription>
        <Form busy={save.busy} errors={save.errors} onSubmit={() => { if (Object.keys(buildPatch()).length === 0) close(); else void save.submit(); }}>
          <FormSection title="基本信息">
            <Field label="名称" name="name"><Input required maxLength={100} value={name} onChange={(e) => setName(e.target.value)} /></Field>
            <Field
              label="公网地址"
              name="public_host"
              hint={
                gate.public_host_hint && !host ? (
                  <span>
                    本机识别 IP 为 <code className="font-mono">{gate.public_host_hint}</code>（
                    <button type="button" className="weir-press cursor-pointer border-0 bg-transparent p-0 font-semibold text-[var(--weir-accent-text)] hover:underline" onClick={() => setHost(gate.public_host_hint ?? "")}>点击填入</button>
                    ）；域名开了 CDN 代理时请改填直连 IP。
                  </span>
                ) : "填写公网 IP 或直连域名；域名开启 CDN 代理时节点端口无法直连。"
              }
            >
              <Input value={host} placeholder={gate.public_host_hint} onChange={(e) => setHost(e.target.value)} />
            </Field>
          </FormSection>
          <FormSection title="到期与财务备注">
            <ExpiryFields
              expiresAt={expiresAt}
              onExpiresAt={setExpiresAt}
              billingNote={billingNote}
              onBillingNote={setBillingNote}
              disabled={save.busy}
            />
          </FormSection>
          <DialogFooter error={save.error}>
            <Button type="button" variant="ghost" disabled={save.busy} onClick={close}>取消</Button>
            <Button type="submit" disabled={save.busy} busy={save.busy} busyText="正在保存…">保存</Button>
          </DialogFooter>
        </Form>
      </DialogContent>
    </Dialog>
  );
}
