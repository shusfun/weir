// 控制台外壳：左侧控制条（导航 + 左下角个人中心）、顶栏（标题 / 快速跳转 / 任务托盘 / 主题）、移动端侧边面板。
import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { NavLink, useLocation, useNavigate } from "react-router-dom";
import { IconTile, Button, Drawer, DrawerContent, GlobeBackground, ScrollArea, Kbd, Menu, MenuTrigger, MenuContent, MenuItem, MenuSeparator, MenuToggle, Tooltip, TooltipProvider } from "@weir/ui";
import { PanelLeftClose, PanelLeftOpen, LogOut, ShieldCheck, Link2, Search, ChevronsUpDown, MoreHorizontal, BookOpen, ArrowUpCircle, Eye, EyeOff, SunMoon } from "lucide-react";
import { BrandMark } from "./brand-mark";
import { useBrand, useDocumentTitle } from "../lib/brand";
import { PrivacyToggleButton, maskSensitiveText, usePrivacy } from "../lib/privacy";
import { ThemeControl, applyTheme, themeStorageKey, useThemeMode } from "../theme";
import { navigation, navGroups, currentNav, visibleFor } from "../shell/navigation";
import { CommandPalette } from "../shell/command-palette";
import { DshWindow } from "./dsh";
import { DraftConfirm, DraftReadFailure } from "./draft-confirm";
import { CenterOriginBanner } from "./center-origin";
import { WeakPasswordBanner } from "./weak-password-banner";
import { NoticesButton } from "./notices";
import { ConsoleEvents, JobWatcher } from "./job";
import { JobTray } from "./job-tray";
import { NavUsageWidget } from "./nav-usage-widget";
import { AiStatusCapsules, LiveStatusPill } from "./topbar-status";
import { RoleProvider } from "../lib/role";
import { UpdateWatcher, UpdateButton } from "./update-watcher";
import { FocusFromURL } from "./object-link";
import { useLinkMapSnapshot, type MapExit } from "../lib/linkmap";
import { GuideButton, GuideWelcome, useGuide } from "./guide";
import { AppearanceWatch } from "./appearance-panel";
import { readGlobe } from "../appearance";
import { GlobeBackgroundPauseProvider, useGlobeBackgroundPaused } from "../lib/globe-bg";

function ShellGlobeBackground({ nodes, links }: { nodes: Parameters<typeof GlobeBackground>[0]["nodes"]; links: Parameters<typeof GlobeBackground>[0]["links"] }) {
  const paused = useGlobeBackgroundPaused();
  if (paused) return null;
  return <GlobeBackground nodes={nodes} links={links} />;
}

const collapseKey = "weir-rail-collapsed";
function readCollapsed() {
  try {
    return localStorage.getItem(collapseKey) === "1";
  } catch {
    return false;
  }
}

// 左下角个人中心：头像 + 账户，点开为订阅链接 / 账户安全 / 退出
function AccountMenu({ admin, email, onLogout }: { admin: boolean; email: string; onLogout: () => void }) {
  const navigate = useNavigate();
  return (
    <Menu>
      <MenuTrigger
        render={
          <button type="button" className="weir-key weir-key-ghost rail-account" aria-label={"个人中心：" + email}>
            <IconTile size="sm" tone="neutral">{email.slice(0, 1).toUpperCase() || "?"}</IconTile>
            <span className="rail-account-text">
              <strong>{email}</strong>
              <small>{admin ? "管理员" : "个人账户"}</small>
            </span>
            <ChevronsUpDown />
          </button>
        }
      />
      <MenuContent side="top" align="start">
        <MenuItem onClick={() => navigate("/links")}><Link2 />{admin ? "订阅链接" : "我的订阅"}</MenuItem>
        <MenuItem onClick={() => navigate(admin ? "/system?tab=me&setting=account" : "/security")}><ShieldCheck />账户安全</MenuItem>
        <MenuSeparator />
        <MenuItem onClick={onLogout}><LogOut />退出登录</MenuItem>
      </MenuContent>
    </Menu>
  );
}

