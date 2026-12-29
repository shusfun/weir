import { useMemo, type RefObject } from "react";
import { Badge, CheckboxField, Field, InsetGroup, InsetRow, InsetRows } from "@weir/ui";
import type { ExitItem, ExitList, ProxyGroupView, ProxyLine } from "../lib/core";
import { exitKindName, exitTitle } from "../lib/exits";
import { State } from "./feedback";

interface ExitOption {
  id: number;
  label: string;
  description?: string;
}

function buildKindLabelMap(data?: ExitList): Map<string, string> {
  const map = new Map<string, string>();
  for (const kind of data?.kinds ?? []) {
    map.set(kind.kind, kind.label);
  }
  return map;
}

function exitDescription(item: ExitItem, title: string, kindLabels: Map<string, string>): string {
  const parts: string[] = [];
  const kindLabel = kindLabels.get(item.kind) ?? exitKindName[item.kind] ?? item.kind;
  if (kindLabel) parts.push(kindLabel);
  if (item.remark && item.remark !== title) parts.push(item.remark);
  if (!item.enabled) parts.push("已停用");
  else if (item.kind === "freedom") parts.push("直连出口");
  else if (item.owner_user_id != null) parts.push("非管理员出口");
  return parts.join(" · ");
}

function isSelectableAdminExit(item: ExitItem): boolean {
  return item.enabled && item.kind !== "freedom" && item.owner_user_id == null;
}

/**
 * 动态选择器组「绑定落地出口」勾选区（仅管理员可见）。
 * 展示全部已启用非直连管理员出口；已绑定但已停用或不在列表中的出口保留兜底展示，允许取消勾选移除。
 */
export function SelectorExitsField({
  selectedExitIds,
  onToggle,
  exitsData,
  loading,
  error,
  controlRef,
  onRetry,
}: {
  selectedExitIds: readonly number[];
  onToggle: (id: number, checked: boolean) => void;
  exitsData?: ExitList;
  loading: boolean;
  error?: unknown;
  controlRef: RefObject<HTMLDivElement | null>;
  onRetry?: () => void;
}) {
  const selectedSet = useMemo(() => new Set(selectedExitIds), [selectedExitIds]);

  const options = useMemo<ExitOption[]>(() => {
    const items = exitsData?.items ?? [];
    const kindLabels = buildKindLabelMap(exitsData);

    const included = new Set<number>();
    const rows: ExitOption[] = [];

    for (const item of items) {
      if (!isSelectableAdminExit(item) && !selectedSet.has(item.id)) continue;
      included.add(item.id);
      const title = exitTitle(item);
      rows.push({
        id: item.id,
        label: title,
        description: exitDescription(item, title, kindLabels) || undefined,
      });
    }

    for (const id of selectedExitIds) {
      if (included.has(id)) continue;
      rows.push({
        id,
        label: `出口 #${id}（不在列表中）`,
        description: "当前出口目录中已不存在，可取消勾选将其移除",
      });
    }

    rows.sort((a, b) => a.id - b.id);
    return rows;
  }, [exitsData, selectedExitIds, selectedSet]);

  return (
    <Field
      name="selector"
      label={`绑定落地出口（已选 ${selectedExitIds.length}）`}
      required
      hint="至少选择一个落地出口；成员由服务端按绑定出口与实时资格现算。"
    >
      <div ref={controlRef} className="stack-tight" tabIndex={-1}>
        {loading && !exitsData ? (
          <State loading />
        ) : error ? (
          <State error={error} onRetry={onRetry} />
        ) : options.length === 0 ? (
          <State empty="暂无可用的管理员出口" detail="请先在出口管理中添加并启用非直连出口。" />
        ) : (
          <InsetGroup>
            <InsetRows>
              {options.map((option) => (
                <InsetRow key={option.id} className="py-2">
                  <CheckboxField
                    label={option.label}
                    description={option.description}
                    checked={selectedSet.has(option.id)}
                    onCheckedChange={(checked) => onToggle(option.id, checked)}
                  />
                </InsetRow>
              ))}
            </InsetRows>
          </InsetGroup>
        )}
      </div>
    </Field>
  );
}

/**
 * 动态选择器组「动态纳管成员」只读清单：成员由服务端按授权与实时资格现算，不可手改。
 */
export function DynamicMembersField({
  members,
  lineByRef,
}: {
  members: ProxyGroupView["members"];
  lineByRef: Map<string, ProxyLine>;
}) {
  return (
    <Field name="members" label={`动态纳管成员（当前 ${members.length}）`}>
      <div className="stack-tight">
        <p className="m-0 text-meta text-[var(--weir-ink-3)]">成员由服务端按授权与实时资格现算，不能手动增删</p>
        {members.length > 0 ? (
          <InsetGroup>
            <InsetRows>
              {members.map((m) => {
                const line = m.line ?? lineByRef.get(m.ref);
                return (
                  <InsetRow
                    key={m.ref}
                    className="flex flex-wrap items-center justify-between gap-[var(--weir-gap-7)] py-2"
                  >
                    <span className="min-w-0 break-words text-body">{line?.name || "已删除的线路"}</span>
                    <Badge variant="soft" tone={m.available ? "ok" : "warn"}>
                      {m.available ? "可用" : (m.reason || "不可用")}
                    </Badge>
                  </InsetRow>
                );
              })}
            </InsetRows>
          </InsetGroup>
        ) : (
          <State empty="暂无合格入口成员" detail="节点授权并就绪后会自动纳入。" />
        )}
      </div>
    </Field>
  );
}
