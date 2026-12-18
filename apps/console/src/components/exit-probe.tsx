import { useState } from "react";
import {
  Badge,
  Button,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogTitle,
  Field,
  Form,
  Notice,
  Segmented,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  Tabs,
  TabsList,
  TabsPanel,
  TabsTab,
} from "@weir/ui";
import { api } from "../api";
import { useFormAction } from "../lib/action";
import { useConsoleContext } from "../lib/console-context";
import type { ExitItem } from "../lib/core";
import { exitTitle } from "../lib/exits";
import { maskSensitiveText, usePrivacy } from "../lib/privacy";
import { exitKindName, ProbeReadouts } from "./chain-exit";
import { ConcurrencyProbePanel } from "./concurrency-probe-dialog";
import { State } from "./feedback";
import { WaitText } from "./wait";

// 主动实测与并发压测统一收口：默认先进入所选标签页，运行中禁止关闭弹窗。
export function ExitProbe({ exit, base, gates, loading, error, retry, close, saved, initialTab = "single" }: {
  exit: ExitItem;
  base: "/admin" | "/me";
  gates: { id: number; name: string }[];
  loading: boolean;
  error: unknown;
  retry: () => void;
  close: () => void;
  saved: () => void;
  initialTab?: "single" | "concurrency";
}) {
  const { masked } = usePrivacy();
  const pinnedOnly = exit.pin_mode === "pinned" && !!exit.pinned_gate_id;
  const pendingRebind = exit.pin_mode === "pending_rebind";
  const visibleGates = pinnedOnly ? gates.filter((g) => g.id === exit.pinned_gate_id) : gates;
  const [tab, setTab] = useState<"single" | "concurrency">(initialTab);
  const [where, setWhere] = useState(pinnedOnly ? String(exit.pinned_gate_id) : "center");
  const [result, setResult] = useState<ExitItem["probe"] | null>(null);
  const [concurrencyBusy, setConcurrencyBusy] = useState(false);

  const save = useFormAction(async (track) => {
    setResult(null);
    return api(`${base}/exits/${exit.id}/probe`, "POST", where === "center" ? { location: "center" } : { gate_id: Number(where) }, track);
  }, { onSuccess: (r: ExitItem["probe"]) => { setResult(r); saved(); } });

  const busy = save.busy || concurrencyBusy;
  const choose = (value: string | null) => {
    if (value && value !== where && !busy) { setWhere(value); setResult(null); }
  };

  const pinnedLabel = exit.pinned_gate_name || gates.find((g) => g.id === exit.pinned_gate_id)?.name || (exit.pinned_gate_id ? `VPS #${exit.pinned_gate_id}` : "锁定入口 VPS");
  const locationLabel = where === "center" ? "中心" : gates.find((g) => String(g.id) === where)?.name ?? pinnedLabel;
  const targetName = exit.remark?.trim() || (exit.address ? (exit.port ? `${exit.address}:${exit.port}` : exit.address) : exitTitle(exit));
  const kindLabel = exit.kind === "node" ? "VPS 中转" : exit.kind === "socks5" ? "SOCKS5" : exit.kind === "http" ? "HTTP" : exit.kind === "https" ? "HTTPS" : (exitKindName[exit.kind] ?? exit.kind);
  const existing = (exit.probes ?? []).find((p) => (where === "center" ? p.location === "center" : p.location === "gate" && String(p.gate_id) === where));
  const shownResult = result ?? existing ?? null;
  const locationBlocked = pendingRebind
    ? "原绑定入口已删除，请先重新绑定或改为不限制后再实测。"
    : where !== "center" && (loading || !!error)
      ? "正在等待可用 VPS 列表加载完成。"
      : "";

  useConsoleContext({ dialog: { title: "实测代理" } });

  const locationSelector = pendingRebind ? (
    <Notice tone="warn">原绑定入口「{maskSensitiveText(exit.pinned_gate_name || "已删除 VPS", masked)}」已删除；请先编辑代理并重新绑定新入口 VPS，或改为不限制后再实测。</Notice>
  ) : pinnedOnly ? (
    <>
      <Notice tone="info">此出口已锁定单源入口，仅允许从「{maskSensitiveText(pinnedLabel, masked)}」发起实测，已禁止经控制中心或其他 VPS 发包。</Notice>
      <Field label="测试发起位置" name="location">
        <Segmented
          fullWidth="mobile"
          aria-label="测试发起位置"
          value={where}
          disabled={busy}
          onValueChange={choose}
          options={[[String(exit.pinned_gate_id), pinnedLabel] as const]}
        />
      </Field>
    </>
  ) : (
    <Field label="测试发起位置" name="location">
      {visibleGates.length > 0 && visibleGates.length <= 3 ? (
        <Segmented
          fullWidth="mobile"
          aria-label="测试发起位置"
          value={where}
          disabled={busy}
          onValueChange={choose}
          options={[["center", "控制中心"], ...visibleGates.map((g) => [String(g.id), g.name] as const)]}
        />
      ) : (
        <Select value={where} onValueChange={choose} disabled={busy}>
          <SelectTrigger><SelectValue>{locationLabel}</SelectValue></SelectTrigger>
          <SelectContent><SelectItem value="center">控制中心</SelectItem>{visibleGates.map((g) => <SelectItem key={g.id} value={String(g.id)}>{g.name}</SelectItem>)}</SelectContent>
        </Select>
      )}
    </Field>
  );

  return (
    <Dialog open onOpenChange={(open) => !open && !busy && close()}>
      <DialogContent size="lg">
        <DialogTitle className="flex flex-wrap items-center gap-2">
          <span className="break-all">实测 · {maskSensitiveText(targetName, masked)}</span>
          <Badge variant="soft" tone="neutral">{kindLabel}</Badge>
        </DialogTitle>
        <DialogDescription>支持单次连通吞吐检查，以及复用临时内核的阶梯/固定并发压测；中心测通不代表指定 VPS 可用。</DialogDescription>

        <Tabs
          value={tab}
          onValueChange={(next) => {
            if (!busy && (next === "single" || next === "concurrency")) setTab(next);
          }}
        >
          <TabsList aria-label="实测模式切换">
            <TabsTab value="single">单次实测</TabsTab>
            <TabsTab value="concurrency">并发压测</TabsTab>
          </TabsList>

          <TabsPanel value="single">
            {tab === "single" && (
              <Form busy={save.busy} errors={save.errors} onSubmit={() => void save.submit()}>
                {locationSelector}
                {(loading || error) ? <State loading={loading && !error} error={error} onRetry={retry} /> : null}
                <ProbeReadouts result={shownResult} location={locationLabel} historical={!result && Boolean(existing)} />
                <DialogFooter error={save.error} status={<WaitText wait={save.wait} />}>
                  <Button type="button" variant="ghost" onClick={close} disabled={save.busy}>关闭</Button>
                  <Button type="submit" busy={save.busy} busyText="正在实测…" disabled={pendingRebind || (where !== "center" && (loading || !!error))}>开始实测</Button>
                </DialogFooter>
              </Form>
            )}
          </TabsPanel>

          <TabsPanel value="concurrency">
            {tab === "concurrency" && (
              <ConcurrencyProbePanel
                targetKind="exit"
                targetId={exit.id}
                targetName={targetName}
                role={base === "/admin" ? "admin" : "user"}
                location={where === "center" ? "center" : "gate"}
                gateId={where === "center" ? undefined : Number(where)}
                gateName={locationLabel}
                blockedReason={locationBlocked || undefined}
                topSlot={
                  <>
                    {locationSelector}
                    {(loading || error) ? <State loading={loading && !error} error={error} onRetry={retry} /> : null}
                  </>
                }
                onBusyChange={setConcurrencyBusy}
                onClose={close}
                onSaved={saved}
              />
            )}
          </TabsPanel>
        </Tabs>
      </DialogContent>
    </Dialog>
  );
}
