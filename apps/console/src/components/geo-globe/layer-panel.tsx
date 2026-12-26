// 3D 地球公开图层面板：紧凑图标按钮并入 .geo-map-controls 一列。
// 桌面端（≥768px）使用 @weir/ui Popover（限高 + ScrollArea，z-index 40 低于弹窗 overlay z-50）；
// 窄屏（≤767.98px）使用 @weir/ui Drawer 底部抽屉。只展示真实状态、署名与许可链接，缺失不落 0。
import { useEffect, useState } from "react";
import {
  Badge,
  Button,
  Drawer,
  DrawerContent,
  DrawerTrigger,
  Notice,
  Popover,
  PopoverContent,
  PopoverDescription,
  PopoverHeader,
  PopoverTitle,
  PopoverTrigger,
  ScrollArea,
  Switch,
} from "@weir/ui";
import { ExternalLink, Layers } from "lucide-react";
import { date } from "../../lib/models";
import {
  GEO_GLOBE_LAYERS,
  formatPublicLayerStatusBadge,
  formatPublicLayerStatusText,
  resolvePublicLayerStatus,
  type GeoGlobeLayerId,
  type PublicLayerItem,
} from "./layers";

export interface GlobeLayerPanelProps {
  visible: Record<GeoGlobeLayerId, boolean>;
  onToggle: (id: GeoGlobeLayerId, enabled: boolean) => void;
  serverLayers: ReadonlyMap<GeoGlobeLayerId, PublicLayerItem>;
  masterEnabled: boolean | null;
  isDemo?: boolean;
  admin: boolean;
  listError?: string | null;
  disabled?: boolean;
}

function useIsMobileViewport() {
  const [mobile, setMobile] = useState(() =>
    typeof window !== "undefined" && typeof window.matchMedia === "function"
      ? window.matchMedia("(max-width: 767.98px)").matches
      : false,
  );
  useEffect(() => {
    if (typeof window === "undefined" || typeof window.matchMedia !== "function") return;
    const mq = window.matchMedia("(max-width: 767.98px)");
    const onChange = () => setMobile(mq.matches);
    onChange();
    mq.addEventListener("change", onChange);
    return () => mq.removeEventListener("change", onChange);
  }, []);
  return mobile;
}

function LayerPanelBody({
  visible,
  onToggle,
  serverLayers,
  masterEnabled,
  isDemo = false,
  admin,
  listError,
}: Omit<GlobeLayerPanelProps, "disabled">) {
  return (
    <div className="geo-layer-body">
      {masterEnabled === false && (
        <Notice tone="info">
          {isDemo
            ? "当前为本地演示场景，不请求公开数据图层；切回真实数据后可启用。"
            : "管理员已关闭公开数据图层，当前仅保留内置昼夜底图。"}
        </Notice>
      )}
      {masterEnabled !== false && listError && (
        <Notice tone="warn">{admin ? `读取公开图层状态失败：${listError}` : "数据源暂不可用"}</Notice>
      )}
      <div className="geo-layer-list" role="group" aria-label="公开数据图层开关">
        {GEO_GLOBE_LAYERS.map((def) => {
          const item = serverLayers.get(def.id);
          const status = resolvePublicLayerStatus(item, { masterEnabled, builtin: def.builtin });
          const badge = formatPublicLayerStatusBadge(status);
          const canToggle = def.builtin || (masterEnabled === true && (status === "ready" || status === "stale"));
          const checked = canToggle && Boolean(visible[def.id]);
          const statusText = isDemo && !def.builtin
            ? "演示场景不请求外部数据源"
            : formatPublicLayerStatusText(item, {
                admin,
                masterEnabled,
                builtin: def.builtin,
              });
          const attribution = item?.attribution || def.attribution;
          const license = item?.license || def.license;
          const licenseUrl = item?.license_url || def.licenseUrl;
          const updatedAt = item?.updated_at && !item.updated_at.startsWith("0001") ? date(item.updated_at) : null;
          const lowCoverage = item?.low_coverage_tests ?? [];

          return (
            <div
              key={def.id}
              className="geo-layer-row"
              data-unavailable={!canToggle || undefined}
            >
              <div className="geo-layer-meta">
                <div className="flex flex-wrap items-center gap-[var(--weir-gap-5)]">
                  <span className="geo-layer-name">{def.name}</span>
                  <Badge variant="status" tone={badge.tone}>
                    {badge.label}
                  </Badge>
                </div>
                <p className="geo-layer-desc">{def.description}</p>
                {!def.builtin && (
                  <p className="geo-layer-status">
                    {statusText}
                    {updatedAt ? ` · 更新于 ${updatedAt}` : ""}
                    {admin && item?.last_error && status !== "ready" ? `（${item.last_error}）` : ""}
                  </p>
                )}
                {lowCoverage.length > 0 && (
                  <p className="geo-layer-status">低覆盖测试：{lowCoverage.join("、")}</p>
                )}
                <p className="geo-layer-attr">
                  <span>{attribution}</span>
                  {" · "}
                  <a
                    href={licenseUrl}
                    target="_blank"
                    rel="noopener noreferrer"
                    className="geo-layer-license"
                  >
                    {license}
                    <ExternalLink className="size-3 shrink-0" aria-hidden />
                  </a>
                </p>
              </div>
              <Switch
                aria-label={`切换${def.name}`}
                checked={checked}
                disabled={!canToggle}
                onCheckedChange={(next) => {
                  if (!canToggle) return;
                  onToggle(def.id, Boolean(next));
                }}
              />
            </div>
          );
        })}
      </div>
    </div>
  );
}

