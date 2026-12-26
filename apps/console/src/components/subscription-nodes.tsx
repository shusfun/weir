// 手动节点：按分组展示；可批量导入（链接 / Base64 / Clash YAML / sing-box JSON），分组可重命名或解散（节点保留）。
import { useState } from "react";
import { useQuery } from "../lib/query";
import { ActionGroup, Badge, Button, Dialog, DialogContent, DialogDescription, DialogFooter, DialogTitle, Field, Form, FormGrid, Input, InsetGroup, InsetRow, InsetRows, Notice, SkeletonList, Switch, SwitchField, Textarea, useToast, useConfirm, usePrompt } from "@weir/ui";
import { Plus, Trash2, Upload } from "lucide-react";
import { api } from "../api";
import { useFormAction, useRowAction } from "../lib/action";
import type { ManualNode } from "../lib/subscriptions";
import { State } from "./feedback";
import { field, useConsoleContext } from "../lib/console-context";

export function useManualNodes() {
  return useQuery({ queryKey: ["subscription-nodes"], queryFn: () => api("/admin/subscriptions/nodes") as Promise<{ items: ManualNode[]; groups: Record<string, number> }> });
}

const protocolOf = (url: string) => url.split("://")[0]?.toLowerCase() || "?";

// 没填名称时取链接 # 后的备注；备注里有不合法的 % 转义时原样显示，不让整个列表报错。
export function nodeName(n: ManualNode) {
  if (n.name) return n.name;
  const tag = n.url.split("#")[1] ?? "";
  try {
    return decodeURIComponent(tag) || "未命名";
  } catch {
    return tag;
  }
}

export function NodesPanel() {
  const confirm = useConfirm();
  const prompt = usePrompt();
  const toast = useToast();
  const q = useManualNodes();
  const [edit, setEdit] = useState<ManualNode | "new" | null>(null);
  const [importing, setImporting] = useState(false);
  const { run, isBusy } = useRowAction<string>({ refetch: q.refetch });
  async function renameGroup(from: string) {
    const to = await prompt({ title: `重命名分组「${from || "未分组"}」`, description: "留空表示解散分组，节点保留。", label: "新分组名", defaultValue: from, confirmText: "保存" });
    if (to === null) return;
    void run("rename", () => api("/admin/subscriptions/nodes/groups/rename", "POST", { from, to: to.trim() }), to.trim() ? "分组已重命名" : "分组已解散");
  }
  const groups = q.data ? Object.keys(q.data.groups).sort((a, b) => (a === "" ? 1 : b === "" ? -1 : a.localeCompare(b, "zh-CN"))) : [];
  return (
    <section className="stack">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span className="text-meta text-[var(--weir-ink-3)]">{q.data ? `共 ${q.data.items.length} 个手动节点` : "单独导入的节点链接，可加入任意机场订阅组"}</span>
        <div className="flex flex-wrap gap-2">
          <Button size="sm" variant="outline" onClick={() => setImporting(true)}><Upload />批量导入</Button>
          <Button size="sm" onClick={() => setEdit("new")}><Plus />添加节点</Button>
        </div>
      </div>
      {q.isPending || q.error ? (
        <State
          loading={q.isPending}
          error={q.error}
          onRetry={() => q.refetch()}
          skeleton={<SkeletonList rows={3} lines={2} className="stack" rowClassName="flex items-center justify-between gap-2" />}
        />
      ) : q.data.items.length === 0 ? (
        <State empty="还没有手动节点" detail="可粘贴单条节点链接、Base64 或 Clash 配置导入，与订阅源一起放进订阅组。" />
      ) : (
        groups.map((g) => (
          <InsetGroup
            key={g || "_"}
            title={<>{g || "未分组"} <span className="font-normal text-[var(--weir-ink-3)]">（{q.data.groups[g]}）</span></>}
            actions={g ? <Button size="xs" variant="outline" className="whitespace-nowrap" disabled={isBusy()} busy={isBusy("rename")} busyText="正在处理…" onClick={() => renameGroup(g)}>重命名 / 解散</Button> : undefined}
          >
            <InsetRows>
              {q.data.items.filter((n) => n.group === g).map((n) => (
                <InsetRow key={n.id} className="flex flex-wrap items-center justify-between gap-[var(--weir-space-2)]">
                  <span className="flex min-w-0 flex-1 items-center gap-[var(--weir-space-2)]">
                    <Badge variant="soft" tone="neutral" className="font-mono">{protocolOf(n.url)}</Badge>
                    <span className="min-w-0 truncate" title={nodeName(n)}>{nodeName(n)}</span>
                    {!n.enabled && <Badge variant="soft" tone="warn">停用</Badge>}
                  </span>
                  <ActionGroup wrap={false} className="shrink-0">
                    <Switch aria-label={"启用 " + (n.name || n.id)} checked={n.enabled} disabled={isBusy("toggle:" + n.id) || isBusy("del:" + n.id)} onCheckedChange={(v) => run("toggle:" + n.id, () => api("/admin/subscriptions/nodes/" + n.id, "PATCH", { enabled: v }), v ? "已启用" : "已停用")} />
                    <Button size="sm" variant="outline" onClick={() => setEdit(n)}>编辑</Button>
                    <Button size="icon-sm" variant="ghost" title={isBusy("del:" + n.id) ? "正在删除" : "删除"} aria-label={"删除 " + (n.name || n.id)} disabled={isBusy()} busy={isBusy("del:" + n.id)} onClick={async () => (await confirm({ title: "删除这个节点？", confirmText: "删除", tone: "danger" })) && run("del:" + n.id, () => api("/admin/subscriptions/nodes/" + n.id, "DELETE"), "已删除")}><Trash2 aria-hidden /></Button>
                  </ActionGroup>
                </InsetRow>
              ))}
            </InsetRows>
          </InsetGroup>
        ))
      )}
      {edit && <NodeForm value={edit} close={() => setEdit(null)} saved={() => { setEdit(null); toast("已保存", { tone: "ok" }); void q.refetch(); }} />}
      {importing && <ImportForm close={() => setImporting(false)} saved={(n) => { setImporting(false); toast(`已导入 ${n} 个节点`, { tone: "ok" }); void q.refetch(); }} />}
    </section>
  );
}

