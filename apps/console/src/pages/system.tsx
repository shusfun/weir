// 系统设置：8 个分区真分页（?tab= 切换当前区，?setting= 打开弹窗）。开关在行上生效，要填的项打开同名弹窗；行尾只写需要关注的状态。
import { InsetGroup, PageHeader, useHorizontalOverflowFade } from "@weir/ui";
import { SettingDialog } from "../components/setting-dialog";
import { SecurityPage } from "./security";
import { useEffect, useRef, useState, type ReactNode } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { GitHubSourcesCard } from "../components/github-sources";
import { JudgeSettingsCard } from "../features/ai/judge-settings-card";
import { DshSettingsCard } from "../components/dsh";
import { APITokensCard, BackupCard, NotifyCard, SecurityCard, SMTPCard } from "../components/system-settings";
import { AlertRulesCard } from "../components/alert-rules";
import { CertManagerPanel } from "../components/cert-manager";
import { NodeCertCard } from "../components/node-certs";
import { UpdateCard } from "../components/self-update";
import { systemSections, systemSettingItems } from "../shell/navigation";
import { useConsoleContext } from "../lib/console-context";
import { LogoSettings } from "../components/logo-settings";
import { AIProfileCard } from "../components/ai-profile";
import { AIOptimizationCard } from "../components/ai-optimization";
import { AccountPolicyCard } from "../components/account-policy";
import { TurnstileSettings } from "../components/turnstile-settings";
import { RetentionSettings } from "../components/retention-settings";
import { ProtectionPolicyCard } from "../features/protection/policy";
import { AppearancePanel } from "../components/appearance-panel";
import { ClientCatalogEditor } from "../components/client-catalog";
import { AnnouncementEditor } from "../components/global-announcement";
import { CloudflareSettingsCard } from "../components/cloudflare-settings";
import { WorkerPolicy } from "../features/observability/system/worker-policy";
import { RestartWindowSettingsCard } from "../components/restart-window-settings";
import { AutoOptimizeSettingsCard } from "../components/auto-optimize-settings";
import { PublicLayersSettingsCard } from "../components/public-layers-settings";
import { useStringDialogParam } from "../components/object-link";
import { AccountRows, AIRows, DataRows, DomainRows, LoginRows, NotifyRows, SiteRows, UpdateRows } from "./system-rows";

const settingCards: Record<string, () => ReactNode> = {
  account: () => <SecurityPage embedded loginRequired={() => window.location.reload()} />,
  logo: () => <LogoSettings />,
  clients: () => <ClientCatalogEditor />,
  announcements: () => <AnnouncementEditor />,
  accounts: () => <AccountPolicyCard />,
  "login-policy": () => <SecurityCard />,
  turnstile: () => <TurnstileSettings />,
  cloudflare: () => <CloudflareSettingsCard />,
  certs: () => <NodeCertCard />,
  "certs-manage": () => <CertManagerPanel />,
  notify: () => <NotifyCard />,
  smtp: () => <SMTPCard />,
  "alert-rules": () => <AlertRulesCard />,
  update: () => <UpdateCard />,
  github: () => <GitHubSourcesCard />,
  dsh: () => <DshSettingsCard />,
  judge: () => <JudgeSettingsCard />,
  "ai-profile": () => <AIProfileCard />,
  "ai-optimization": () => <AIOptimizationCard />,
  protection: () => <ProtectionPolicyCard />,
  "auto-optimize": () => <AutoOptimizeSettingsCard />,
  "public-layers": () => <PublicLayersSettingsCard />,
  retention: () => <RetentionSettings />,
  backup: () => <BackupCard />,
  api: () => <APITokensCard />,
  "worker-policy": () => <WorkerPolicy defaultOpen />,
  "restart-window": () => <RestartWindowSettingsCard />,
};

// 与 apps/console/src/styles/layout.css 的桌面纵向侧栏断点对齐
const DESKTOP_SETTINGS_MEDIA = "(min-width: 960px)";

function readDesktopSettingsMatch(): boolean {
  if (typeof window === "undefined" || typeof window.matchMedia !== "function") return false;
  return window.matchMedia(DESKTOP_SETTINGS_MEDIA).matches;
}

