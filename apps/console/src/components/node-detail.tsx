import { useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Button, Dialog, DialogContent, DialogDescription, DialogPinned, DialogTitle, StatusLamp } from "@weir/ui";
import { Sparkles } from "lucide-react";
import { api } from "../api";
import { useRowAction } from "../lib/action";
import { useConsoleContext } from "../lib/console-context";
import { nodeStatus, type Gate, type NodeItem } from "../lib/core";
import { openDsh } from "./dsh";
import { nodeTitle } from "./node-summary";
import { NodeDetailPage } from "./node-detail-page";
import { NodeEdit } from "./node-edit";

// NodeDetail：一个节点的全部细节与操作：能不能用、要放行的端口、出口、启用、实测、AI 调整、删除。
export function NodeDetail({ node: n, gate: g, nodes, close, changed, layout = "dialog" }: { node: NodeItem; gate?: Gate; nodes: NodeItem[]; close: () => void; changed: () => void; layout?: "dialog" | "page" }) {
  const { run, isBusy } = useRowAction<string>();
  const [statusLabel, statusTone, why] = nodeStatus(n, g);
  const title = nodeTitle(n);
  useConsoleContext({ object: { type: "node", name: title, id: n.id }, dialog: { title: "节点详情" } });
  const client = useQueryClient();
  const [editing, setEditing] = useState(false);
  const patch = async (enabled: boolean) => { const updated = await api(`/admin/nodes/${n.id}`, "PATCH", {enabled}) as NodeItem; client.setQueryData<NodeItem[]>(["nodes"],old=>old?.map(x=>x.id===n.id?updated:x)); void client.invalidateQueries({queryKey:["node",n.id]}); void client.invalidateQueries({queryKey:["gates"]}); };
  const content = (
    <NodeDetailPage
      node={n}
      gate={g}
      busy={isBusy()}
      layout={layout}
      onClose={layout === "dialog" ? close : undefined}
      tabKey={layout === "page" ? "tab" : "detail_tab"}
      onEdit={() => setEditing(true)}
      onToggle={(v) => void run("enable", () => patch(v), v ? "节点已启用" : "节点已停用")}
      extraActions={
        layout === "dialog" ? (
          <Button
            size="sm"
            variant="outline"
            onClick={() => {
              close();
              openDsh({
                notice: `dsh 已知道你在看节点「${title}」，直接说要怎么调整即可。`,
                nodeId: n.id,
                nodeName: title,
              });
            }}
          >
            <Sparkles />AI 调整
          </Button>
        ) : undefined
      }
    />
  );
  return <>
    {editing && <NodeEdit node={n} nodes={nodes} close={() => setEditing(false)} />}
    {layout === "page" ? content : <Dialog open onOpenChange={o => !o && close()}><DialogContent size="xl">
      <DialogTitle className="sr-only">{title}</DialogTitle>
      <DialogDescription className="sr-only">{why}</DialogDescription>
      <DialogPinned divider>
        <div className="flex min-w-0 items-center gap-2">
          <StatusLamp size="sm" tone={statusTone} label={statusLabel} />
          <span className="min-w-0 truncate text-headline font-semibold text-[var(--weir-ink)]" title={title}>
            {title}
          </span>
          <span className="hidden shrink-0 whitespace-nowrap text-meta text-[var(--weir-ink-3)] sm:inline">
            {statusLabel}
          </span>
        </div>
      </DialogPinned>
      <div className="px-4 pt-3 pb-4">{content}</div>
    </DialogContent></Dialog>}
  </>;
}
