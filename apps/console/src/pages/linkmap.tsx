import { useEffect, useState } from "react";
// 链路页（设计稿 ALinkmap）：大字结论下是一条条链路卡（用户 → 入口 VPS → 出口，点线亮度随实时速率）；背景地球画出航线。
// 平面地图与详情、全部路径表折叠在下面（键盘与读屏用表格）。管理员看全部，可按用户、VPS 筛选；普通用户只看自己的。
import { useSearchParams } from "react-router-dom";
import { Badge, Card, CardContent, Collapsible, PageHeader, ResizableSplit, Select, SelectContent, SelectItem, SelectTrigger, SelectValue, Table, TableBody, TableCell, TableHead, TableHeader, TableRow, ScrollArea } from "@weir/ui";
import { State } from "../components/feedback";
import { LinkMapCanvas } from "../components/link-map-canvas";
import { LinkMapDetail } from "../components/link-map-detail";
import { field, useConsoleContext } from "../lib/console-context";
import { bytes } from "../lib/models";
import { liveReasonText, placeText, rateText, useLinkMap } from "../lib/linkmap";

export function LinkMapPage({ admin, embedded = false }: { admin: boolean; embedded?: boolean }) {
  const { map: m, error, store, reload } = useLinkMap(admin);
  const [params, setParams] = useSearchParams();
  const selected = params.get("sel");
  const [detailOpen, setDetailOpen] = useState(!!selected);
  useEffect(() => { if (selected) setDetailOpen(true); }, [selected]);
  const user = params.get("user") ? Number(params.get("user")) : undefined;
  const gate = params.get("gate") ? Number(params.get("gate")) : undefined;
  const set = (patch: Record<string, string | undefined>) => {
    const next = new URLSearchParams(params);
    for (const [k, v] of Object.entries(patch)) {
      if (v === undefined || v === "") next.delete(k);
      else next.set(k, v);
    }
    setParams(next, { replace: true });
  };
  useConsoleContext({
    page: embedded ? "我的节点" : "链路",
    tab: embedded ? "链路" : undefined,
    notices: m ? [`${m.gates.length} 台 VPS，${m.paths.length} 条路径`, m.geo.ready ? "IP 定位数据已就绪" : `IP 定位：${m.geo.error ?? "未就绪"}`] : [],
    form: [field("user", "筛选用户", m?.users?.find((u) => u.id === user)?.name), field("gate", "筛选 VPS", m?.gates.find((g) => g.id === gate)?.name), field("sel", "选中", selected)],
  });
  const header = embedded ? null : (
    <PageHeader
      size="hero"
      title={m ? (() => { const paths = m.paths.filter(p => (user === undefined || p.user_id === user) && (gate === undefined || p.gate_id === gate)); const unknown = paths.some(p => store.stale(p.gate_id) || store.smooth(store.paths.get(p.id)) == null); const active = paths.filter((p) => !store.stale(p.gate_id) && (store.smooth(store.paths.get(p.id)) ?? 0) > 0).length; return active > 0 ? <>{active} 条链路<br />正在使用</> : <>{paths.length} 条链路<br />{unknown ? "实时流量未知" : "此刻没有流量"}</>; })() : "链路"}
      description={(() => {
        const base = "从左到右：用户 → 入口 VPS → 实际出口；点击任一链路可查看节点与流量明细。";
        if (!m) return base;
        const gateIds = [...new Set(m.paths.filter((p) => (user === undefined || p.user_id === user) && (gate === undefined || p.gate_id === gate)).map((p) => p.gate_id))];
        const reasons = [...new Set(gateIds.filter((gid) => store.stale(gid)).map((gid) => {
          const gObj = m.gates.find((y) => y.id === gid);
          return `${gObj?.name ?? `VPS #${gid}`}：${liveReasonText(store, gid, gObj?.online)}`;
        }))];
        return reasons.length ? `${base} ${reasons.slice(0, 2).join("；")}${reasons.length > 2 ? "…" : ""}` : base;
      })()}
    />
  );
  if (!m) return <div className="stack">{header}<State loading={!error} error={error} onRetry={() => void reload()} /></div>;
  const visible = m.paths.filter((p) => (user === undefined || p.user_id === user) && (gate === undefined || p.gate_id === gate));
  const unknownPlaces = [
    ...m.gates.filter((g) => !g.place.known).map((g) => ({ id: "g:" + g.id, name: g.name, why: g.place.why })),
    ...m.exits.filter((x) => x.kind !== "direct" && x.kind !== "node" && x.kind !== "block" && !x.place.known).map((x) => ({ id: "x:" + x.id, name: x.label, why: x.place.why })),
  ];
  const tooltip = (id: string) => {
    if (id.startsWith("g:")) {
      const g = m.gates.find((y) => "g:" + y.id === id);
      return g ? `${g.name}\n${placeText(g.place)}${g.online ? "" : " · 离线"}\n实时状态：${liveReasonText(store, g.id, g.online)}` : "";
    }
    const x = m.exits.find((y) => "x:" + y.id === id);
    if (!x) return "";
    const fromGate = m.gates.find((y) => y.id === x.from_gate);
    const v = store.stale(x.from_gate) ? null : store.smooth(store.exits.get(x.id));
    return `${x.label}\n${placeText(x.place)}\n实时 ${v === null ? `未知（${liveReasonText(store, x.from_gate, fromGate?.online)}）` : rateText(v)}`;
  };
  return (
    <div className="stack">
      {header}
      {admin && (m.users?.length || m.gates.length > 1) ? (
        <div className="flex flex-wrap gap-2">
          <Select value={user === undefined ? "" : String(user)} onValueChange={(v) => set({ user: String(v) || undefined, sel: undefined })}>
            <SelectTrigger aria-label="按用户筛选" className="w-auto min-w-40"><SelectValue>{m.users?.find((u) => u.id === user)?.name ?? "全部用户"}</SelectValue></SelectTrigger>
            <SelectContent>
              <SelectItem value="">全部用户</SelectItem>
              {(m.users ?? []).map((u) => <SelectItem key={u.id} value={String(u.id)}>{u.name}</SelectItem>)}
            </SelectContent>
          </Select>
          <Select value={gate === undefined ? "" : String(gate)} onValueChange={(v) => set({ gate: String(v) || undefined, sel: undefined })}>
            <SelectTrigger aria-label="按 VPS 筛选" className="w-auto min-w-40"><SelectValue>{m.gates.find((g) => g.id === gate)?.name ?? "全部 VPS"}</SelectValue></SelectTrigger>
            <SelectContent>
              <SelectItem value="">全部 VPS</SelectItem>
              {m.gates.map((g) => <SelectItem key={g.id} value={String(g.id)}>{g.name}</SelectItem>)}
            </SelectContent>
          </Select>
        </div>
      ) : null}
      {visible.length === 0 ? (
        <State empty={admin ? "还没有用户在用节点" : "你的链接里还没有节点"} detail={admin ? "给用户分配节点后，这里列出每个用户经哪个入口、从哪个出口出去。" : "管理员给你分配节点后会出现在这里。"} />
      ) : (
        <div className="grid max-w-[781px] gap-[15px]">
          {visible.slice(0, 12).map((p) => {
            const x = m.exits.find((e) => e.id === p.exit_id);
            const g = m.gates.find((y) => y.id === p.gate_id);
            const v = store.stale(p.gate_id) ? null : store.smooth(store.paths.get(p.id));
            const level = v == null ? 0 : Math.min(1, Math.log10(1 + v / 1024) / 4);
            const liveText = v === null ? liveReasonText(store, p.gate_id, g?.online) : rateText(v);
            return (
              <button key={p.id} type="button" className="weir-route-card" aria-pressed={selected === p.id} onClick={() => set({ sel: p.id })}>
                <span className="min-w-0 text-left"><b className="block truncate">{admin ? `${p.user} · ${p.node}` : p.node}</b><small>{p.today_bytes === null ? "今天未知" : `今天 ${bytes(p.today_bytes)}`}</small></span>
                <span className="weir-route-stream" style={{ "--level": String(level) } as React.CSSProperties} aria-hidden />
                <span className="min-w-0 text-center"><b className="block truncate">{g?.name ?? "未知 VPS"}</b><small>{p.route === "chain" ? `自建 · ${p.chain ?? ""}` : p.node}</small></span>
                <span className="weir-route-stream" style={{ "--level": String(level) } as React.CSSProperties} aria-hidden />
                <span className="min-w-0 text-right"><b className="block truncate">{x?.label ?? "未知"}{x?.place?.city ? ` · ${x.place.city}` : ""}</b><small className="block truncate font-[family-name:var(--weir-mono)] tabular-nums" title={liveText}>{liveText}</small></span>
              </button>
            );
          })}
        </div>
      )}
      <p className="m-0 text-fine text-[var(--weir-ink-3)]">位置按 IP 估算，只对管理员显示；普通用户只看到自己的链路，背景地球也只显示自己能用的节点。{m.geo.ready ? " IP 定位数据来自 DB-IP（CC BY 4.0）。" : ` IP 定位：${m.geo.error ?? "未就绪"}。`}</p>
      <Collapsible title="平面地图与详情" open={detailOpen} onOpenChange={setDetailOpen}>
      {/* 宽屏：ResizableSplit 拖动调整地图与详情宽度；窄屏自动堆叠 */}
      <ResizableSplit
        orientation="horizontal"
        defaultRatio={0.68}
        minRatio={0.45}
        maxRatio={0.8}
        collapseBelow={900}
        aria-label="调整地图与详情宽度"
        first={
          <div className="stack gap-2 min-w-0">
            <LinkMapCanvas map={m} store={store} focus={{ user, gate }} selected={selected} onSelect={(id) => set({ sel: id ?? undefined })} tooltip={tooltip} />
            <small className="text-[var(--weir-ink-3)]">
              {store.connected ? "实时连接正常" : "实时连接中断，正在重连"} · 圆点是 VPS，菱形是出口，VPS 外的虚线圈是直接出去；线越粗流动越快表示速率越高，灰色虚线表示速率未知。
              {m.geo.ready ? " IP 定位数据来自 DB-IP（CC BY 4.0）。" : ` IP 定位：${m.geo.error ?? "未就绪"}。`}
            </small>
            {unknownPlaces.length > 0 && (
              <div className="flex flex-wrap items-center gap-1.5 text-meta">
                <span className="text-[var(--weir-ink-3)]">位置未知：</span>
                {unknownPlaces.map((u) => (
                  <button key={u.id} type="button" className="rounded-[var(--weir-radius-sm)] border border-[var(--weir-line)] px-1.5 py-0.5 hover:bg-[var(--weir-well)]" title={u.why} onClick={() => set({ sel: u.id })}>{u.name}</button>
                ))}
              </div>
            )}
          </div>
        }
        second={
          <Card className="flex h-full flex-col lg:[contain:size]" data-linkmap-detail><ScrollArea className="min-h-0 flex-1"><CardContent><LinkMapDetail m={m} store={store} selected={selected} /></CardContent></ScrollArea></Card>
        }
      />
      </Collapsible>
      <Collapsible title={`全部路径（${visible.length}）`}>
      <Card>
        <CardContent className="stack gap-2">
          <h2 className="font-semibold">路径</h2>
          {visible.length === 0 ? (
            <State empty={admin ? "还没有用户在用节点" : "你的链接里还没有节点"} detail={admin ? "给用户分配节点后，这里列出每个用户经哪个入口、从哪个出口出去。" : "管理员给你分配节点后会出现在这里。"} />
          ) : (
            <div>
              <Table>
                <TableHeader>
                  <TableRow>
                    {admin && <TableHead>用户</TableHead>}
                    <TableHead>入口</TableHead>
                    <TableHead>出口</TableHead>
                    <TableHead>实时</TableHead>
                    <TableHead>今天</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {visible.map((p) => {
                    const x = m.exits.find((e) => e.id === p.exit_id);
                    const g = m.gates.find((y) => y.id === p.gate_id);
                    const v = store.stale(p.gate_id) ? null : store.smooth(store.paths.get(p.id));
                    const on = selected === p.id;
                    const reason = v === null ? liveReasonText(store, p.gate_id, g?.online) : "";
                    return (
                      <TableRow key={p.id} tabIndex={0} aria-selected={on} className={on ? "bg-[var(--weir-accent-soft)]" : "cursor-pointer"}
                        onClick={() => set({ sel: p.id })} onKeyDown={(e) => (e.key === "Enter" || e.key === " ") && (e.preventDefault(), set({ sel: p.id }))}>
                        {admin && <TableCell>{p.user}</TableCell>}
                        <TableCell>{g?.name} · {p.node}</TableCell>
                        <TableCell>{x?.label ?? "未知"}{p.route === "chain" && <Badge variant="soft" tone="info" className="ml-1">自建</Badge>}</TableCell>
                        <TableCell className="tabular-nums" title={reason || undefined}>
                          {v === null ? <span className="text-[var(--weir-ink-3)]">未知 · {reason}</span> : rateText(v)}
                        </TableCell>
                        <TableCell className="whitespace-nowrap tabular-nums">{p.today_bytes === null ? "未知" : bytes(p.today_bytes)}</TableCell>
                      </TableRow>
                    );
                  })}
                </TableBody>
              </Table>
            </div>
          )}
        </CardContent>
      </Card>
      </Collapsible>
    </div>
  );
}
