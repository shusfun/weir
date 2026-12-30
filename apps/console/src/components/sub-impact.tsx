import { useCallback, useState } from "react";
import {
  Badge,
  Button,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogTitle,
  InsetGroup,
  InsetRow,
  InsetRows,
  Notice,
  StatusLamp,
} from "@weir/ui";
import { api, ApiError } from "../api";
import { useIsAdmin } from "../lib/role";
import {
  EMPTY_IMPACT_TEXT,
  extractDryRun,
  formatGateRestart,
  formatSubCheck,
  formatSubCheckText,
  formatSubImpactClientCount,
  hasUserSubDiff,
  impactConfirmVariant,
  summarizeSubImpact,
  withDryRun,
  type DryRunResult,
  type SubImpact,
  type SubImpactUser,
} from "../lib/sub-impact";

function DiffChipRow({
  label,
  items,
  tone,
}: {
  label: string;
  items: readonly string[];
  tone: "ok" | "bad" | "info" | "neutral";
}) {
  if (!items.length) return null;
  return (
    <div className="flex flex-wrap items-start gap-[var(--weir-gap-5)] text-meta">
      <span className="shrink-0 whitespace-nowrap text-[var(--weir-ink-3)]">{label}：</span>
      <div className="flex min-w-0 flex-wrap gap-[var(--weir-gap-5)]">
        {items.map((item) => (
          <Badge key={`${label}:${item}`} variant="soft" tone={tone}>
            {item}
          </Badge>
        ))}
      </div>
    </div>
  );
}

function ImpactUserSection({
  user,
  showAdmin,
  showHeader,
}: {
  user: SubImpactUser;
  showAdmin: boolean;
  showHeader: boolean;
}) {
  const hasDiff = hasUserSubDiff(user);
  const title = showAdmin ? (user.name?.trim() || `用户 #${user.user_id}`) : undefined;
  return (
    <InsetGroup title={showHeader ? (title || "当前订阅") : undefined}>
      <div className="stack-tight">
        {hasDiff ? (
          <div className="stack-tight">
            <DiffChipRow label="新增分组" items={user.groups_added} tone="ok" />
            <DiffChipRow label="移除分组" items={user.groups_removed} tone="bad" />
            <DiffChipRow label="成员变化分组" items={user.groups_changed} tone="info" />
            <DiffChipRow label="新增节点" items={user.nodes_added} tone="ok" />
            <DiffChipRow label="移除节点" items={user.nodes_removed} tone="bad" />
          </div>
        ) : (
          <p className="m-0 text-meta text-[var(--weir-ink-3)]">订阅节点与分组无增减变化</p>
        )}
        {(user.skipped_empty_links ?? 0) > 0 && user.notice?.trim() && (
          <p className="m-0 text-meta text-[var(--weir-ink-3)]">{user.notice}</p>
        )}
        {user.formats.length > 0 && (
          <div className="stack-tight">
            <p data-slot="sub-impact-format-count" className="m-0 text-meta tabular-nums text-[var(--weir-ink-3)]">
              {formatSubImpactClientCount(user.formats.length)}
            </p>
            <InsetRows>
            {user.formats.map((fmt) => {
              const info = formatSubCheck(fmt);
              const lampTone = info.isFailed ? "bad" : info.tone === "ok" ? "ok" : info.isUnknown ? "unknown" : "idle";
              const textCls = info.isFailed ? "text-[var(--weir-bad-ink)]" : info.tone === "ok" ? "text-[var(--weir-ok-ink)]" : "text-[var(--weir-ink-3)]";
              return (
                <InsetRow
                  key={fmt.target}
                  className="flex flex-wrap items-center justify-between gap-x-[var(--weir-space-3)] gap-y-[var(--weir-space-1)]"
                >
                  <span className="inline-flex min-w-0 items-center gap-[var(--weir-gap-7)]">
                    <StatusLamp size="sm" tone={lampTone} label={info.label} />
                    <span className="font-mono text-meta font-medium">{info.targetLabel}</span>
                    {!fmt.changed && <Badge variant="outline" tone="neutral">未变化</Badge>}
                  </span>
                  <span className={`min-w-0 break-words text-meta ${textCls}`}>
                    {formatSubCheckText(info)}
                  </span>
                </InsetRow>
              );
            })}
          </InsetRows>
          </div>
        )}
      </div>
    </InsetGroup>
  );
}

