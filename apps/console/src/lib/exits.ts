import { useQuery } from "./query";
import { api } from "../api";
import type { ExitItem, ExitList, ExitPinMode, ExitSpec } from "./core";
import { admissionChanged, admissionPayload } from "./exit-conn";

export const exitKindName: Record<string, string> = {};
export function useExitCatalog(admin: boolean, gateId?: number) {
  return useQuery({ queryKey: ["exits", admin, gateId], queryFn: async () => {
    const data = await api((admin ? "/admin/exits" : "/me/exits") + (gateId ? `?gate_id=${gateId}` : "")) as ExitList;
    for (const kind of data.kinds) exitKindName[kind.kind] = kind.label;
    return data;
  }});
}
export function exitAllowedOnGate(e: ExitItem, gateId: number) {
  if (e.pin_mode === "pending_rebind") return false;
  if (e.pin_mode === "pinned") return !!gateId && e.pinned_gate_id === gateId;
  return true;
}

// gate_id 查询的是已使用出口；选用时从完整目录按归属、VPS 专属范围与单源入口策略筛选。
export function exitChoices(items: ExitItem[], gateId: number, ownerUserId?: number | null) {
  return items.filter(e => e.enabled
    && (e.gate_id == null || e.gate_id === gateId)
    && exitAllowedOnGate(e, gateId)
    && (ownerUserId === undefined || e.owner_user_id === ownerUserId));
}
export function exitTitle(e: ExitItem) { return e.summary?.name || e.remark || "地区未知"; }
export function exitInput(e: ExitItem): ExitSpec {
  return { kind:e.kind, remark:e.remark, address:e.address, port:e.port, username:e.username, password:e.password, link:e.link, node_id:e.node_id, identity:e.identity, insecure_identities:e.insecure_identities, ...e.source };
}

export const exitPinErrorFields: Record<string, string> = {
  invalid_pin_mode: "pin_mode",
  invalid_pin_policy: "pinned_gate_id",
  invalid_pinned_gate: "pinned_gate_id",
  gate_revoked: "pinned_gate_id",
  exit_pending_rebind: "pin_mode",
};

function stripAdmission(s: ExitSpec): Omit<ExitSpec, "max_concurrency" | "queue_ms" | "idle_evict_sec"> {
  const { max_concurrency: _m, queue_ms: _q, idle_evict_sec: _i, ...rest } = s;
  return { ...rest, remark: "" };
}

export function exitSpecConnectionChanged(old: ExitItem, next: ExitSpec): boolean {
  return JSON.stringify(stripAdmission(exitInput(old))) !== JSON.stringify(stripAdmission(next));
}

export function buildExitPayload({
  old,
  spec,
  enabled,
  supportsPin,
  pinMode,
  pinnedGateId,
  confirmOffline,
  expiry,
}: {
  old?: ExitItem;
  spec: ExitSpec;
  enabled?: boolean;
  supportsPin: boolean;
  pinMode: ExitPinMode;
  pinnedGateId: number | null;
  confirmOffline: boolean;
  expiry?: {
    expiresAt: string;
    initExpiresAt: string;
    billingNote: string;
  };
}): Record<string, unknown> {
  const pinChanged = !!old && supportsPin && pinMode !== "pending_rebind" && (
    pinMode !== (old.pin_mode || "unrestricted") ||
    (pinMode === "pinned" ? pinnedGateId : null) !== (old.pinned_gate_id ?? null)
  );
  const hasExplicitAdmission = spec.kind === "socks5" && (
    spec.max_concurrency !== undefined ||
    spec.queue_ms !== undefined ||
    spec.idle_evict_sec !== undefined
  );
  const adm = hasExplicitAdmission ? admissionPayload(spec.kind, spec, old) : {};
  if (old && !exitSpecConnectionChanged(old, spec) && (enabled === undefined || enabled === old.enabled) && !pinChanged) {
    const meta: Record<string, unknown> = {};
    if ((spec.remark ?? "") !== (old.remark ?? "")) meta.remark = spec.remark ?? "";
    if (expiry) {
      if (expiry.expiresAt !== expiry.initExpiresAt) meta.expires_at = expiry.expiresAt || null;
      if (expiry.billingNote.trim() !== (old.billing_note ?? "")) meta.billing_note = expiry.billingNote.trim();
    }
    if (hasExplicitAdmission && admissionChanged(old, adm)) {
      Object.assign(meta, adm);
    }
    if (Object.keys(meta).length === 0) meta.remark = spec.remark ?? "";
    return meta;
  }
  const { max_concurrency: _m, queue_ms: _q, idle_evict_sec: _i, ...specWithoutAdmission } = spec;
  const payload: Record<string, unknown> = { ...specWithoutAdmission };
  if (hasExplicitAdmission) Object.assign(payload, adm);
  if (enabled !== undefined) payload.enabled = enabled;
  if (supportsPin && pinMode !== "pending_rebind") {
    payload.pin_mode = pinMode;
    payload.pinned_gate_id = pinMode === "pinned" ? pinnedGateId : null;
    if (pinMode === "pinned" && confirmOffline) payload.confirm_offline_switch = true;
    if (old?.pin_mode === "pending_rebind" && enabled === undefined) payload.enabled = true;
  }
  if (expiry) {
    if (!old ? !!expiry.expiresAt : expiry.expiresAt !== expiry.initExpiresAt) {
      payload.expires_at = expiry.expiresAt || null;
    }
    if (!old ? !!expiry.billingNote.trim() : expiry.billingNote.trim() !== (old.billing_note ?? "")) {
      payload.billing_note = expiry.billingNote.trim();
    }
  }
  return payload;
}
