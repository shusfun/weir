import { useCallback, useRef } from "react";
import {
  Badge, Collapsible, CopyButton, Notice, PageState, ScrollArea, Segmented,
  Select, SelectContent, SelectGroup, SelectItem, SelectLabel, SelectSeparator, SelectTrigger, SelectValue,
  useHorizontalOverflowFade,
} from "@weir/ui";
import { api, ApiError } from "../api";
import type { ProxyView, UserItem } from "../lib/core";
import { SUBSCRIPTION_TARGETS } from "../lib/distribution-view";
import { buildNodeRefNameMap, compatibilityWarningReports, groupCompatibilityWarnings, groupExcludedNodes, type CompatibilityReport } from "../lib/public-pages";
import { useQuery } from "../lib/query";
import { proxyModeBadgeTone, proxyModeLabel } from "../lib/scenario";
import { State } from "./feedback";

export function PreviewFormatBar({ value, onChange }: { value: string; onChange: (value: string) => void }) {
  const fmtScrollRef = useRef<HTMLElement | null>(null);
  const bindHost = useCallback((el: HTMLDivElement | null) => {
    fmtScrollRef.current = el?.querySelector<HTMLElement>(".weir-segmented") ?? null;
  }, []);
  const { maskImage: fmtMask } = useHorizontalOverflowFade(fmtScrollRef, "horizontal", value);
  return (
    <div ref={bindHost} className="min-w-0 max-w-full" style={fmtMask ? { maskImage: fmtMask, WebkitMaskImage: fmtMask } : undefined}>
      <Segmented
        size="sm"
        overflow="scroll"
        aria-label="预览格式"
        value={value}
        onValueChange={onChange}
        options={SUBSCRIPTION_TARGETS}
      />
    </div>
  );
}

export function SubscriptionPreview({
  view,
  fmt,
  onFmtChange,
  showFormatBar,
}: {
  view: ProxyView;
  fmt: string;
  onFmtChange: (value: string) => void;
  showFormatBar: boolean;
}) {
  const preview = useQuery({
    queryKey: ["proxy-preview", view, fmt],
    queryFn: () => api(`/proxy/preview?user=${view.user_id}&target=${fmt}`) as Promise<{ body: string; link_name: string; compatibility?: CompatibilityReport[] }>,
  });
  const previewViewportRef = useRef<HTMLDivElement>(null);
  const { fade: hFade, maskImage: previewMask } = useHorizontalOverflowFade(
    previewViewportRef,
    "horizontal",
    preview.data?.body,
  );
  const hasHorizontalOverflow = hFade.left || hFade.right;
  const noNodes = preview.error instanceof ApiError && preview.error.code === "subscription_no_nodes";
  const compatWarnings = compatibilityWarningReports(preview.data?.compatibility, fmt);
  const targetReport = preview.data?.compatibility?.find((r) => r.target === fmt);
  const nodeNames = buildNodeRefNameMap(view.lines, view.ranking);
  const excludedGroups = groupExcludedNodes(targetReport?.excluded_nodes, { nodeNames });
  return (
    <div>
      <div className="mb-[var(--weir-gap-9)] flex scroll-mt-[calc(var(--weir-gap-41)*2)] flex-col gap-[var(--weir-space-2)]">
        <div className="flex flex-wrap items-center justify-between gap-[var(--weir-space-2)]">
          <div className="flex flex-wrap items-baseline gap-[var(--weir-space-2)]">
            <b className="whitespace-nowrap">订阅预览</b>
            {preview.data && <small className="text-[var(--weir-ink-3)]">{preview.data.link_name || "默认"} · 不计拉取统计</small>}
          </div>
          {preview.data?.body && (
            <CopyButton size="sm" variant="outline" value={preview.data.body}>
              复制
            </CopyButton>
          )}
        </div>
        {showFormatBar && <PreviewFormatBar value={fmt} onChange={onFmtChange} />}
      </div>
      {noNodes ? (
        <PageState
          kind="empty"
          size="sm"
          title="暂无可预览的节点"
          detail="当前订阅里没有可用的代理节点。分配或启用节点后，这里会自动生成配置预览。"
        />
      ) : preview.isPending || preview.error ? (
        <State loading={preview.isPending} error={preview.error} onRetry={() => preview.refetch()} />
      ) : (
        <div className="stack">
          {(compatWarnings.length > 0 || excludedGroups.length > 0) && (
            <div className="grid gap-3">
              {excludedGroups.length > 0 && (
                <Notice tone="warn" role="status">
                  <div className="stack-tight">
                    <div className="flex flex-wrap items-center gap-2">
                      <Badge variant="soft" tone="warn">{fmt}</Badge>
                      <span className="text-body font-medium tabular-nums">遗漏节点（{targetReport?.excluded_nodes?.length ?? 0}）</span>
                    </div>
                    <ul className="grid gap-1.5 text-body">
                      {excludedGroups.map((item) => (
                        <li key={item.key} className="grid gap-1">
                          <span>{item.text}</span>
                          {item.hiddenCount > 0 && (
                            <Collapsible variant="inline" title={`展开全部 ${item.nodeCount} 个节点`}>
                              <p className="m-0 text-meta">{item.nodeNames.join("、")}</p>
                            </Collapsible>
                          )}
                        </li>
                      ))}
                    </ul>
                  </div>
                </Notice>
              )}
              {compatWarnings.map((report) => {
                const groupedWarnings = groupCompatibilityWarnings(report.warnings, { nodeNames });
                return (
                  <Notice key={report.target} tone="warn" role="status">
                    <div className="stack-tight">
                      <div className="flex flex-wrap items-center gap-2">
                        <Badge variant="soft" tone="warn">{report.target}</Badge>
                        <span className="text-body font-medium tabular-nums">兼容提示（{groupedWarnings.length}）</span>
                      </div>
                      <ul className="grid gap-1.5 text-body">
                        {groupedWarnings.map((item) => (
                          <li key={item.key} className="grid gap-1">
                            <span>{item.text}</span>
                            {item.hiddenCount > 0 && (
                              <Collapsible variant="inline" title={`展开全部 ${item.nodeCount} 个节点`}>
                                <p className="m-0 text-meta">{item.nodeNames.join("、")}</p>
                              </Collapsible>
                            )}
                          </li>
                        ))}
                      </ul>
                    </div>
                  </Notice>
                );
              })}
            </div>
          )}
          <div className="min-w-0 space-y-1">
            <ScrollArea
              orientation="both"
              className="weir-paper bg-none max-h-[421px]"
              viewportRef={previewViewportRef}
              viewportClassName="overflow-x-auto"
              viewportProps={{
                tabIndex: 0,
                role: "region",
                "aria-label": "代理配置预览",
                style: previewMask ? { maskImage: previewMask, WebkitMaskImage: previewMask } : undefined,
              }}
              contentClassName="min-w-max px-[var(--weir-gap-21)] py-[var(--weir-gap-17)]"
            >
              <pre className="m-0 whitespace-pre font-[inherit] text-[inherit] leading-[inherit] text-[inherit]">
                {preview.data.body}
              </pre>
            </ScrollArea>
            {hasHorizontalOverflow && (
              <p
                data-slot="preview-scroll-hint"
                className="m-0 text-right text-fine text-[var(--weir-ink-3)]"
              >
                长行可横向滚动查看
              </p>
            )}
          </div>
        </div>
      )}
    </div>
  );
}

