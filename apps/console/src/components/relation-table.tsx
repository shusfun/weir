// 关系表格兜底视图（键盘与读屏友好，全部使用 @weir/ui Table 原语，无裸 table/button）。
import { useMemo, useState } from "react";
import { Badge, Button, Card, CardContent, ChipLabel, Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@weir/ui";
import { ArrowDown, ArrowUp } from "lucide-react";
import { formatByteRate } from "../lib/format-rate";
import { bytes } from "../lib/models";
import { buildRelationTableRows, formatBindingStatus, formatPriorityTag, type RelationGraphData } from "./relation-model";

type SortKey = "client" | "gate" | "priority" | "exit" | "rate" | "todayBytes";

export function RelationTable({
  graph,
  selectedKey,
  onSelect,
}: {
  graph: RelationGraphData;
  selectedKey?: string | null;
  onSelect: (key: string) => void;
}) {
  const [sortKey, setSortKey] = useState<SortKey>("rate");
  const [sortDir, setSortDir] = useState<"asc" | "desc">("desc");

  const toggleSort = (k: SortKey) => {
    if (sortKey === k) setSortDir((d) => (d === "asc" ? "desc" : "asc"));
    else {
      setSortKey(k);
      setSortDir(k === "priority" ? "asc" : "desc");
    }
  };

  const rows = useMemo(() => {
    const base = buildRelationTableRows(graph);
    const dir = sortDir === "asc" ? 1 : -1;
    return base.sort((a, b) => {
      if (sortKey === "rate" || sortKey === "todayBytes" || sortKey === "priority") {
        const av = a[sortKey] ?? -1;
        const bv = b[sortKey] ?? -1;
        return (av - bv) * dir;
      }
      return a[sortKey].localeCompare(b[sortKey], "zh-CN") * dir;
    });
  }, [graph, sortKey, sortDir]);

  const sortHead = (label: string, key: SortKey) => {
    const active = sortKey === key;
    return (
      <Button variant="ghost" size="xs" className="-ml-2 font-medium" onClick={() => toggleSort(key)}>
        <span>{label}</span>
        {active && (sortDir === "asc" ? <ArrowUp className="size-3" /> : <ArrowDown className="size-3" />)}
      </Button>
    );
  };

  return (
    <Card className="overflow-hidden p-0">
      <CardContent className="p-0">
        <div className="overflow-x-auto">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{sortHead("客户端 / 规则", "client")}</TableHead>
                <TableHead>{sortHead("VPS · 节点", "gate")}</TableHead>
                <TableHead>{sortHead("路由与优先级", "priority")}</TableHead>
                <TableHead>{sortHead("落地代理", "exit")}</TableHead>
                {graph.mode === "realtime" && <TableHead>生效状态</TableHead>}
                {graph.mode === "realtime" && <TableHead>{sortHead("速率", "rate")}</TableHead>}
                {graph.mode === "realtime" && <TableHead>{sortHead("今天流量", "todayBytes")}</TableHead>}
              </TableRow>
            </TableHeader>
            <TableBody>
              {rows.length === 0 ? (
                <TableRow>
                  <TableCell colSpan={graph.mode === "realtime" ? 7 : 4} className="py-8 text-center text-[var(--weir-ink-3)]">
                    暂无匹配记录
                  </TableCell>
                </TableRow>
              ) : (
                rows.map((r) => {
                  const selected = selectedKey === r.targetKey;
                  const bindTone = r.bindingStatus === "applied" ? "ok" : r.bindingStatus === "failed" ? "bad" : r.bindingStatus === "waiting" ? "warn" : "neutral";
                  return (
                    <TableRow
                      key={r.id}
                      tabIndex={0}
                      aria-selected={selected}
                      className={selected ? "bg-[var(--weir-accent-soft)] cursor-pointer" : "cursor-pointer"}
                      onClick={() => onSelect(r.targetKey)}
                      onKeyDown={(e) => {
                        if (e.key === "Enter" || e.key === " ") {
                          e.preventDefault();
                          onSelect(r.targetKey);
                        }
                      }}
                    >
                      <TableCell>
                        <strong className="block truncate">{r.client}</strong>
                        {r.clientSub && <small className="block truncate text-[var(--weir-ink-3)]">{r.clientSub}</small>}
                      </TableCell>
                      <TableCell>
                        <span className="block truncate">{r.gate}</span>
                        <small className="block truncate text-[var(--weir-ink-3)]">{r.node}</small>
                      </TableCell>
                      <TableCell>
                        <div className="flex flex-wrap items-center gap-1">
                          <ChipLabel tone={r.routeKind === "chain" ? "info" : r.routeKind === "rule" ? "warn" : undefined}>
                            {r.routeText}
                          </ChipLabel>
                          {r.priority !== null && r.routeKind !== "rule" && (
                            <span className="font-[family-name:var(--weir-mono)] text-fine text-[var(--weir-ink-3)]">
                              {formatPriorityTag(r.priority)}
                            </span>
                          )}
                          {!r.enabled && <ChipLabel tone="off">已停用</ChipLabel>}
                        </div>
                      </TableCell>
                      <TableCell>
                        <span className="block truncate">{r.exit}</span>
                        {r.exitSub && <small className="block truncate text-[var(--weir-ink-3)]">{r.exitSub}</small>}
                      </TableCell>
                      {graph.mode === "realtime" && (
                        <TableCell>
                          <Badge variant="status" tone={bindTone}>{formatBindingStatus(r.bindingStatus)}</Badge>
                        </TableCell>
                      )}
                      {graph.mode === "realtime" && (
                        <TableCell className="whitespace-nowrap font-[family-name:var(--weir-mono)] tabular-nums" title={r.staleReason}>
                          {r.rate === null ? <span className="text-[var(--weir-ink-3)]">未知</span> : formatByteRate(r.rate)}
                        </TableCell>
                      )}
                      {graph.mode === "realtime" && (
                        <TableCell className="whitespace-nowrap font-[family-name:var(--weir-mono)] tabular-nums">
                          {r.todayBytes === null ? <span className="text-[var(--weir-ink-3)]">未知</span> : bytes(r.todayBytes)}
                        </TableCell>
                      )}
                    </TableRow>
                  );
                })
              )}
            </TableBody>
          </Table>
        </div>
      </CardContent>
    </Card>
  );
}
