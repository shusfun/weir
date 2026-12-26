// 系统设置 · 数据与运维 · 公开数据图层弹窗。
// 支持：总开关、各层开关、拉取方式（中心直连 / 指定 VPS 代拉）、Radar Token（留空保留 / 显式清空）、手动刷新与状态展示。
import { useEffect, useState } from "react";
import {
  Badge,
  Button,
  CheckboxField,
  Field,
  Form,
  InsetGroup,
  InsetRow,
  Notice,
  PasswordInput,
  SectionHeader,
  Segmented,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  SwitchField,
  useToast,
} from "@weir/ui";
import { RefreshCw } from "lucide-react";
import { api, clause, formError } from "../api";
import type { Gate } from "../lib/core";
import { date } from "../lib/models";
import { useQuery } from "../lib/query";
import { State } from "./feedback";
import {
  GEO_GLOBE_LAYERS,
  REMOTE_LAYER_IDS,
  formatPublicLayerStatusBadge,
  formatPublicLayerStatusText,
  resolvePublicLayerStatus,
  type GeoGlobeLayerId,
  type PublicLayerItem,
  type RemotePublicLayerId,
} from "./geo-globe/layers";
import {
  usePublicLayersAdminSettings,
  usePublicLayersList,
  useRefreshPublicLayer,
  useSavePublicLayersSettings,
} from "./geo-globe/use-public-layers";

