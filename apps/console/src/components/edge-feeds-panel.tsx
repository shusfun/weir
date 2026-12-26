// CF 优选池的外部优选源同步管理与批量导入弹窗，仅使用 @weir/ui 原语与设计变量。
import { useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import {
  ActionButton,
  ActionGroup,
  Badge,
  Button,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogTitle,
  Field,
  Form,
  FormGrid,
  Input,
  InsetGroup,
  InsetRow,
  InsetRows,
  Notice,
  PageState,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  StatusLamp,
  SwitchField,
  SwitchGroup,
  Textarea,
  useConfirm,
  useToast,
  type ActionState,
} from "@weir/ui";
import { Pencil, Plus, RefreshCw, Trash2, Upload } from "lucide-react";
import { ApiError, api } from "../api";
import { State } from "./feedback";
import { useFormAction, useRowAction } from "../lib/action";
import { field, useConsoleContext } from "../lib/console-context";
import { useFormGuard } from "../lib/dirty";
import {
  EDGE_FEED_FORMAT_LABELS,
  candidateStateMeta,
  formatEdgeFeedStatus,
} from "../lib/edge-meta";
import {
  date,
  type EdgeFeedDTO,
  type EdgeFeedFormat,
} from "../lib/models";
import {
  formatEdgeCandidateAddr,
  maskSensitiveText,
} from "../lib/privacy";
import { ObjectLink } from "./object-link";
import { useQuery } from "../lib/query";

interface GateOption {
  id: number;
  name: string;
  role?: string;
  status?: string;
}

interface EdgeFeedSyncResponse {
  feed: EdgeFeedDTO;
  summary: {
    resolved_format: EdgeFeedFormat;
    total_records: number;
    valid_count: number;
    invalid_count: number;
    duplicate_count: number;
    added: number;
    updated: number;
    retired: number;
    skipped_last_active?: number;
  };
}

interface EdgeImportPreviewEntry {
  addr: string;
  port: number;
  label?: string;
  colo_hint?: string;
  exists: boolean;
  existing_state?: string;
}

interface EdgeImportDryRunResult {
  dry_run: true;
  resolved_format: EdgeFeedFormat;
  total_records: number;
  valid_count: number;
  invalid_count: number;
  duplicate_count: number;
  new_count: number;
  existing_count: number;
  entries: EdgeImportPreviewEntry[];
}

interface EdgeImportCommitResult {
  dry_run: false;
  resolved_format: EdgeFeedFormat;
  added: number;
  updated: number;
  invalid_count: number;
  duplicate_count: number;
}

export function EdgeFeedsTabPanel({
  poolId,
  poolName,
  masked,
  onPoolChanged,
}: {
  poolId: number;
  poolName: string;
  masked: boolean;
  onPoolChanged: () => void;
}) {
  const client = useQueryClient();
  const confirm = useConfirm();
  const { run, isBusy } = useRowAction<string>();
  const [editingFeed, setEditingFeed] = useState<EdgeFeedDTO | "new" | null>(null);
  const [syncStates, setSyncStates] = useState<Record<number, ActionState>>({});

  const feedsQuery = useQuery({
    queryKey: ["edge-feeds", poolId],
    queryFn: async () => {
      const res = (await api(`/admin/edge-pools/${poolId}/feeds`)) as { feeds?: EdgeFeedDTO[] | null };
      return res?.feeds ?? [];
    },
  });

  const refreshFeeds = async () => {
    await Promise.all([
      client.invalidateQueries({ queryKey: ["edge-feeds", poolId] }),
      client.invalidateQueries({ queryKey: ["edge-pools"] }),
      client.invalidateQueries({ queryKey: ["edge-pool-candidates", poolId] }),
    ]);
    onPoolChanged();
  };

  const handleSync = async (feed: EdgeFeedDTO) => {
    setSyncStates((prev) => ({ ...prev, [feed.id]: "busy" }));
    const ok = await run(
      `sync-${feed.id}`,
      () => api(`/admin/edge-pools/${poolId}/feeds/${feed.id}/sync`, "POST", {}) as Promise<EdgeFeedSyncResponse>,
      (raw) => {
        const r = raw as EdgeFeedSyncResponse;
        return `同步完成：新增 ${r.summary.added} · 更新 ${r.summary.updated}${r.summary.retired > 0 ? ` · 淘汰 ${r.summary.retired}` : ""}`;
      },
      { fail: `同步优选源「${feed.name}」失败` },
    );
    setSyncStates((prev) => ({ ...prev, [feed.id]: ok ? "ok" : "error" }));
    await refreshFeeds();
  };

  const handleToggleEnabled = async (feed: EdgeFeedDTO) => {
    const nextEnabled = !feed.enabled;
    await run(
      `toggle-${feed.id}`,
      () => api(`/admin/edge-pools/${poolId}/feeds/${feed.id}`, "PATCH", { enabled: nextEnabled }),
      nextEnabled ? `已启用优选源「${feed.name}」` : `已停用优选源「${feed.name}」`,
      { fail: `更新优选源「${feed.name}」状态失败` },
    );
    await refreshFeeds();
  };

  const handleDelete = async (feed: EdgeFeedDTO) => {
    const agreed = await confirm({
      title: `删除优选源「${feed.name}」？`,
      description: "将删除此自动同步配置并解除既有候选的源关联；已入池的候选地址会完整保留。",
      confirmText: "确认删除",
      tone: "danger",
    });
    if (!agreed) return;
    await run(
      `delete-${feed.id}`,
      () => api(`/admin/edge-pools/${poolId}/feeds/${feed.id}`, "DELETE"),
      `已删除优选源「${feed.name}」`,
      { fail: `删除优选源「${feed.name}」失败` },
    );
    await refreshFeeds();
  };

  if (feedsQuery.isPending || feedsQuery.error) {
    return <State loading={feedsQuery.isPending} error={feedsQuery.error} onRetry={() => void feedsQuery.refetch()} />;
  }

  const feeds = feedsQuery.data ?? [];

  return (
    <div className="stack">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <small className="text-[var(--weir-ink-3)]">
          自动定期从开源或自定义列表拉取公网 IP/域名到「{poolName}」；上游失败或返回空列表时完整保留现有候选。
        </small>
        {feeds.length > 0 && (
          <Button type="button" size="sm" variant="outline" onClick={() => setEditingFeed("new")}>
            <Plus />
            新增优选源
          </Button>
        )}
      </div>

      {feeds.length === 0 ? (
        <PageState
          kind="empty"
          size="sm"
          title="尚未配置自动优选源"
          detail="可添加纯文本（ip[:port]#地区）、CloudflareSpeedTest CSV 或 JSON 优选 IP 订阅源，按周期自动拉取到待验证或灰度池。"
          action={
            <Button type="button" size="sm" variant="outline" onClick={() => setEditingFeed("new")}>
              <Plus />
              新增优选源
            </Button>
          }
        />
      ) : (
        <InsetGroup>
          <InsetRows>
            {feeds.map((feed) => {
              const statusMeta = formatEdgeFeedStatus(feed.last_status);
              const stateLabel = candidateStateMeta[feed.target_state]?.label ?? "待验证";
              const countText =
                typeof feed.last_count === "number" && Number.isFinite(feed.last_count)
                  ? `${feed.last_count} 条`
                  : "未知";
              return (
                <InsetRow key={feed.id} className="flex flex-col gap-2 sm:flex-row sm:items-start sm:justify-between">
                  <div className="min-w-0 flex-1 stack-tight">
                    <div className="flex flex-wrap items-center gap-1.5">
                      <strong className="text-body text-[var(--weir-ink)]">{feed.name}</strong>
                      <Badge variant="status" tone={statusMeta.tone}>
                        <StatusLamp size="sm" tone={statusMeta.lamp} />
                        {statusMeta.label}
                      </Badge>
                      <Badge variant="soft" tone="neutral">
                        {EDGE_FEED_FORMAT_LABELS[feed.format] ?? "自动识别"}
                      </Badge>
                      <Badge variant="soft" tone={feed.target_state === "shadow" ? "info" : "neutral"}>
                        入池为{stateLabel}
                      </Badge>
                      {!feed.enabled && <Badge variant="soft" tone="warn">已停用</Badge>}
                    </div>
                    <small className="block break-all font-[family-name:var(--weir-mono)] text-fine text-[var(--weir-ink-2)]">
                      {maskSensitiveText(feed.url, masked)}
                    </small>
                    <small className="block text-fine text-[var(--weir-ink-3)] tabular-nums">
                      每 {feed.interval_minutes} 分钟 · 上限 {feed.max_candidates} 条 · 默认端口{" "}
                      {feed.default_port > 0 ? feed.default_port : "跟随节点"} · 出口{" "}
                      {feed.fetch_gate_id ? <ObjectLink to={{ type: "gate", id: feed.fetch_gate_id, name: `VPS #${feed.fetch_gate_id}` }} /> : "中心直连"} · 过期淘汰{" "}
                      {feed.auto_retire_stale ? `${feed.prune_after_hours} 小时` : "关闭"}
                    </small>
                    <small className="block text-fine text-[var(--weir-ink-3)] tabular-nums">
                      最近同步：{feed.last_sync_at ? date(feed.last_sync_at) : "未知"} · 最近提取：{countText}
                    </small>
                    {feed.last_error && (
                      <small className="block break-words text-fine text-[var(--weir-bad-ink)]">
                        最近异常：{maskSensitiveText(feed.last_error, masked)}
                      </small>
                    )}
                  </div>
                  <ActionGroup wrap={false} className="shrink-0">
                    <ActionButton
                      type="button"
                      size="xs"
                      variant="outline"
                      state={isBusy(`sync-${feed.id}`) ? "busy" : syncStates[feed.id] ?? "idle"}
                      busyText="同步中…"
                      disabled={isBusy()}
                      onClick={() => void handleSync(feed)}
                    >
                      <RefreshCw />
                      同步
                    </ActionButton>
                    <Button
                      type="button"
                      size="xs"
                      variant="outline"
                      disabled={isBusy()}
                      onClick={() => void handleToggleEnabled(feed)}
                    >
                      {feed.enabled ? "停用" : "启用"}
                    </Button>
                    <Button
                      type="button"
                      size="icon-sm"
                      variant="ghost"
                      disabled={isBusy()}
                      title="编辑优选源"
                      aria-label={`编辑优选源 ${feed.name}`}
                      onClick={() => setEditingFeed(feed)}
                    >
                      <Pencil />
                    </Button>
                    <Button
                      type="button"
                      size="icon-sm"
                      variant="ghost"
                      disabled={isBusy()}
                      title="删除优选源"
                      aria-label={`删除优选源 ${feed.name}`}
                      onClick={() => void handleDelete(feed)}
                    >
                      <Trash2 />
                    </Button>
                  </ActionGroup>
                </InsetRow>
              );
            })}
          </InsetRows>
        </InsetGroup>
      )}

      {editingFeed && (
        <EdgeFeedDialog
          poolId={poolId}
          poolName={poolName}
          initial={editingFeed === "new" ? null : editingFeed}
          close={() => setEditingFeed(null)}
          saved={() => void refreshFeeds()}
        />
      )}
    </div>
  );
}

function EdgeFeedDialog({
  poolId,
  poolName,
  initial,
  close,
  saved,
}: {
  poolId: number;
  poolName: string;
  initial: EdgeFeedDTO | null;
  close: () => void;
  saved: () => void;
}) {
  const [name, setName] = useState(initial?.name ?? "");
  const [url, setUrl] = useState(initial?.url ?? "");
  const [format, setFormat] = useState<EdgeFeedFormat>(initial?.format ?? "auto");
  const [enabled, setEnabled] = useState(initial?.enabled ?? true);
  const [intervalMinutes, setIntervalMinutes] = useState(String(initial?.interval_minutes ?? 60));
  const [maxCandidates, setMaxCandidates] = useState(String(initial?.max_candidates ?? 20));
  const [defaultPort, setDefaultPort] = useState(String(initial?.default_port ?? 0));
  const [targetState, setTargetState] = useState<"proposed" | "shadow">(initial?.target_state ?? "proposed");
  const [fetchGateId, setFetchGateId] = useState(String(initial?.fetch_gate_id ?? 0));
  const [autoRetireStale, setAutoRetireStale] = useState(initial?.auto_retire_stale ?? false);
  const [pruneAfterHours, setPruneAfterHours] = useState(String(initial?.prune_after_hours ?? 24));

  const gatesQuery = useQuery({
    queryKey: ["gates"],
    queryFn: async () => {
      const res = (await api("/admin/gates")) as { items?: GateOption[] | null };
      return res?.items ?? [];
    },
  });
  const activeGates = (gatesQuery.data ?? []).filter((g) => !g.status || g.status === "active");

  const save = useFormAction(
    async () => {
      const trimmedName = name.trim();
      const trimmedURL = url.trim();
      const intervalNum = Number(intervalMinutes);
      const maxNum = Number(maxCandidates);
      const portNum = defaultPort.trim() === "" ? 0 : Number(defaultPort);
      const pruneNum = Number(pruneAfterHours);
      const gateNum = Number(fetchGateId) || 0;
      const payload = {
        name: trimmedName,
        url: trimmedURL,
        format,
        enabled,
        interval_minutes: intervalNum,
        max_candidates: maxNum,
        default_port: portNum,
        target_state: targetState,
        fetch_gate_id: gateNum,
        auto_retire_stale: autoRetireStale,
        prune_after_hours: pruneNum,
      };
      if (initial) {
        return api(`/admin/edge-pools/${poolId}/feeds/${initial.id}`, "PATCH", payload);
      }
      return api(`/admin/edge-pools/${poolId}/feeds`, "POST", payload);
    },
    {
      ok: initial ? "优选源已保存" : "优选源已添加",
      fields: {
        invalid_edge_feed_name: "name",
        edge_feed_name_exists: "name",
        invalid_edge_feed_url: "url",
        invalid_edge_feed_format: "format",
        invalid_edge_feed_interval: "interval_minutes",
        invalid_edge_feed_limit: "max_candidates",
        invalid_edge_candidate_port: "default_port",
        invalid_fetch_gate_id: "fetch_gate_id",
        invalid_edge_feed_prune_hours: "prune_after_hours",
      },
      onSuccess: () => {
        guard.commit();
        saved();
        close();
      },
    },
  );

  const guard = useFormGuard(
    {
      name,
      url,
      format,
      enabled,
      intervalMinutes,
      maxCandidates,
      defaultPort,
      targetState,
      fetchGateId,
      autoRetireStale,
      pruneAfterHours,
    },
    close,
    save.busy,
  );

  useConsoleContext({
    dialog: { title: initial ? "编辑优选源" : "新增优选源" },
    object: { type: "edge_pool", id: poolId, name: poolName },
    form: [
      field("name", "名称", name),
      field("url", "订阅地址", url, true),
      field("format", "解析格式", format),
      field("interval_minutes", "同步间隔（分钟）", intervalMinutes),
      field("max_candidates", "单次提取上限", maxCandidates),
      field("default_port", "默认端口", defaultPort),
      field("target_state", "新候选初始状态", targetState),
      field("fetch_gate_id", "抓取出口", fetchGateId),
    ],
  });

  return (
    <Dialog open onOpenChange={(o) => !o && !save.busy && void guard.close()}>
      <DialogContent size="lg">
        <DialogTitle>{initial ? `编辑优选源 · ${initial.name}` : "新增优选源"}</DialogTitle>
        <DialogDescription>
          仅支持公网 http(s) 源，严格拦截私网、环回及元数据 IP；同步失败或返回空列表时保留既有候选。
        </DialogDescription>
        <Form busy={save.busy} errors={save.errors} onSubmit={() => void save.submit()}>
          <FormGrid>
            <Field label="名称" name="name" required>
              <Input
                required
                maxLength={100}
                placeholder="例如：CloudflareST CM 优选"
                value={name}
                onChange={(e) => setName(e.target.value)}
              />
            </Field>
            <Field label="解析格式" name="format">
              <Select value={format} onValueChange={(v) => setFormat((v || "auto") as EdgeFeedFormat)}>
                <SelectTrigger>
                  <SelectValue>{EDGE_FEED_FORMAT_LABELS[format] ?? "自动识别"}</SelectValue>
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="auto">自动识别（推荐）</SelectItem>
                  <SelectItem value="text">纯文本列表（ip[:port]#备注）</SelectItem>
                  <SelectItem value="cfst_csv">CloudflareSpeedTest CSV</SelectItem>
                  <SelectItem value="json">JSON 列表 / 运营商映射</SelectItem>
                </SelectContent>
              </Select>
            </Field>
          </FormGrid>

          <Field label="订阅地址（URL）" name="url" required hint="禁止在 URL 中内嵌账号密码或使用内网/环回地址。">
            <Input
              required
              placeholder="https://example.com/cf-ips.txt"
              value={url}
              onChange={(e) => setUrl(e.target.value)}
            />
          </Field>

          <FormGrid>
            <Field label="同步间隔（分钟）" name="interval_minutes" hint="5–10080 分钟。">
              <Input
                type="number"
                min={5}
                max={10080}
                value={intervalMinutes}
                onChange={(e) => setIntervalMinutes(e.target.value)}
              />
            </Field>
            <Field label="单次提取上限" name="max_candidates" hint="1–200 条，按原顺序/速度取前 K 条。">
              <Input
                type="number"
                min={1}
                max={200}
                value={maxCandidates}
                onChange={(e) => setMaxCandidates(e.target.value)}
              />
            </Field>
            <Field label="默认端口（可选）" name="default_port" hint="0 表示跟随节点原端口；填 443 需启用 Origin Rules。">
              <Input
                type="number"
                min={0}
                max={65535}
                value={defaultPort}
                onChange={(e) => setDefaultPort(e.target.value)}
              />
            </Field>
            <Field label="新候选初始状态" name="target_state">
              <Select value={targetState} onValueChange={(v) => setTargetState((v === "shadow" ? "shadow" : "proposed"))}>
                <SelectTrigger>
                  <SelectValue>{targetState === "shadow" ? "灰度（直接参与小比例探索）" : "待验证（推荐）"}</SelectValue>
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="proposed">待验证（推荐）</SelectItem>
                  <SelectItem value="shadow">灰度（直接参与小比例探索）</SelectItem>
                </SelectContent>
              </Select>
            </Field>
            <Field label="抓取出口" name="fetch_gate_id" hint="部分开源接口需经境外 VPS 抓取；失败时绝不静默切换路径。">
              <Select value={fetchGateId} onValueChange={(v) => setFetchGateId(String(v ?? "0"))}>
                <SelectTrigger>
                  <SelectValue>
                    {fetchGateId === "0"
                      ? "中心直接抓取（默认）"
                      : (() => {
                          const g = activeGates.find((item) => String(item.id) === fetchGateId);
                          return g ? `${g.name}（VPS #${g.id}）` : `VPS #${fetchGateId}`;
                        })()}
                  </SelectValue>
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="0">中心直接抓取（默认）</SelectItem>
                  {activeGates.map((g) => (
                    <SelectItem key={g.id} value={String(g.id)}>
                      {g.name}（VPS #{g.id}）
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </Field>
            <Field label="未见淘汰阈值（小时）" name="prune_after_hours" hint="1–720 小时；仅当开启「过期淘汰」时生效。">
              <Input
                type="number"
                min={1}
                max={720}
                disabled={!autoRetireStale}
                value={pruneAfterHours}
                onChange={(e) => setPruneAfterHours(e.target.value)}
              />
            </Field>
          </FormGrid>

          <SwitchGroup>
            <SwitchField
              label="启用定期自动同步"
              description="每 5 分钟巡检到期优选源并增量合并新地址。"
              placement="end"
              checked={enabled}
              onCheckedChange={setEnabled}
            />
            <SwitchField
              label="自动淘汰超时未见的本源候选"
              description="本源成功刷新时将超过阈值未再出现的候选设为退役；最后一条启用候选始终受保护。"
              placement="end"
              checked={autoRetireStale}
              onCheckedChange={setAutoRetireStale}
            />
          </SwitchGroup>

          <DialogFooter error={save.error}>
            <Button type="button" variant="outline" disabled={save.busy} onClick={() => void guard.close()}>
              取消
            </Button>
            <Button type="submit" busy={save.busy} busyText="正在保存…">
              {initial ? "保存设置" : "添加优选源"}
            </Button>
          </DialogFooter>
        </Form>
      </DialogContent>
    </Dialog>
  );
}

export function EdgeCandidateImportDialog({
  poolId,
  poolName,
  masked,
  close,
  imported,
}: {
  poolId: number;
  poolName: string;
  masked: boolean;
  close: () => void;
  imported: () => void;
}) {
  const toast = useToast();
  const [text, setText] = useState("");
  const [format, setFormat] = useState<EdgeFeedFormat>("auto");
  const [defaultPort, setDefaultPort] = useState("0");
  const [targetState, setTargetState] = useState<"proposed" | "shadow">("proposed");
  const [preview, setPreview] = useState<EdgeImportDryRunResult | null>(null);
  const { run, isBusy } = useRowAction<string>();

  const parsePortVal = () => {
    const t = defaultPort.trim();
    if (!t) return 0;
    const n = Number(t);
    return Number.isInteger(n) ? n : -1;
  };

  const resetPreview = () => setPreview(null);

  const handleDryRun = async () => {
    let previewResult: EdgeImportDryRunResult | null = null;
    const ok = await run(
      "dry-run",
      async () => {
        previewResult = (await api(`/admin/edge-pools/${poolId}/candidates/import`, "POST", {
          text,
          format,
          default_port: parsePortVal(),
          target_state: targetState,
          max_candidates: 200,
          dry_run: true,
        })) as EdgeImportDryRunResult;
        return previewResult;
      },
      undefined,
      { fail: "解析预览失败" },
    );
    if (ok && previewResult) {
      setPreview(previewResult);
    }
  };

  const commit = useFormAction(
    async () => {
      try {
        const res = (await api(`/admin/edge-pools/${poolId}/candidates/import`, "POST", {
          text,
          format,
          default_port: parsePortVal(),
          target_state: targetState,
          max_candidates: 200,
          dry_run: false,
        })) as EdgeImportCommitResult;
        return res;
      } catch (e) {
        // 候选已写入池内、仅后续下发失败时仍刷新底层列表，避免界面滞留旧数量。
        if (e instanceof ApiError && e.code === "edge_pool_sync_failed") {
          imported();
        }
        throw e;
      }
    },
    {
      fields: {
        invalid_edge_candidate_port: "default_port",
        invalid_edge_feed_format: "format",
      },
      onSuccess: (r) => {
        guard.commit();
        toast(`导入完成：新增 ${r.added} 条 · 更新 ${r.updated} 条`, {
          tone: "ok",
          description: `已同步写入优选池「${poolName}」。`,
        });
        imported();
        close();
      },
    },
  );

  const guard = useFormGuard(
    { text, format, defaultPort, targetState },
    close,
    commit.busy || isBusy(),
  );

  useConsoleContext({
    dialog: { title: "批量导入优选候选" },
    object: { type: "edge_pool", id: poolId, name: poolName },
    form: [
      field("text", "候选清单内容", text, true),
      field("format", "内容格式", format),
      field("default_port", "缺省端口", defaultPort),
      field("target_state", "新候选初始状态", targetState),
    ],
  });

  return (
    <Dialog open onOpenChange={(o) => !o && !commit.busy && !isBusy() && void guard.close()}>
      <DialogContent size="lg">
        <DialogTitle>批量导入优选候选 · {poolName}</DialogTitle>
        <DialogDescription>
          粘贴纯文本列表、CloudflareSpeedTest CSV 导出或 JSON 列表，自动去重并过滤内网/环回及无效端口。
        </DialogDescription>
        <Form busy={commit.busy || isBusy()} errors={commit.errors} onSubmit={() => void commit.submit()}>
          <Field
            label="候选清单内容"
            name="text"
            required
            hint="每行一条如 104.16.0.10:443#HKG，或直接粘贴 CFST result.csv / JSON。"
          >
            <Textarea
              mono
              rows={7}
              className="max-h-72"
              placeholder={"198.51.100.10:2053#HKG\n198.51.100.11:8443#SJC"}
              value={text}
              onChange={(e) => {
                setText(e.target.value);
                resetPreview();
              }}
            />
          </Field>

          <FormGrid>
            <Field label="内容格式" name="format">
              <Select
                value={format}
                onValueChange={(v) => {
                  setFormat((v || "auto") as EdgeFeedFormat);
                  resetPreview();
                }}
              >
                <SelectTrigger>
                  <SelectValue>{EDGE_FEED_FORMAT_LABELS[format] ?? "自动识别"}</SelectValue>
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="auto">自动识别（推荐）</SelectItem>
                  <SelectItem value="text">纯文本列表</SelectItem>
                  <SelectItem value="cfst_csv">CloudflareSpeedTest CSV</SelectItem>
                  <SelectItem value="json">JSON 列表</SelectItem>
                </SelectContent>
              </Select>
            </Field>
            <Field label="缺省端口（0=跟随节点）" name="default_port">
              <Input
                type="number"
                min={0}
                max={65535}
                value={defaultPort}
                onChange={(e) => {
                  setDefaultPort(e.target.value);
                  resetPreview();
                }}
              />
            </Field>
            <Field label="新候选初始状态" name="target_state">
              <Select value={targetState} onValueChange={(v) => setTargetState(v === "shadow" ? "shadow" : "proposed")}>
                <SelectTrigger>
                  <SelectValue>{targetState === "shadow" ? "灰度" : "待验证（推荐）"}</SelectValue>
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="proposed">待验证（推荐）</SelectItem>
                  <SelectItem value="shadow">灰度</SelectItem>
                </SelectContent>
              </Select>
            </Field>
          </FormGrid>

          <div className="flex flex-wrap items-center gap-2">
            <ActionButton
              type="button"
              size="sm"
              variant="outline"
              state={isBusy("dry-run") ? "busy" : preview ? "ok" : "idle"}
              busyText="正在解析…"
              disabled={!text.trim() || commit.busy}
              onClick={() => void handleDryRun()}
            >
              <Upload />
              预览解析结果
            </ActionButton>
            {preview && (
              <div className="flex flex-wrap items-center gap-1.5 tabular-nums">
                <Badge variant="soft" tone="info">
                  {EDGE_FEED_FORMAT_LABELS[preview.resolved_format] ?? preview.resolved_format}
                </Badge>
                <Badge variant="soft" tone="ok">新增 {preview.new_count}</Badge>
                {preview.existing_count > 0 && <Badge variant="soft" tone="neutral">已存在 {preview.existing_count}</Badge>}
                {preview.invalid_count > 0 && <Badge variant="soft" tone="warn">过滤无效 {preview.invalid_count}</Badge>}
                {preview.duplicate_count > 0 && <Badge variant="soft" tone="neutral">去重 {preview.duplicate_count}</Badge>}
              </div>
            )}
          </div>

          {preview && preview.entries.length === 0 && (
            <Notice tone="warn">未解析出有效公网候选，请检查内容格式与地址是否合法。</Notice>
          )}

          {preview && preview.entries.length > 0 && (
            <InsetGroup title={`解析预览（共 ${preview.entries.length} 条${preview.entries.length > 30 ? "，展示前 30 条" : ""}）`}>
              <InsetRows className="max-h-56 overflow-auto">
                {preview.entries.slice(0, 30).map((entry) => (
                  <InsetRow key={`${entry.addr}:${entry.port}`} className="flex items-center justify-between gap-2">
                    <div className="min-w-0 flex items-center gap-2">
                      <span className="font-[family-name:var(--weir-mono)] text-meta text-[var(--weir-ink)]">
                        {formatEdgeCandidateAddr(entry, masked)}
                      </span>
                      {entry.colo_hint && <Badge variant="tag">{entry.colo_hint}</Badge>}
                      {entry.label && entry.label !== entry.colo_hint && (
                        <small className="truncate text-[var(--weir-ink-3)]">{maskSensitiveText(entry.label, masked)}</small>
                      )}
                    </div>
                    {entry.exists ? (
                      <Badge variant="soft" tone="neutral">
                        已存在（{candidateStateMeta[(entry.existing_state ?? "") as keyof typeof candidateStateMeta]?.label ?? "未知"}）
                      </Badge>
                    ) : (
                      <Badge variant="soft" tone="ok">新增</Badge>
                    )}
                  </InsetRow>
                ))}
              </InsetRows>
            </InsetGroup>
          )}

          <DialogFooter error={commit.error}>
            <Button type="button" variant="outline" disabled={commit.busy || isBusy()} onClick={() => void guard.close()}>
              取消
            </Button>
            <Button type="submit" disabled={!text.trim() || commit.busy || isBusy()} busy={commit.busy} busyText="正在导入…">
              确认导入
            </Button>
          </DialogFooter>
        </Form>
      </DialogContent>
    </Dialog>
  );
}
