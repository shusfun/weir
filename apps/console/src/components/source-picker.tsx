// 管理员可选任意订阅源（source_id，支持单个节点或正则筛选一组）；
// 用户自建只能选授权给他的单个机场节点（ref：source:<id> / manual:<id>，不再支持正则筛选）。
import { Link } from "react-router-dom";
import { useQuery } from "../lib/query";
import { Badge, CheckboxField, Field, Input, Notice, Segmented, Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@weir/ui";
import { api } from "../api";
import {
  applySourceSelection,
  findSelectedSource,
  isAdminSourcePath,
  isCatalogMode,
  matchSourceNodes,
  sourceOptionKey,
  type SourceChoice,
  type SourceOption,
} from "../lib/chain-source";
import { State } from "./feedback";

export type { SourceChoice };

const maxMembers = 50;

export function SourcePicker({ path, value, onChange }: { path: string; value: SourceChoice; onChange: (v: SourceChoice) => void }) {
  const q = useQuery({ queryKey: ["chain-sources", path], queryFn: async () => (await api(path)).items as SourceOption[] });
  if (q.isPending || q.error) return <State loading={q.isPending} error={q.error} onRetry={() => q.refetch()} />;
  const options = q.data ?? [];
  const catalogMode = isCatalogMode(options, path);
  if (options.length === 0) {
    return isAdminSourcePath(path) ? (
      <div className="stack">
        <State empty="还没有订阅源" detail="先添加订阅源并拉取一次，再回来选组里的节点作出口。" />
        <Link className="self-start text-body weir-hit relative text-[var(--weir-accent-text)] underline-offset-4 transition-opacity hover:underline active:opacity-60" to="/subscriptions?tab=sources" target="_blank">在新标签页打开「订阅源」</Link>
      </div>
    ) : <State empty="没有授权给这个用户的机场节点" detail="管理员在节点目录授权机场节点后，就能选作链式代理出口。" />;
  }
  const chosen = findSelectedSource(options, value);
  const select = (key: string) => {
    const o = options.find((x) => sourceOptionKey(x) === key);
    if (o) onChange(applySourceSelection(value, o));
  };
  if (catalogMode) {
    const selectedNode = chosen?.node_items[0];
    return (
      <>
        <Field label="机场节点" name="source_id" required>
          <Select required value={chosen ? sourceOptionKey(chosen) : ""} onValueChange={(v) => select(String(v))}>
            <SelectTrigger><SelectValue>{chosen?.name ?? "请选择"}</SelectValue></SelectTrigger>
            <SelectContent>{options.map((o) => <SelectItem key={sourceOptionKey(o)} value={sourceOptionKey(o)}>{o.name}</SelectItem>)}</SelectContent>
          </Select>
        </Field>
        {value.ref && !chosen && (
          <Notice tone="warn">当前已选的机场节点已不可用或授权已收回，请重新选择。</Notice>
        )}
        {selectedNode?.requires_confirmation && (
          <CheckboxField
            label={`确认「${chosen!.name}」跳过证书校验`}
            description="无法验证远端身份。只确认这条连接。"
            checked={(value.insecure_identities ?? []).includes(selectedNode.identity)}
            onCheckedChange={(checked) => onChange({
              ...value,
              insecure_identities: checked
                ? [...new Set([...(value.insecure_identities ?? []), selectedNode.identity])]
                : (value.insecure_identities ?? []).filter((id) => id !== selectedNode.identity),
            })}
          />
        )}
      </>
    );
  }
  const mode = value.mode ?? "filter";
  const hit = chosen ? matchSourceNodes(chosen.node_items, mode, value) : [];
  return (
    <>
      <Field label="订阅源" name="source_id" required>
        <Select required value={chosen ? sourceOptionKey(chosen) : ""} onValueChange={(v) => select(String(v))}>
          <SelectTrigger><SelectValue>{chosen?.name ?? "请选择"}</SelectValue></SelectTrigger>
          <SelectContent>{options.map((o) => <SelectItem key={sourceOptionKey(o)} value={sourceOptionKey(o)}>{o.name}（{o.nodes.length} 个节点）</SelectItem>)}</SelectContent>
        </Select>
      </Field>
      <Field label="选择方式">
        <Segmented aria-label="选择方式" value={mode} onValueChange={(m) => onChange({ ...value, mode: m, match: "", identity: "", insecure_identities: [] })} options={[["filter", "按名称筛选一组"], ["node", "单个节点"]] as const} />
      </Field>
      {mode === "node" ? (
        <Field label="节点" name="match" required>
          <Select required value={value.identity || (hit?.length === 1 ? hit[0].identity : "")} onValueChange={(v) => { const n = chosen?.node_items.find(n => n.identity === v); if (n) onChange({ ...value, mode, match: n.name, identity: n.identity, insecure_identities: [] }); }}>
            <SelectTrigger><SelectValue>{hit?.[0]?.name || value.match || "请选择"}</SelectValue></SelectTrigger>
            <SelectContent>{(chosen?.node_items ?? []).map(n => <SelectItem key={n.identity} value={n.identity}>{n.name}{chosen!.node_items.filter(other => other.name === n.name).length > 1 ? ` · ${n.identity.slice(0,7)}` : ""}</SelectItem>)}</SelectContent>
          </Select>
        </Field>
      ) : (
        <Field label="名称筛选（正则）" name="match" required hint="例如 ^HK 或 香港|HK" customError={hit === null ? "不是有效的正则" : hit.length > maxMembers ? `匹配到 ${hit.length} 个，一组最多 ${maxMembers} 个，请收紧条件` : ""}>
          <Input required value={value.match ?? ""} onChange={(e) => onChange({ ...value, mode, match: e.target.value, identity: "" })} />
        </Field>
      )}
      {chosen && hit && hit.length > 0 && hit.length <= maxMembers && (
        <Notice role="status">
          {mode === "filter" ? `这一组有 ${hit.length} 个节点，全部下发给 VPS，由内核按延迟自动选、出故障自动切换：` : "使用节点："}
          <span className="mt-1 flex flex-wrap gap-1">{hit.slice(0, 12).map(n => <Badge key={n.identity} variant="soft" tone="neutral">{n.name}</Badge>)}{hit.length > 12 && <small>等 {hit.length} 个</small>}</span>
        </Notice>
      )}
      {chosen && (value.match || value.identity) && hit && hit.length === 0 && <Notice tone="warn">选中的连接身份当前不可用。改名不会影响引用，其他同名节点不会替代它。</Notice>}
      {hit && hit.length <= maxMembers && hit.filter(n => n.requires_confirmation).map(n => <CheckboxField key={n.identity} label={`确认「${n.name}」跳过证书校验`} description="无法验证远端身份。只确认这条连接；未确认的分组成员不会参与出口。" checked={(value.insecure_identities ?? []).includes(n.identity)} onCheckedChange={checked => onChange({...value, insecure_identities: checked ? [...new Set([...(value.insecure_identities ?? []), n.identity])] : (value.insecure_identities ?? []).filter(id => id !== n.identity)})} />)}
    </>
  );
}
