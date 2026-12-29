// VPS 专用地址设置与每台 VPS 连接状态汇总组件；导出 useGateOrigin() 供 VPS 列表复用。
// 仅管理员可见，非管理员不发起 /admin/gate-origin 请求。
import { useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import {
  ActionGroup,
  Badge,
  Button,
  Collapsible,
  Field,
  Form,
  Input,
  InsetRow,
  InsetRows,
  Notice,
  StatusLamp,
  useConfirm,
  type LampTone,
} from "@weir/ui";
import { api } from "../api";
import { useFormAction, useRowAction } from "../lib/action";
import { useDraft } from "../lib/dirty";
import { date } from "../lib/models";
import { formatHost, maskSensitiveText, maskURLHost, usePrivacy } from "../lib/privacy";
import { useLiveRefetch, useQuery } from "../lib/query";
import { useIsAdmin } from "../lib/role";
import { State } from "./feedback";
import { ObjectLink } from "./object-link";
import { Section } from "./system-settings";

export type GateOriginState =
  | "connected"
  | "pending_upgrade"
  | "switching"
  | "switch_failed"
  | "rolled_back"
  | "loopback"
  | "offline"
  | "unknown";

export interface GateOriginGate {
  id: number;
  name: string;
  center_url: string;
  version: string;
  state: GateOriginState;
  target: string;
  error: string;
  reported_at: string | null;
}

export interface GateOriginView {
  gate_origin: string;
  center_origin: string;
  effective: string;
  center_version: string;
  gates: GateOriginGate[];
}

export function useGateOrigin(enabled = true) {
  const interval = useLiveRefetch(30_000, 120_000);
  return useQuery({
    queryKey: ["gate-origin"],
    queryFn: () => api("/admin/gate-origin") as Promise<GateOriginView>,
    enabled,
    refetchInterval: interval,
  });
}

export function formatCenterHost(url: string | null | undefined, masked: boolean): string {
  if (!url || !url.trim()) return "未知";
  const trimmed = url.trim();
  try {
    const parsed = new URL(trimmed);
    const host = parsed.host || parsed.hostname;
    if (!host) return "未知";
    return formatHost(host, masked);
  } catch {
    return formatHost(trimmed, masked);
  }
}

export function gateOriginStateMeta(
  gate: Pick<GateOriginGate, "state" | "error"> | null | undefined,
  opts: { masked?: boolean } = {},
): { label: string; title?: string; error?: string; tone: "ok" | "warn" | "bad" | "info" | "neutral"; lamp: LampTone } {
  const masked = Boolean(opts.masked);
  const errText = gate?.error?.trim() ? maskSensitiveText(gate.error.trim(), masked) : "";
  switch (gate?.state) {
    case "connected":
      return { label: "已切换", tone: "ok", lamp: "ok" };
    case "pending_upgrade":
      return { label: "待升级", tone: "warn", lamp: "warn" };
    case "switching":
      return { label: "切换中", tone: "info", lamp: "active" };
    case "switch_failed":
      return {
        label: "切换失败",
        title: errText ? `切换失败：${errText}` : "切换失败",
        error: errText || undefined,
        tone: "bad",
        lamp: "bad",
      };
    case "rolled_back":
      return {
        label: "已回滚",
        title: errText ? `已回滚：${errText}` : "已回滚",
        error: errText || undefined,
        tone: "bad",
        lamp: "bad",
      };
    case "loopback":
      return { label: "本机回环", tone: "neutral", lamp: "off" };
    case "offline":
      return { label: "离线", tone: "neutral", lamp: "off" };
    default:
      return { label: "未知", tone: "neutral", lamp: "unknown" };
  }
}

export function GateOriginSection() {
  const isAdmin = useIsAdmin();
  const q = useGateOrigin(isAdmin);

  if (!isAdmin) return null;

  return (
    <Section
      sub
      title="VPS 专用地址"
      description="中心接入 Cloudflare 橙云时，为 VPS 心跳单独指定灰云直连地址（例如 https://gate.example.com）。"
    >
      {q.isPending || q.error || !q.data ? (
        <State loading={q.isPending} error={q.error} onRetry={() => void q.refetch()} />
      ) : (
        <GateOriginBody value={q.data} refetch={() => void q.refetch()} />
      )}
    </Section>
  );
}

function GateOriginBody({ value, refetch }: { value: GateOriginView; refetch: () => void }) {
  const client = useQueryClient();
  const confirm = useConfirm();
  const { masked } = usePrivacy();
  const [listOpen, setListOpen] = useState(false);

  const draft = useDraft({ gate_origin: value.gate_origin ?? "" });
  const dirty = draft.changed;
  const { run, isBusy } = useRowAction<string>();

  const save = useFormAction(
    () => api("/admin/gate-origin", "PUT", { gate_origin: draft.value.gate_origin.trim() }) as Promise<GateOriginView>,
    {
      ok: "VPS 专用地址已保存",
      fields: {
        invalid_origin: "gate_origin",
        invalid_gate_origin: "gate_origin",
      },
      onSuccess: async (saved) => {
        client.setQueryData<GateOriginView>(["gate-origin"], saved);
        draft.commit({ gate_origin: saved.gate_origin ?? "" });
        await client.invalidateQueries({ queryKey: ["center-origin"] });
        refetch();
      },
    },
  );

  const handleClear = async () => {
    const ok = await confirm({
      title: "清除 VPS 专用地址？",
      description: "清除后，已配对的 VPS 将改回使用中心地址进行心跳连接。",
      confirmText: "清除",
    });
    if (!ok) return;
    await run(
      "clear",
      async () => {
        const saved = (await api("/admin/gate-origin", "PUT", { gate_origin: "" })) as GateOriginView;
        client.setQueryData<GateOriginView>(["gate-origin"], saved);
        draft.commit({ gate_origin: saved.gate_origin ?? "" });
        await client.invalidateQueries({ queryKey: ["center-origin"] });
        refetch();
      },
      "已清除 VPS 专用地址",
      { fail: "清除 VPS 专用地址失败" },
    );
  };

  const gates = Array.isArray(value.gates) ? value.gates : null;
  const connectedCount = gates ? gates.filter((g) => g.state === "connected").length : null;
  const pendingUpgradeCount = gates ? gates.filter((g) => g.state === "pending_upgrade").length : null;
  const failedCount = gates
    ? gates.filter((g) => g.state === "switch_failed" || g.state === "rolled_back").length
    : null;
  const summaryText =
    gates && connectedCount !== null && pendingUpgradeCount !== null && failedCount !== null
      ? `${connectedCount} 台已切换 / ${pendingUpgradeCount} 台待升级 / ${failedCount} 台失败`
      : "未知";

  const busy = save.busy || isBusy();

  return (
    <div className="stack">
      <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-meta text-[var(--weir-ink-3)]">
        <span>
          当前生效：
          <code className="text-[var(--weir-ink-2)]">
            {value.effective ? maskURLHost(value.effective, masked) : "未知"}
          </code>
        </span>
        <span>
          中心地址：
          <code className="text-[var(--weir-ink-2)]">
            {value.center_origin ? maskURLHost(value.center_origin, masked) : "未知"}
          </code>
        </span>
        <span>
          中心版本：<code className="text-[var(--weir-ink-2)]">{value.center_version || "未知"}</code>
        </span>
      </div>

      <Form busy={save.busy} errors={save.errors} onSubmit={() => void save.submit()}>
        <Field
          label="VPS 专用地址"
          name="gate_origin"
          hint="须为灰云直连的 HTTPS 地址；留空或点击清除则沿用中心地址。"
        >
          <Input
            autoComplete="off"
            className="font-[family-name:var(--weir-mono)]"
            placeholder="https://gate.example.com"
            disabled={busy}
            value={draft.value.gate_origin}
            onChange={(e) => draft.set({ gate_origin: e.target.value })}
          />
        </Field>

        <ActionGroup>
          <Button type="submit" size="sm" disabled={busy || !dirty} busy={save.busy} busyText="正在保存…">
            保存
          </Button>
          <Button
            type="button"
            size="sm"
            variant="outline"
            disabled={busy || !value.gate_origin}
            busy={isBusy("clear")}
            busyText="正在清除…"
            onClick={() => void handleClear()}
          >
            清除
          </Button>
          {dirty && (
            <Button type="button" size="sm" variant="ghost" disabled={busy} onClick={draft.reset}>
              放弃修改
            </Button>
          )}
        </ActionGroup>

        {save.error && <Notice tone="bad">{save.error}</Notice>}
      </Form>

      <div className="stack-tight">
        <div className="flex flex-wrap items-center gap-2 text-meta">
          <span className="text-[var(--weir-ink-2)] tabular-nums">{summaryText}</span>
          {pendingUpgradeCount !== null && pendingUpgradeCount > 0 && (
            <Badge variant="soft" tone="warn" className="tabular-nums">
              {pendingUpgradeCount} 台待升级
            </Badge>
          )}
          {failedCount !== null && failedCount > 0 && (
            <Badge variant="soft" tone="bad" className="tabular-nums">
              {failedCount} 台失败
            </Badge>
          )}
        </div>

        <Collapsible
          variant="section"
          open={listOpen}
          onOpenChange={setListOpen}
          title="查看每台 VPS 连接状态"
          summary={summaryText}
        >
          {!gates ? (
            <Notice tone="info">连接状态未知，请稍后刷新重试。</Notice>
          ) : gates.length === 0 ? (
            <small className="block text-[var(--weir-ink-3)]">暂无已配对的 VPS。</small>
          ) : (
            <InsetRows>
              {gates.map((g) => {
                const meta = gateOriginStateMeta(g, { masked });
                return (
                  <InsetRow key={g.id} className="stack-tight">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <div className="min-w-0 flex-1">
                        <div className="flex flex-wrap items-center gap-2">
                          <ObjectLink to={{ type: "gate", id: g.id, name: g.name || `VPS #${g.id}` }} />
                          <code className="break-all text-meta text-[var(--weir-ink-2)]">
                            {g.center_url ? maskURLHost(g.center_url, masked) : "未知"}
                          </code>
                        </div>
                        <small className="block text-[var(--weir-ink-3)]">
                          版本 {g.version || "未知"} · 上报于 {g.reported_at ? date(g.reported_at) : "未知"}
                          {g.target && g.target !== g.center_url ? ` · 目标 ${maskURLHost(g.target, masked)}` : ""}
                        </small>
                      </div>
                      <Badge variant="status" tone={meta.tone} className="shrink-0" title={meta.title}>
                        <StatusLamp size="sm" tone={meta.lamp} />
                        {meta.label}
                      </Badge>
                    </div>
                    {meta.error && (
                      <small className="block whitespace-normal break-words text-[var(--weir-bad-ink)] [overflow-wrap:anywhere]">
                        {meta.error}
                      </small>
                    )}
                  </InsetRow>
                );
              })}
            </InsetRows>
          )}
        </Collapsible>
      </div>
    </div>
  );
}