export function GlobeLayerPanel({
  visible,
  onToggle,
  serverLayers,
  masterEnabled,
  isDemo = false,
  admin,
  listError,
  disabled = false,
}: GlobeLayerPanelProps) {
  const isMobile = useIsMobileViewport();
  const [open, setOpen] = useState(false);

  const activeCount = GEO_GLOBE_LAYERS.filter((def) => {
    if (def.builtin) return Boolean(visible[def.id]);
    const st = serverLayers.get(def.id)?.status;
    return masterEnabled === true && (st === "ready" || st === "stale") && Boolean(visible[def.id]);
  }).length;

  const triggerBtn = (
    <Button
      size="icon-sm"
      variant={open || activeCount > 1 ? "secondary" : "ghost"}
      className="geo-layer-icon-btn"
      disabled={disabled}
      aria-label={`公开数据图层（已开 ${activeCount} 层）`}
      aria-pressed={open}
      title={`公开数据图层（已开 ${activeCount} 层）`}
    >
      <Layers />
    </Button>
  );

  if (isMobile) {
    return (
      <Drawer open={open} onOpenChange={setOpen}>
        <DrawerTrigger render={triggerBtn} />
        <DrawerContent
          title="公开数据图层"
          description="叠加全球公开监测数据源（仅包含公开聚合字段，不含用户与节点信息）。"
        >
          <LayerPanelBody
            visible={visible}
            onToggle={onToggle}
            serverLayers={serverLayers}
            masterEnabled={masterEnabled}
            isDemo={isDemo}
            admin={admin}
            listError={listError}
          />
        </DrawerContent>
      </Drawer>
    );
  }

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger render={triggerBtn} />
      <PopoverContent
        align="end"
        side="left"
        sideOffset={9}
        positionerClassName="z-40"
        className="geo-layer-popover"
      >
        <PopoverHeader className="px-[var(--weir-gap-13)] pt-[var(--weir-gap-13)] pb-[var(--weir-gap-7)]">
          <PopoverTitle>公开数据图层</PopoverTitle>
          <PopoverDescription>
            {admin ? "由中心统一代取并缓存，仅含公开聚合信息。关闭可在系统设置 → 数据与运维调整。" : "由中心统一代取并缓存，仅含公开聚合信息。"}
          </PopoverDescription>
        </PopoverHeader>
        <ScrollArea className="geo-layer-scroll" viewportClassName="px-[var(--weir-gap-13)] pb-[var(--weir-gap-13)]">
          <LayerPanelBody
            visible={visible}
            onToggle={onToggle}
            serverLayers={serverLayers}
            masterEnabled={masterEnabled}
            isDemo={isDemo}
            admin={admin}
            listError={listError}
          />
        </ScrollArea>
      </PopoverContent>
    </Popover>
  );
}