// 窄屏顶栏低优先级入口折叠菜单：保持 390 宽下标题完整显示，功能与桌面端一一对应。
function TopbarMoreMenu({ admin, onOpenPalette }: { admin: boolean; onOpenPalette: () => void }) {
  const guide = useGuide();
  const navigate = useNavigate();
  const { masked, toggle: togglePrivacy } = usePrivacy();
  const theme = useThemeMode();
  const cycleTheme = () => {
    const next = theme === "light" ? "dark" : theme === "dark" ? "system" : "light";
    try {
      localStorage.setItem(themeStorageKey, next);
    } catch {
      // 浏览器禁止存储时仅本次生效
    }
    applyTheme(next);
    void import("../appearance").then(({ pushAccountAppearance, readAppearance }) => pushAccountAppearance({ ...readAppearance(), theme: next }));
  };
  const themeText = theme === "light" ? "浅色" : theme === "dark" ? "深色" : "跟随系统";
  return (
    <Menu>
      <MenuTrigger
        render={
          <Button
            type="button"
            variant="ghost"
            size="icon-sm"
            className="topbar-more-trigger"
            aria-label="更多操作"
            title="更多操作"
          >
            <MoreHorizontal />
          </Button>
        }
      />
      <MenuContent align="end">
        <MenuItem onClick={onOpenPalette}><Search />搜索与跳转</MenuItem>
        {guide.current && (
          <MenuItem onClick={() => guide.start()}><BookOpen />{guide.updated ? "页面教程（有更新）" : "页面教程"}</MenuItem>
        )}
        {admin && (
          <MenuItem onClick={() => navigate("/system?setting=update")}><ArrowUpCircle />版本更新</MenuItem>
        )}
        <MenuSeparator />
        <MenuItem onClick={togglePrivacy}>{masked ? <Eye /> : <EyeOff />}{masked ? "显示敏感信息" : "隐藏敏感信息"}</MenuItem>
        <MenuItem onClick={cycleTheme}><SunMoon />切换主题（{themeText}）</MenuItem>
      </MenuContent>
    </Menu>
  );
}

