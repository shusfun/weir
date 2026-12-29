import { useEffect, useRef, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import type { ActionState } from "@weir/ui";
import { api, ApiError, isConflict } from "../api";
import type { Pending } from "../lib/action";
import type { CustomEntry, CustomResult, ProxyView } from "../lib/core";
import { proxyURL } from "../lib/proxy-targets";
import { useDryRunConfirm } from "./sub-impact";

export const CUSTOM_ROOT = "/custom";
const CUSTOM_FIELD_ERROR_CODES = [
  "invalid_custom_entry",
  "duplicate_custom_entry",
  "invalid_custom_bypass",
  "protected_host_direct",
  "custom_rules_too_large",
];
const wait = (ms: number) => new Promise<void>((resolve) => setTimeout(resolve, ms));

export type CustomRuleErrorMode = "add" | "edit" | "other";

export function useCustomRuleSave({
  base,
  revision,
  onSaved,
  getErrorMode,
}: {
  base: string;
  revision: number;
  onSaved: () => Promise<unknown>;
  getErrorMode: () => CustomRuleErrorMode;
}) {
  const client = useQueryClient();
  const [states, setStates] = useState<Record<string, ActionState>>({});
  const [busy, setBusy] = useState(false);
  const active = useRef(false);
  const mounted = useRef(true);
  const timers = useRef<ReturnType<typeof setTimeout>[]>([]);
  const [pending, setPending] = useState<Pending | null>(null);
  const lastErrorRef = useRef("");
  const [message, setMessage] = useState("");
  const [tone, setTone] = useState<"ok" | "warn" | "bad">("ok");
  const [removing, setRemoving] = useState<string | null>(null);
  const [errorField, setErrorField] = useState<Record<string, string> | undefined>();
  const [ordered, setOrdered] = useState<CustomEntry[] | null>(null);
  const [conflictError, setConflictError] = useState<ApiError | null>(null);
  const dryRun = useDryRunConfirm();

  useEffect(() => {
    setOrdered(null);
  }, [revision]);

  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
      timers.current.forEach(clearTimeout);
    };
  }, []);

  const state = (key: string) => states[key] ?? "idle";

  const run = async (key: string, path: string, method: string, body: unknown, options: { save?: boolean; remove?: string } = {}) => {
    if (active.current) return null;
    active.current = true;
    lastErrorRef.current = "";
    setBusy(true); setStates({ [key]: "busy" }); setMessage(""); setErrorField(undefined); setConflictError(null);
    const started = Date.now();
    let committed = false;
    setPending({ since: started, label: options.save ? "正在检查并保存清单" : "正在计算规则", max: options.save ? 60 : undefined });
    try {
      const response = await api(proxyURL(base, path), method, body, { onJob: (job) => { if (mounted.current) setPending({ since: started, label: "正在处理清单", job }); } });
      committed = !!options.save;
      if (!mounted.current) return response;
      if (options.remove) {
        setRemoving(options.remove);
        await wait(250);
      }
      if (options.save) {
        client.setQueryData(["proxy", base], response);
        await onSaved();
      }
      if (!mounted.current) return response;
      const unknown = options.save && response.custom?.check?.status === "unknown";
      setStates({ [key]: unknown ? "warn" : "ok" });
      setTone(unknown ? "warn" : "ok");
      setMessage(options.save ? unknown ? `已保存；内核检查未知：${response.custom.check.detail}。客户端下次定时或手动更新订阅时生效。` : "已保存，客户端下次定时或手动更新订阅时生效。" : "计算完成；仅计算规则，不发起连接。");
      timers.current.push(setTimeout(() => { if (mounted.current) setStates((s) => s[key] === "busy" ? s : { ...s, [key]: "idle" }); }, 1200));
      return response;
    } catch (error) {
      if (!mounted.current) return null;
      setStates({ [key]: "error" }); setTone("bad");
      const text = error instanceof Error ? error.message : String(error);
      lastErrorRef.current = committed ? "清单已保存，但刷新列表未完成：" + text + " 请刷新后核对。" : text;
      setMessage(lastErrorRef.current);
      if (error instanceof ApiError) {
        const isAdd = getErrorMode() === "add";
        if (error.code === "invalid_test_target") setErrorField({ target: text });
        if (["invalid_custom_entry", "duplicate_custom_entry"].includes(error.code)) setErrorField({ value: text });
        if (error.code === "invalid_custom_bypass") setErrorField(isAdd ? { source: text } : { value: text });
        if (error.code === "protected_host_direct") setErrorField(isAdd ? { source: text } : { value: text });
        if (error.code === "custom_rules_too_large") setErrorField({ source: text });
        if (isConflict(error) || error.code === "custom_revision_conflict") {
          setConflictError(error);
        }
        if (["custom_check_failed", "custom_revision_conflict"].includes(error.code)) {
          try { await onSaved(); } catch { /* 原错误保留，下一次重试仍会校验版本。 */ }
        }
      }
      return null;
    } finally {
      active.current = false;
      if (mounted.current) { setBusy(false); setPending(null); setRemoving(null); }
    }
  };

  const handlePreviewError = async (error: ApiError, mode: CustomRuleErrorMode) => {
    const text = error.message;
    if (error.code === "invalid_test_target") setErrorField({ target: text });
    else if (["invalid_custom_entry", "duplicate_custom_entry"].includes(error.code)) setErrorField({ value: text });
    else if (error.code === "invalid_custom_bypass") setErrorField(mode === "add" ? { source: text } : { value: text });
    else if (error.code === "protected_host_direct") setErrorField(mode === "add" ? { source: text } : { value: text });
    else if (error.code === "custom_rules_too_large") setErrorField({ source: text });
    if (isConflict(error) || error.code === "custom_revision_conflict") {
      setConflictError(error);
    }
    if (["custom_check_failed", "custom_revision_conflict"].includes(error.code)) {
      try { await onSaved(); } catch { /* 原错误保留，下一次重试仍会校验版本。 */ }
    }
    setTone("bad");
    setMessage(text);
  };

  const handleReorder = (displayedEntries: CustomEntry[], next: CustomEntry[], from: number, to: number) => {
    const moved = displayedEntries[from];
    if (!moved || from === to) return;
    setOrdered(next);
    const patchPath = proxyURL(base, CUSTOM_ROOT + "/entries/" + encodeURIComponent(moved.id));
    const body = { revision, position: to };
    void dryRun.runPreview({
      path: patchPath,
      method: "PATCH",
      body,
      title: `调整规则「${moved.value}」的顺序？`,
      description: "请核对对订阅与内核的影响后再确认保存。",
      confirmText: "确认保存",
      onPreviewAbort: (error) => {
        setOrdered(null);
        if (error instanceof ApiError) void handlePreviewError(error, "other");
        else { setTone("bad"); setMessage(error instanceof Error ? error.message : String(error)); }
      },
      onCancel: () => setOrdered(null),
      commit: async () => {
        const response = await run("reorder:" + moved.id, CUSTOM_ROOT + "/entries/" + encodeURIComponent(moved.id), "PATCH", body, { save: true });
        if (!response) {
          setOrdered(null);
          throw new Error(lastErrorRef.current || "保存失败，请检查错误信息后重试");
        }
        return response;
      },
    }).then((status) => {
      if (status !== "opened") setOrdered(null);
    });
  };

  const confirmDelete = (entry: CustomEntry) => {
    const deletePath = proxyURL(base, CUSTOM_ROOT + "/entries/" + encodeURIComponent(entry.id));
    const deleteBody = { revision };
    void dryRun.runPreview({
      path: deletePath,
      method: "DELETE",
      body: deleteBody,
      title: `删除规则「${entry.value}」？`,
      description: "请核对对订阅与内核的影响后再确认删除。",
      confirmText: "确认删除",
      busyText: "正在删除…",
      onPreviewAbort: (error) => {
        if (error instanceof ApiError) void handlePreviewError(error, "other");
      },
      commit: async () => {
        const response = await run("delete:" + entry.id, CUSTOM_ROOT + "/entries/" + encodeURIComponent(entry.id), "DELETE", deleteBody, { save: true, remove: entry.id });
        if (!response) throw new Error(lastErrorRef.current || "删除未完成，请检查页面提示后重试");
        return response;
      },
    });
  };

  const confirmRetry = (candidate: { entries: CustomEntry[]; source?: string }) => {
    const retryBody = { revision, entries: candidate.entries, source: candidate.source };
    void dryRun.runPreview({
      path: proxyURL(base, CUSTOM_ROOT),
      method: "PUT",
      body: retryBody,
      title: "重试上次失败的清单修改？",
      description: "请核对对订阅与内核的影响后再确认保存。",
      confirmText: "确认保存",
      fieldErrorCodes: CUSTOM_FIELD_ERROR_CODES,
      onFieldError: (error) => void handlePreviewError(error, "other"),
      onPreviewAbort: (error) => {
        if (error instanceof ApiError) void handlePreviewError(error, "other");
      },
      commit: async () => {
        const response = await run("retry", CUSTOM_ROOT, "PUT", retryBody, { save: true });
        if (!response) throw new Error(lastErrorRef.current || "保存未完成，请检查页面提示后重试");
        return response;
      },
    });
  };

  const confirmSubmit = (opts: {
    isAdd: boolean;
    editing: CustomEntry | null;
    editingRevision: number;
    source: string;
    addTarget: string;
    addBypass: boolean;
    onRevisionSync: (nextRevision: number) => void;
    onCommitted: (response: { parsed?: CustomResult }) => void;
    onAfterSave: () => void;
  }) => {
    setErrorField(undefined);
    setConflictError(null);
    setMessage("");
    const { isAdd, editing, editingRevision, source, addTarget, addBypass, onRevisionSync, onCommitted, onAfterSave } = opts;
    if (!isAdd && !editing) return;
    const key = isAdd ? "append" : "edit";
    const apiPath = isAdd ? CUSTOM_ROOT + "/append" : CUSTOM_ROOT + "/entries/" + encodeURIComponent(editing!.id);
    const method = isAdd ? "POST" : "PATCH";
    const payload = isAdd
      ? { revision: editingRevision, source, target: addTarget, bypass: addTarget === "direct" && addBypass }
      : {
          revision: editingRevision,
          kind: editing!.kind,
          value: editing!.value,
          target: editing!.target,
          enabled: editing!.enabled,
          bypass: editing!.target === "direct" && editing!.kind !== "domain_keyword" ? Boolean(editing!.bypass) : false,
        };
    void dryRun.runPreview({
      path: proxyURL(base, apiPath),
      method,
      body: payload,
      title: isAdd ? "确认批量添加分流规则？" : `确认修改规则「${editing!.value}」？`,
      description: "请核对对订阅与内核的影响后再确认保存。",
      confirmText: isAdd ? "确认添加" : "确认保存",
      busyText: "正在检查并保存…",
      fieldErrorCodes: CUSTOM_FIELD_ERROR_CODES,
      onFieldError: (error) => void handlePreviewError(error, isAdd ? "add" : "edit"),
      onPreviewAbort: (error) => {
        if (error instanceof ApiError) void handlePreviewError(error, isAdd ? "add" : "edit");
      },
      commit: async () => {
        const response = await run(key, apiPath, method, payload, { save: true });
        if (!response) {
          const latest = client.getQueryData<ProxyView>(["proxy", base]);
          if (latest && mounted.current) onRevisionSync(latest.custom.revision);
          throw new Error(lastErrorRef.current || "保存未完成，请返回查看字段提示");
        }
        return response;
      },
      onSuccess: async (response: { parsed?: CustomResult }) => {
        onCommitted(response);
        await wait(250);
        if (mounted.current) onAfterSave();
      },
    });
  };

  return {
    states,
    state,
    busy,
    pending,
    message,
    setMessage,
    tone,
    removing,
    errorField,
    setErrorField,
    ordered,
    conflictError,
    setConflictError,
    dryRun,
    run,
    handleReorder,
    confirmDelete,
    confirmRetry,
    confirmSubmit,
  };
}