function NodeForm({ value, close, saved }: { value: ManualNode | "new"; close: () => void; saved: () => void }) {
  const n = value === "new" ? undefined : value;
  const [name, setName] = useState(n?.name ?? "");
  const [url, setUrl] = useState(n?.url ?? "");
  const [group, setGroup] = useState(n?.group ?? "");
  const [plus, setPlus] = useState(n?.plus_as_space ?? false);
  const save = useFormAction(
    () => {
      const body = { name: name.trim(), url: url.trim(), group: group.trim(), plus_as_space: plus };
      return n ? api("/admin/subscriptions/nodes/" + n.id, "PATCH", body) : api("/admin/subscriptions/nodes", "POST", body);
    },
    { fields: { invalid_node_url: "url", invalid_node_group: "group" }, onSuccess: saved },
  );
  useConsoleContext({ dialog: { title: n ? "编辑节点" : "添加节点" }, form: [field("name", "名称", name), field("url", "节点链接", url, true), field("group", "分组", group)] });
  return (
    <Dialog open onOpenChange={(o) => !o && !save.busy && close()}>
      <DialogContent size="md">
        <DialogTitle>{n ? "编辑节点" : "添加节点"}</DialogTitle>
        <DialogDescription>粘贴一条节点链接（vless://、trojan://、ss:// 等）；订阅地址请添加为订阅源。</DialogDescription>
        <Form busy={save.busy} errors={save.errors} onSubmit={() => void save.submit()}>
          <Field label="节点链接" name="url"><Textarea required rows={3} className="font-mono text-meta" value={url} onChange={(e) => setUrl(e.target.value)} /></Field>
          <FormGrid>
            <Field label="显示名称（可选）" hint="留空使用链接里的名称。"><Input value={name} onChange={(e) => setName(e.target.value)} /></Field>
            <Field label="分组（可选）" name="group"><Input value={group} onChange={(e) => setGroup(e.target.value)} /></Field>
          </FormGrid>
          <SwitchField label="名称中的 + 视为空格" checked={plus} onCheckedChange={setPlus} />
          <DialogFooter error={save.error}>
            <Button type="button" variant="outline" disabled={save.busy} onClick={close}>取消</Button>
            <Button type="submit" disabled={save.busy} busy={save.busy} busyText="正在保存…">保存</Button>
          </DialogFooter>
        </Form>
      </DialogContent>
    </Dialog>
  );
}

function ImportForm({ close, saved }: { close: () => void; saved: (n: number) => void }) {
  const [content, setContent] = useState("");
  const [group, setGroup] = useState("");
  const save = useFormAction(() => api("/admin/subscriptions/nodes/import", "POST", { content, group: group.trim() }) as Promise<{ imported: number }>, {
    fields: { invalid_inventory: "content", invalid_node_group: "group" },
    onSuccess: (r) => saved(r.imported),
  });
  useConsoleContext({ dialog: { title: "批量导入节点" }, form: [field("content", "节点内容", content, true), field("group", "分组", group)] });
  return (
    <Dialog open onOpenChange={(o) => !o && !save.busy && close()}>
      <DialogContent size="lg">
        <DialogTitle>批量导入节点</DialogTitle>
        <DialogDescription>支持多行节点链接、Base64 订阅内容、Clash YAML 与 sing-box JSON；一次最多 2000 个。</DialogDescription>
        <Form busy={save.busy} errors={save.errors} onSubmit={() => void save.submit()}>
          <Field label="内容" name="content" customError={content && !content.trim() ? "请输入内容" : ""}>
            <Textarea required rows={10} className="font-mono text-meta" value={content} onChange={(e) => setContent(e.target.value)} />
          </Field>
          <Field label="放入分组（可选）" name="group"><Input value={group} onChange={(e) => setGroup(e.target.value)} /></Field>
          <DialogFooter error={save.error}>
            <Button type="button" variant="outline" disabled={save.busy} onClick={close}>取消</Button>
            <Button type="submit" disabled={save.busy} busy={save.busy} busyText="正在导入…">导入</Button>
          </DialogFooter>
        </Form>
      </DialogContent>
    </Dialog>
  );
}