export function Workspace({
  admin,
  email,
  userId,
  passwordWeak = false,
  passwordWeakReason = "",
  canIssueCodes = false,
  children,
  onLogout,
}: {
  admin: boolean;
  email: string;
  userId?: number;
  passwordWeak?: boolean;
  passwordWeakReason?: string;
  canIssueCodes?: boolean;
  children: ReactNode;
  onLogout: () => void;
}) {
  const location = useLocation();
  const [collapsed, setCollapsed] = useState(readCollapsed);
  const [drawer, setDrawer] = useState(false);
  const drawerTrigger = useRef<HTMLButtonElement>(null);
  const [palette, setPalette] = useState(false);
  const [globe, setGlobe] = useState(readGlobe);
  const brand = useBrand();
  const { masked } = usePrivacy();
  const current = currentNav(location.pathname, admin);
  useDocumentTitle(masked && current?.label ? maskSensitiveText(current.label, true) : current?.label);

  useEffect(() => {
    try {
      localStorage.setItem(collapseKey, collapsed ? "1" : "0");
    } catch {
      // 仅本次生效
    }
  }, [collapsed]);
  useEffect(() => setDrawer(false), [location.pathname]);
  useEffect(() => {
    const on = (e: Event) => {
      const globe = (e as CustomEvent<{ globe?: boolean }>).detail?.globe;
      setGlobe(typeof globe === "boolean" ? globe : readGlobe());
    };
    window.addEventListener("weir-appearance", on);
    return () => window.removeEventListener("weir-appearance", on);
  }, []);
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "k") {
        e.preventDefault();
        setPalette((v) => !v);
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);

  // 管理员的个人页面收进左下角个人中心；单个条目的收尾组（如系统 → 设置）不重复打印组头小字
  const nav = (compact: boolean) => {
    const visibleGroups = navGroups
      .map((group) => ({ group, items: navigation.filter((item) => item.group === group && visibleFor(item, admin, { canIssueCodes })) }))
      .filter((g) => g.items.length > 0);
    return visibleGroups.map(({ group, items }, idx) => (
      <div className="rail-group" key={group} data-headless={items.length === 1 || visibleGroups.length === 1 || undefined}>
        {items.length > 1 && visibleGroups.length > 1 && idx > 0 && <span className="rail-group-label weir-engraved">{group}</span>}
        {items.map(({ key, path, label, icon: Icon }) => {
          const link = (
            <NavLink key={key} to={path} className={({ isActive }) => "weir-key weir-key-ghost rail-item" + (isActive ? " active" : "")}>
              <Icon />
              <span className="rail-label">{label}</span>
            </NavLink>
          );
          return compact ? <Tooltip key={key} content={label}>{link}</Tooltip> : link;
        })}
      </div>
    ));
  };

  // 只在需要关系视图快照或背景地球数据的页面订阅（其余页面复用已有缓存或跳过请求）。
  const normPath = location.pathname.replace(/\/+$/, "") || "/";
  const needsLinkMapSnapshot =
    globe && (normPath === "/overview" || normPath === "/linkmap" || normPath === "/my/nodes" || normPath === "/links");
  const map = useLinkMapSnapshot(admin ? "admin" : "me", "live", { enabled: needsLinkMapSnapshot });
  const globeData = useMemo(() => {
    const exitKey = (e: MapExit) => (typeof e.exit_ref === "number" && e.exit_ref > 0 ? `er${e.exit_ref}` : `e${e.id}`);
    const gates = (map.data?.gates ?? []).flatMap((g) =>
      g.place?.known && g.place.lat != null && g.place.lon != null
        ? [{ id: `g${g.id}`, lat: g.place.lat, lon: g.place.lon, tone: !g.online ? "bad" as const : g.state === "failed" || g.state === "pending" ? "warn" as const : "ok" as const, label: maskSensitiveText(g.name || g.place.city || "", masked) }]
        : [],
    );
    // 多台 VPS 共用同一出口时按 exit_ref 去重；任一绑定探测失败即保留 warn 色调，避免掩盖异常。
    const exitNodesById = new Map<string, { id: string; lat: number; lon: number; tone: "warn" | "info"; label: string }>();
    const exitById = new Map<string, MapExit>();
    for (const e of map.data?.exits ?? []) {
      exitById.set(e.id, e);
      if (e.to_gate || e.kind === "direct" || e.kind === "block" || !e.place?.known || e.place.lat == null || e.place.lon == null) continue;
      const id = exitKey(e);
      const warn = e.probe?.ok === false;
      const existing = exitNodesById.get(id);
      if (existing) {
        if (warn) existing.tone = "warn";
      } else {
        exitNodesById.set(id, { id, lat: e.place.lat, lon: e.place.lon, tone: warn ? "warn" : "info", label: maskSensitiveText(e.label, masked) });
      }
    }
    const seen = new Set<string>();
    const links: { from: string; to: string; tone?: "warn" | "ok" | "info" }[] = [];
    const add = (from: string, to: string, warn = false) => {
      if (from === to) return;
      const key = `${from}>${to}`;
      if (seen.has(key)) return;
      seen.add(key);
      links.push({ from, to, tone: warn ? "warn" : undefined });
    };
    for (const e of map.data?.exits ?? []) {
      if (e.kind === "direct" || e.kind === "block") continue;
      if (e.to_gate) add(`g${e.from_gate}`, `g${e.to_gate}`, e.probe?.ok === false);
      else if (e.place?.known) add(`g${e.from_gate}`, exitKey(e), e.probe?.ok === false);
    }
    for (const p of map.data?.paths ?? []) {
      const exit = exitById.get(p.exit_id);
      if (!exit || exit.kind === "direct" || exit.kind === "block") continue;
      if (exit.to_gate) add(`g${p.gate_id}`, `g${exit.to_gate}`, exit.probe?.ok === false);
      else if (exit.place?.known) add(`g${p.gate_id}`, exitKey(exit), exit.probe?.ok === false);
    }
    return { nodes: [...gates, ...exitNodesById.values()], links };
  }, [map.data, masked]);
  const globeNodes = globeData.nodes;
  const globeLinks = globeData.links;
  return (
    <RoleProvider admin={admin}>
    <GlobeBackgroundPauseProvider>
    <TooltipProvider delay={300}>
      <div className="shell" data-collapsed={collapsed}>
        {globe && <ShellGlobeBackground nodes={globeNodes} links={globeLinks} />}
        <aside className="rail">
          <NavLink to={admin ? "/overview" : "/links"} className="rail-brand weir-press" aria-label={`${brand.name} 首页`}>
            <BrandMark className="rail-mark" />
            <strong className="min-w-0 truncate" title={brand.name}>{brand.name}</strong>
          </NavLink>
          <ScrollArea className="rail-nav" viewportClassName="rail-nav-viewport">
            <nav aria-label="主导航">{nav(collapsed)}</nav>
          </ScrollArea>
          <div className="rail-foot">
            {!admin && <NavUsageWidget collapsed={collapsed} />}
            {collapsed ? (
              <Tooltip content="展开导航">
                <Button className="rail-collapse" variant="ghost" size="icon-sm" title="展开导航" aria-label="展开导航" onClick={() => setCollapsed(false)}><PanelLeftOpen /></Button>
              </Tooltip>
            ) : (
              <Button className="rail-collapse justify-start" variant="ghost" size="sm" onClick={() => setCollapsed(true)}><PanelLeftClose /><span>收起导航</span></Button>
            )}
            <AccountMenu admin={admin} email={email} onLogout={onLogout} />
          </div>
        </aside>
        <div className="shell-body">
          <header className="topbar">
            <Button ref={drawerTrigger} className="hidden max-[900px]:inline-flex" variant="ghost" size="icon-sm" aria-label="打开导航" aria-expanded={drawer} onClick={() => setDrawer(true)}>
              <MenuToggle open={drawer} />
            </Button>
            {/* 窄屏才显示；页面标题（h1）在 PageHeader，窄屏下留给读屏，所以这里对读屏隐藏 */}
            <div className="topbar-title" aria-hidden="true">
              <span>{current?.label ?? brand.name}</span>
            </div>
            {/* 设计稿 .v-cmd：搜索框在左，状态与工具在右 */}
            <button type="button" className="command-trigger weir-key" onClick={() => setPalette(true)} aria-label="搜索、跳转或执行操作">
              <Search />
              <span>搜索、跳转或执行操作</span>
              <Kbd>Ctrl K</Kbd>
            </button>
            <div className="topbar-tools">
              {admin && <AiStatusCapsules />}
              {(needsLinkMapSnapshot || map.dataUpdatedAt > 0 || map.isError) && (
                <LiveStatusPill dataUpdatedAt={map.dataUpdatedAt} isError={map.isError} />
              )}
              {admin && <JobTray />}
              <span className="topbar-tool-secondary"><GuideButton /></span>
              {admin && <span className="topbar-tool-secondary"><UpdateButton /></span>}
              {admin && <NoticesButton />}
              <span className="topbar-tool-secondary"><PrivacyToggleButton /></span>
              <span className="topbar-tool-secondary"><ThemeControl /></span>
              <TopbarMoreMenu admin={admin} onOpenPalette={() => setPalette(true)} />
            </div>
          </header>
          {admin && <CenterOriginBanner />}
          <WeakPasswordBanner admin={admin} userId={userId} passwordWeak={passwordWeak} passwordWeakReason={passwordWeakReason} />
          {admin && <DraftReadFailure />}
          <GuideWelcome />
          {children}
        </div>
        <Drawer open={drawer} onOpenChange={setDrawer}>
          <DrawerContent
            title={brand.name}
            footer={
              <div className="stack w-full gap-[var(--weir-space-2)]">
                {!admin && <NavUsageWidget />}
                <AccountMenu admin={admin} email={email} onLogout={onLogout} />
              </div>
            }
          >
            <nav aria-label="移动导航">{nav(false)}</nav>
          </DrawerContent>
        </Drawer>
        <CommandPalette open={palette} onOpenChange={setPalette} admin={admin} canIssueCodes={canIssueCodes} />
        {admin && <DshWindow />}
        {admin && <DraftConfirm />}
        {admin && <JobWatcher />}
        {admin && <UpdateWatcher />}
        <AppearanceWatch />
        <ConsoleEvents />
        <FocusFromURL />
      </div>
    </TooltipProvider>
    </GlobeBackgroundPauseProvider>
    </RoleProvider>
  );
}