/** 展示保存前订阅改动预演结果；普通用户视图严禁渲染用户名、VPS 名称或 gate_id。 */
export function SubImpactPanel({
  preview,
  impact,
  previewError,
  admin,
}: {
  preview?: readonly string[];
  impact?: SubImpact | null;
  previewError?: string;
  admin?: boolean;
}) {
  const roleAdmin = useIsAdmin();
  const showAdmin = admin ?? roleAdmin;
  const summary = summarizeSubImpact(impact);
  const users = impact?.users ?? [];
  const gates = showAdmin ? (impact?.gates ?? []) : [];
  const previewLines = (preview ?? []).filter((line) => typeof line === "string" && line.trim() !== "");

  return (
    <div className="stack">
      {previewError && (
        <Notice tone="bad" role="alert">
          <div className="stack-tight">
            <strong>预演失败，未自动保存</strong>
            <p className="m-0 break-words text-meta">{previewError}</p>
            <p className="m-0 text-meta text-[var(--weir-ink-2)]">可取消返回检查，或选择「仍要保存」继续提交。</p>
          </div>
        </Notice>
      )}

      {!previewError && summary.hasFailed && (
        <Notice tone="bad" role="alert">
          {summary.failedWarning}
        </Notice>
      )}

      {!previewError && previewLines.length > 0 && (
        <InsetGroup title="变更说明">
          <ul className="m-0 list-disc space-y-1 pl-4 text-meta text-[var(--weir-ink-2)]">
            {previewLines.map((line, idx) => (
              <li key={`${idx}:${line}`} className="break-words">{line}</li>
            ))}
          </ul>
        </InsetGroup>
      )}

      {!previewError && summary.isEmpty ? (
        <Notice tone="info" role="status">
          {EMPTY_IMPACT_TEXT}
        </Notice>
      ) : (
        !previewError && users.map((user) => (
          <ImpactUserSection
            key={user.user_id}
            user={user}
            showAdmin={showAdmin}
            showHeader={showAdmin || users.length > 1}
          />
        ))
      )}

      {!previewError && showAdmin && gates.length > 0 && (
        <InsetGroup title="受影响的 VPS" description="按目标内核驱动判断是否支持热更新。">
          <InsetRows>
            {gates.map((gate) => {
              const restartInfo = formatGateRestart(gate.restart);
              return (
                <InsetRow
                  key={gate.gate_id}
                  className="flex flex-wrap items-center justify-between gap-[var(--weir-gap-7)]"
                >
                  <div className="min-w-0 flex-1 space-y-0.5">
                    <div className="font-medium text-body">{gate.name || `VPS #${gate.gate_id}`}</div>
                    {gate.reason && (
                      <div className="text-meta text-[var(--weir-ink-3)]">{gate.reason}</div>
                    )}
                  </div>
                  <Badge variant="soft" tone={restartInfo.tone}>
                    {restartInfo.label}
                  </Badge>
                </InsetRow>
              );
            })}
          </InsetRows>
        </InsetGroup>
      )}
    </div>
  );
}