function useDesktopSettingsLayout(): boolean {
  const [isDesktop, setIsDesktop] = useState(readDesktopSettingsMatch);
  useEffect(() => {
    if (typeof window === "undefined" || typeof window.matchMedia !== "function") return;
    const mq = window.matchMedia(DESKTOP_SETTINGS_MEDIA);
    const sync = () => setIsDesktop(mq.matches);
    sync();
    if (typeof mq.addEventListener === "function") {
      mq.addEventListener("change", sync);
      return () => mq.removeEventListener("change", sync);
    }
    mq.addListener?.(sync);
    return () => mq.removeListener?.(sync);
  }, []);
  return isDesktop;
}

export function SystemPage() {
  const [params] = useSearchParams();
  const settingDialog = useStringDialogParam("setting");
  const rawTab = params.get("tab") ?? "";
  const selected = systemSettingItems.find((entry) => entry.key === settingDialog.value);
  const renderSelected = selected ? settingCards[selected.key] : undefined;
  const activeSection =
    systemSections.find((section) => section.key === selected?.section) ??
    systemSections.find((section) => section.key === rawTab) ??
    systemSections[0];
  useConsoleContext({
    page: "系统设置",
    tab: selected ? `${activeSection.label} / ${selected.title}` : activeSection.label,
    dialog: selected ? { title: selected.title } : undefined,
  });
  const rows: Record<(typeof systemSections)[number]["key"], ReactNode> = {
    me: <AccountRows open={settingDialog.open} />,
    site: <SiteRows open={settingDialog.open} />,
    login: <LoginRows open={settingDialog.open} />,
    domain: <DomainRows open={settingDialog.open} />,
    notify: <NotifyRows open={settingDialog.open} />,
    update: <UpdateRows open={settingDialog.open} />,
    ai: <AIRows open={settingDialog.open} />,
    data: <DataRows open={settingDialog.open} />,
  };
  const isDesktop = useDesktopSettingsLayout();
  const navOrientation = isDesktop ? "vertical" : "horizontal";
  const navRef = useRef<HTMLElement>(null);
  const navFade = useHorizontalOverflowFade(navRef, navOrientation, activeSection.key);
  useEffect(() => {
    const nav = navRef.current;
    if (!nav || navOrientation !== "horizontal") return;
    if (nav.scrollWidth > nav.clientWidth) {
      const activeEl = nav.querySelector<HTMLAnchorElement>('[aria-current="page"]');
      if (activeEl) {
        const targetLeft = activeEl.offsetLeft - (nav.clientWidth - activeEl.offsetWidth) / 2;
        nav.scrollLeft = Math.max(0, Math.min(targetLeft, nav.scrollWidth - nav.clientWidth));
      }
    }
    navFade.refreshFade();
    const raf = requestAnimationFrame(navFade.refreshFade);
    return () => cancelAnimationFrame(raf);
  }, [activeSection.key, navOrientation, navFade.refreshFade]);
  return <div className="stack">
    <PageHeader size="data" title="系统设置" />
    <div className="settings-board">
      <nav
        ref={navRef}
        className="settings-index"
        data-orientation={navOrientation}
        aria-label="设置分区"
        data-overflow-left={navFade.fade.left ? "true" : undefined}
        data-overflow-right={navFade.fade.right ? "true" : undefined}
        style={navFade.maskImage ? { maskImage: navFade.maskImage, WebkitMaskImage: navFade.maskImage } : undefined}
      >
        {systemSections.map((section) => {
          const active = section.key === activeSection.key;
          return (
            <Link
              key={section.key}
              to={`/system?tab=${section.key}`}
              aria-current={active ? "page" : undefined}
            >
              {section.label}
            </Link>
          );
        })}
      </nav>
      <div className="stack">
        <section id={"settings-" + activeSection.key} key={activeSection.key} data-tour={"settings-" + activeSection.key}>
          <InsetGroup title={activeSection.label}>
            <div className="settings-group">{rows[activeSection.key]}</div>
          </InsetGroup>
        </section>
        {activeSection.key === "me" && (
          <section id="settings-appearance" data-tour="settings-appearance" aria-label="外观与动效">
            <AppearancePanel />
          </section>
        )}
      </div>
    </div>
    {selected && renderSelected && <SettingDialog key={selected.key} title={selected.title} description={selected.description} close={settingDialog.close}>{renderSelected()}</SettingDialog>}
  </div>;
}