export function UserPick({
  value,
  users,
  globalLabel,
  onChange,
}: {
  value: number | null;
  users?: UserItem[];
  globalLabel: string;
  onChange: (id: number | null) => void;
}) {
  const nonAdmins = (users ?? []).filter((u) => u.role !== "admin");
  const current = value ? nonAdmins.find((u) => u.id === value) : undefined;
  const triggerText = value
    ? current
      ? `${current.name || current.email}（${proxyModeLabel(current.proxy_mode)}）`
      : `用户 #${value}`
    : globalLabel;
  return (
    <Select value={value ? String(value) : "self"} onValueChange={(v) => onChange(v === "self" ? null : Number(v))}>
      <SelectTrigger aria-label="切换全局共享或单用户特调" className="min-w-48 max-w-full">
        <SelectValue>{triggerText}</SelectValue>
      </SelectTrigger>
      <SelectContent>
        <SelectGroup className="p-1">
          <SelectLabel>全局共享</SelectLabel>
          <SelectItem value="self">{globalLabel}</SelectItem>
        </SelectGroup>
        {nonAdmins.length > 0 && (
          <>
            <SelectSeparator />
            <SelectGroup className="p-1">
              <SelectLabel>单独特调</SelectLabel>
              {nonAdmins.map((u) => (
                <SelectItem key={u.id} value={String(u.id)}>
                  <span className="inline-flex min-w-0 items-center gap-[var(--weir-gap-7)]">
                    <span className="truncate">{u.name || u.email}</span>
                    <Badge variant="soft" tone={proxyModeBadgeTone(u.proxy_mode)}>
                      {proxyModeLabel(u.proxy_mode)}
                    </Badge>
                  </span>
                </SelectItem>
              ))}
            </SelectGroup>
          </>
        )}
      </SelectContent>
    </Select>
  );
}