/** 独立预演确认弹窗：展示影响明细并承担真正的提交确认。 */
export function SubImpactDialog({
  open,
  title,
  description,
  preview,
  impact,
  previewError,
  admin,
  confirmText = "确认保存",
  cancelText = "取消",
  busy = false,
  busyText = "正在保存…",
  error,
  onCancel,
  onConfirm,
}: {
  open: boolean;
  title: string;
  description?: string;
  preview?: readonly string[];
  impact?: SubImpact | null;
  previewError?: string;
  admin?: boolean;
  confirmText?: string;
  cancelText?: string;
  busy?: boolean;
  busyText?: string;
  error?: string;
  onCancel: () => void;
  onConfirm: () => void | Promise<void>;
}) {
  if (!open) return null;
  const variant = impactConfirmVariant(impact, previewError);
  const label = previewError ? "仍要保存" : confirmText;
  return (
    <Dialog open onOpenChange={(next) => { if (!next && !busy) onCancel(); }}>
      <DialogContent size="lg">
        <DialogTitle>{title}</DialogTitle>
        <DialogDescription>
          {description ?? "保存前已执行只读预演，请核对影响范围后再确认提交。"}
        </DialogDescription>
        <SubImpactPanel
          preview={preview}
          impact={impact}
          previewError={previewError}
          admin={admin}
        />
        <DialogFooter error={error}>
          <Button type="button" variant="ghost" disabled={busy} onClick={onCancel}>
            {cancelText}
          </Button>
          <Button
            type="button"
            variant={variant}
            disabled={busy}
            busy={busy}
            busyText={busyText}
            onClick={() => void onConfirm()}
          >
            {label}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

export interface PendingDryRun<T = unknown> {
  title: string;
  description?: string;
  confirmText?: string;
  busyText?: string;
  preview?: string[];
  impact?: SubImpact;
  previewError?: string;
  admin?: boolean;
  onCancel?: () => void;
  commit: () => Promise<T>;
  onSuccess?: (result: T) => void | Promise<void>;
}

/**
 * 统一的「先 ?dryRun=true 预演 → 弹窗确认 → 真正提交」控制器。
 * - 字段级错误（如 protected_host_direct、invalid_group_name）通过 fieldErrorCodes 拦下并交给调用方显示在字段下方，不弹影响面板。
 * - 其余预演失败（如 500 preview_failed 或网络异常）仍打开弹窗展示真实错误，提供「仍要保存」或取消，绝不静默直接保存。
 */
export function useDryRunConfirm() {
  const [previewing, setPreviewing] = useState(false);
  const [committing, setCommitting] = useState(false);
  const [commitError, setCommitError] = useState("");
  const [pending, setPending] = useState<PendingDryRun<unknown> | null>(null);

  const runPreview = useCallback(async <T,>(opts: {
    path: string;
    method: string;
    body?: unknown;
    title: string;
    description?: string;
    confirmText?: string;
    busyText?: string;
    admin?: boolean;
    fieldErrorCodes?: readonly string[];
    onFieldError?: (error: ApiError) => void;
    onPreviewAbort?: (error: unknown) => void;
    onCancel?: () => void;
    commit: () => Promise<T>;
    onSuccess?: (result: T) => void | Promise<void>;
  }): Promise<"opened" | "field_error" | "aborted"> => {
    setPreviewing(true);
    setCommitError("");
    try {
      const res = await api(withDryRun(opts.path), opts.method, opts.body);
      const dry: DryRunResult = extractDryRun(res);
      setPending({
        title: opts.title,
        description: opts.description,
        confirmText: opts.confirmText,
        busyText: opts.busyText,
        preview: dry.preview,
        impact: dry.impact,
        admin: opts.admin,
        onCancel: opts.onCancel,
        commit: opts.commit as () => Promise<unknown>,
        onSuccess: opts.onSuccess as ((result: unknown) => void | Promise<void>) | undefined,
      });
      return "opened";
    } catch (error) {
      if (
        error instanceof ApiError &&
        opts.fieldErrorCodes?.includes(error.code)
      ) {
        opts.onFieldError?.(error);
        return "field_error";
      }
      if (opts.onPreviewAbort && error instanceof ApiError && error.status >= 400 && error.status < 500) {
        opts.onPreviewAbort(error);
        return "aborted";
      }
      const message = error instanceof Error ? error.message : String(error);
      setPending({
        title: opts.title,
        description: opts.description,
        confirmText: opts.confirmText,
        busyText: opts.busyText,
        previewError: message,
        admin: opts.admin,
        onCancel: opts.onCancel,
        commit: opts.commit as () => Promise<unknown>,
        onSuccess: opts.onSuccess as ((result: unknown) => void | Promise<void>) | undefined,
      });
      return "opened";
    } finally {
      setPreviewing(false);
    }
  }, []);

  const cancel = useCallback(() => {
    if (committing) return;
    const onCancel = pending?.onCancel;
    setPending(null);
    setCommitError("");
    onCancel?.();
  }, [committing, pending]);

  const confirm = useCallback(async () => {
    if (!pending || committing) return;
    setCommitting(true);
    setCommitError("");
    try {
      const res = await pending.commit();
      setPending(null);
      await pending.onSuccess?.(res);
    } catch (error) {
      setCommitError(error instanceof Error ? error.message : String(error));
    } finally {
      setCommitting(false);
    }
  }, [committing, pending]);

  const dialog = (
    <SubImpactDialog
      open={pending !== null}
      title={pending?.title ?? ""}
      description={pending?.description}
      preview={pending?.preview}
      impact={pending?.impact}
      previewError={pending?.previewError}
      admin={pending?.admin}
      confirmText={pending?.confirmText}
      busy={committing}
      busyText={pending?.busyText ?? "正在保存…"}
      error={commitError}
      onCancel={cancel}
      onConfirm={confirm}
    />
  );

  return {
    previewing,
    committing,
    busy: previewing || committing,
    open: pending !== null,
    runPreview,
    cancel,
    dialog,
  };
}