export function PublicLayersSettingsCard() {
  const toast = useToast();
  const settingsQ = usePublicLayersAdminSettings(true);
  const listQ = usePublicLayersList(true);
  const gatesQ = useQuery({
    queryKey: ["gates"],
    queryFn: async () => (await api("/admin/gates")).items as Gate[],
  });
  const saveMut = useSavePublicLayersSettings();
  const refreshMut = useRefreshPublicLayer();

  const [enabled, setEnabled] = useState(true);
  const [layers, setLayers] = useState<Record<RemotePublicLayerId, boolean>>({
    atlas: true,
    tor: true,
    ooni: true,
    radar: false,
  });
  const [fetchMode, setFetchMode] = useState<"direct" | "gate">("direct");
  const [fetchGateId, setFetchGateId] = useState<string>("");
  const [radarToken, setRadarToken] = useState("");
  const [clearRadarToken, setClearRadarToken] = useState(false);
  const [error, setError] = useState("");
  const [refreshingId, setRefreshingId] = useState<RemotePublicLayerId | null>(null);
  const [initialized, setInitialized] = useState(false);

  useEffect(() => {
    if (!settingsQ.data || initialized) return;
    setEnabled(settingsQ.data.enabled);
    setLayers({
      atlas: Boolean(settingsQ.data.layers.atlas),
      tor: Boolean(settingsQ.data.layers.tor),
      ooni: Boolean(settingsQ.data.layers.ooni),
      radar: Boolean(settingsQ.data.layers.radar),
    });
    setFetchMode(settingsQ.data.fetch_mode === "gate" ? "gate" : "direct");
    setFetchGateId(settingsQ.data.fetch_gate_id > 0 ? String(settingsQ.data.fetch_gate_id) : "");
    setInitialized(true);
  }, [settingsQ.data, initialized]);

  const busy = saveMut.isPending || refreshMut.isPending;

  if (settingsQ.isPending || settingsQ.error || !settingsQ.data) {
    return <State loading={settingsQ.isPending} error={settingsQ.error} onRetry={() => void settingsQ.refetch()} />;
  }

  const tokenSet = settingsQ.data.radar_token_set;
  const gateDeleted = settingsQ.data.fetch_gate_deleted;
  const gates = gatesQ.data ?? [];
  const serverLayers = new Map<GeoGlobeLayerId, PublicLayerItem>();
  for (const item of listQ.data?.layers ?? []) serverLayers.set(item.id, item);

  const hasEffectiveToken = (!clearRadarToken && tokenSet) || radarToken.trim().length > 0;
  const radarBlockedReason = !hasEffectiveToken
    ? "需先填写 Cloudflare Radar Token"
    : fetchMode === "gate"
      ? "Radar Token 不离开中心，不支持 VPS 代拉"
      : "";

  async function save() {
    setError("");
    if (fetchMode === "gate" && !fetchGateId) {
      setError("VPS 代拉模式必须选择一台代拉 VPS。");
      return;
    }
    if (clearRadarToken && radarToken.trim()) {
      setError("不能同时填写新 Radar Token 与勾选清空。");
      return;
    }
    if (layers.radar && !hasEffectiveToken) {
      setError("启用 Cloudflare Radar 图层前请先填写 Radar Token。");
      return;
    }
    if (layers.radar && fetchMode === "gate") {
      setError("Cloudflare Radar 不允许经 VPS 代拉，请先关闭 Radar 或切回中心直连。");
      return;
    }
    try {
      const saved = await saveMut.mutateAsync({
        enabled,
        layers,
        fetch_mode: fetchMode,
        fetch_gate_id: fetchMode === "gate" ? Number(fetchGateId) : 0,
        ...(clearRadarToken
          ? { clear_radar_token: true }
          : radarToken.trim()
            ? { radar_token: radarToken.trim() }
            : {}),
      });
      setRadarToken("");
      setClearRadarToken(false);
      setEnabled(saved.enabled);
      setLayers({
        atlas: Boolean(saved.layers.atlas),
        tor: Boolean(saved.layers.tor),
        ooni: Boolean(saved.layers.ooni),
        radar: Boolean(saved.layers.radar),
      });
      setFetchMode(saved.fetch_mode === "gate" ? "gate" : "direct");
      setFetchGateId(saved.fetch_gate_id > 0 ? String(saved.fetch_gate_id) : "");
      toast("公开数据图层设置已保存", { tone: "ok" });
    } catch (e) {
      setError(formError(e, {}).message);
    }
  }

  async function refreshLayer(id: RemotePublicLayerId) {
    setError("");
    setRefreshingId(id);
    try {
      await refreshMut.mutateAsync(id);
      toast(`已触发刷新 ${id.toUpperCase()}`, { tone: "ok" });
    } catch (e) {
      setError(formError(e, {}).message);
    } finally {
      setRefreshingId(null);
    }
  }

  const selectedGateName = gates.find((g) => String(g.id) === fetchGateId)?.name;

  return (
    <Form busy={busy} onSubmit={() => void save()}>
      <div className="stack">
        {gateDeleted && fetchMode === "gate" && (
          <Notice tone="warn">原指定的代拉 VPS 已被删除，请重新选择一台 VPS 或切回「中心直连」后保存。</Notice>
        )}
        {error && <Notice tone="bad">{error}</Notice>}

        <InsetGroup title="抓取策略">
          <div className="settings-group">
            <SwitchField
              placement="end"
              label="启用公开数据图层"
              description="关闭后停止一切后台外连，关系视图仅保留内置 NASA 昼夜底图"
              checked={enabled}
              disabled={busy}
              onCheckedChange={setEnabled}
            />
            <InsetRow className="flex flex-wrap items-center justify-between gap-[var(--weir-gap-9)]">
              <div className="min-w-0">
                <strong className="text-body font-medium text-[var(--weir-ink)]">拉取方式</strong>
                <small className="block text-fine text-[var(--weir-ink-3)]">
                  显式选择，直连失败不会静默切换；Radar 仅允许中心直连
                </small>
              </div>
              <Segmented
                size="sm"
                aria-label="拉取方式"
                value={fetchMode}
                disabled={busy}
                onValueChange={(v) => setFetchMode(v as "direct" | "gate")}
                options={[
                  ["direct", "中心直连"],
                  layers.radar
                    ? ["gate", "VPS 代拉", { disabled: true, title: "已启用 Cloudflare Radar，Token 不离开中心" }]
                    : ["gate", "VPS 代拉"],
                ]}
              />
            </InsetRow>
            {fetchMode === "gate" && (
              <InsetRow className="flex flex-wrap items-center justify-between gap-[var(--weir-gap-9)]">
                <div className="min-w-0">
                  <strong className="text-body font-medium text-[var(--weir-ink)]">代拉 VPS</strong>
                  <small className="block text-fine text-[var(--weir-ink-3)]">
                    仅使用公开聚合接口，不传用户或节点信息
                  </small>
                </div>
                <Select value={fetchGateId} onValueChange={(v) => setFetchGateId(String(v))}>
                  <SelectTrigger aria-label="选择代拉 VPS" className="w-[201px]">
                    <SelectValue>{selectedGateName ?? (gatesQ.isPending ? "读取中…" : "选择在线 VPS")}</SelectValue>
                  </SelectTrigger>
                  <SelectContent>
                    {gates.map((g) => (
                      <SelectItem key={g.id} value={String(g.id)}>
                        {g.name}{g.online ? "" : "（离线）"}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </InsetRow>
            )}
          </div>
        </InsetGroup>

        <SectionHeader flush title="各图层开关与当前状态" description="首次部署会按启用项外连 RIPE Atlas、Tor Onionoo 与 OONI；Radar 需自填 Token" />
        <InsetGroup>
          <div className="settings-group">
            {REMOTE_LAYER_IDS.map((id) => {
              const def = GEO_GLOBE_LAYERS.find((l) => l.id === id)!;
              const item = serverLayers.get(id);
              const badge = formatPublicLayerStatusBadge(resolvePublicLayerStatus(item, { masterEnabled: enabled }));
              const statusText = formatPublicLayerStatusText(item, { admin: true, masterEnabled: enabled });
              const updatedAt = item?.updated_at && !item.updated_at.startsWith("0001") ? date(item.updated_at) : "未知";
              const isRadar = id === "radar";
              const toggleDisabled = busy || !enabled || (isRadar && !layers.radar && Boolean(radarBlockedReason));
              return (
                <div key={id} className="stack gap-[var(--weir-gap-5)] px-[var(--weir-gap-13)] py-[var(--weir-gap-9)]">
                  <div className="flex flex-wrap items-start justify-between gap-[var(--weir-gap-9)]">
                    <div className="min-w-0 flex-1">
                      <SwitchField
                        placement="end"
                        label={
                          <span className="inline-flex flex-wrap items-center gap-[var(--weir-gap-7)]">
                            <span>{def.name}</span>
                            <Badge variant="status" tone={badge.tone}>{badge.label}</Badge>
                          </span>
                        }
                        description={`${def.description} · 许可：${def.license}${isRadar && radarBlockedReason ? ` · ${radarBlockedReason}` : ""}`}
                        checked={layers[id]}
                        disabled={toggleDisabled}
                        onCheckedChange={(on) => setLayers((cur) => ({ ...cur, [id]: on }))}
                      />
                    </div>
                  </div>
                  <div className="flex flex-wrap items-center justify-between gap-[var(--weir-gap-7)] text-fine text-[var(--weir-ink-3)]">
                    <span className="min-w-0">
                      {statusText} · 上次更新：{updatedAt}
                      {item?.last_error ? ` · ${item.last_error}` : ""}
                    </span>
                    <Button
                      type="button"
                      size="xs"
                      variant="outline"
                      disabled={busy || !enabled || !settingsQ.data.enabled || !settingsQ.data.layers[id]}
                      busy={refreshingId === id}
                      busyText="刷新中"
                      onClick={() => void refreshLayer(id)}
                    >
                      <RefreshCw className="size-[var(--weir-icon-sm)]" aria-hidden />
                      立即刷新
                    </Button>
                  </div>
                </div>
              );
            })}
          </div>
        </InsetGroup>

        <InsetGroup title="Cloudflare Radar Token">
          <div className="stack gap-[var(--weir-gap-9)] p-[var(--weir-gap-13)]">
            <Field
              label={tokenSet ? "Radar API Token（已保存，留空保留原值）" : "Radar API Token"}
              hint="单独加密保存，不与 Cloudflare DNS 托管 Token 混用；永不发往 VPS"
            >
              <PasswordInput
                value={radarToken}
                disabled={busy || clearRadarToken}
                autoComplete="new-password"
                onChange={(e) => setRadarToken(e.target.value)}
                placeholder={tokenSet ? "留空保持现有 Token" : "填入只读 Radar 权限的 API Token"}
              />
            </Field>
            {tokenSet && (
              <CheckboxField
                label="清空已保存的 Radar Token"
                description={layers.radar ? "需先关闭 Cloudflare Radar 图层后再清空" : "保存后将移除已保存的 Token"}
                checked={clearRadarToken}
                disabled={busy || layers.radar}
                onCheckedChange={(checked) => {
                  const next = Boolean(checked);
                  setClearRadarToken(next);
                  if (next) setRadarToken("");
                }}
              />
            )}
          </div>
        </InsetGroup>

        {listQ.error && (
          <Notice tone="warn">读取图层运行状态失败：{clause(listQ.error)}</Notice>
        )}

        <div className="flex justify-end gap-[var(--weir-gap-7)]">
          <Button type="submit" busy={saveMut.isPending} busyText="正在保存">
            保存设置
          </Button>
        </div>
      </div>
    </Form>
  );
}
