// 系统设置：8 个分区真分页（?tab= 切换当前区，?setting= 打开弹窗）。开关在行上生效，要填的项打开同名弹窗；行尾只写需要关注的状态。
import { Dialog, DialogContent, DialogDescription, DialogTitle, InsetGroup, PageHeader, useConfirm, useToast } from "@weir/ui";
import { DialogFooterActionsProvider, SaveStatusBar, useSaveFooterSlot, useSaveStatus } from "../components/save-status";
import { discardChangesConfirm, hasUnsavedChanges } from "../lib/dirty";
import { SecurityPage } from "./security";
import { useEffect, useRef, type ReactNode } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { GitHubSourcesCard } from "../components/github-sources";
import { LayaCard } from "../components/defense";
import { DshSettingsCard } from "../components/dsh";
import { APITokensCard, BackupCard, NotifyCard, SecurityCard, SettingsDialogProvider, SMTPCard } from "../components/system-settings";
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
  laya: () => <LayaCard />,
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
  const navRef = useRef<HTMLElement>(null);
  useEffect(() => {
    const nav = navRef.current;
    if (!nav || nav.scrollWidth <= nav.clientWidth) return;
    const activeEl = nav.querySelector<HTMLAnchorElement>('[aria-current="page"]');
    if (!activeEl) return;
    const targetLeft = activeEl.offsetLeft - (nav.clientWidth - activeEl.offsetWidth) / 2;
    nav.scrollLeft = Math.max(0, Math.min(targetLeft, nav.scrollWidth - nav.clientWidth));
  }, [activeSection.key]);
  return <div className="stack">
    <PageHeader size="data" title="系统设置" />
    <div className="settings-board">
      <nav ref={navRef} className="settings-index" aria-label="设置分区">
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

// 设置弹窗外壳：底部固定显示操作状态；操作进行中不关闭，有未保存输入时点遮罩不关、X/Esc/关闭先确认。
function SettingDialog({ title, description, close, children }: { title: string; description?: ReactNode; close: () => void; children: ReactNode }) {
  const save = useSaveStatus();
  const footerSlot = useSaveFooterSlot();
  const toast = useToast();
  const confirm = useConfirm();
  const attemptClose = async () => {
    if (save.busy) { toast("操作还没完成，完成后再关闭", { tone: "warn" }); return; }
    if (hasUnsavedChanges() && !(await confirm(discardChangesConfirm()))) {
      return;
    }
    close();
  };
  return <Dialog open onOpenChange={(open, details) => {
    if (open) return;
    if (save.busy) { toast("操作还没完成，完成后再关闭", { tone: "warn" }); return; }
    if (details?.reason === "outside-press" && hasUnsavedChanges()) return;
    void attemptClose();
  }}>
    <DialogContent size="xl"><DialogTitle>{title}</DialogTitle><DialogDescription>{description}</DialogDescription>
      <SettingsDialogProvider value={true}>
        <DialogFooterActionsProvider value={footerSlot.controller}>
          <div className="stack">{children}</div>
        </DialogFooterActionsProvider>
      </SettingsDialogProvider>
      <SaveStatusBar {...save} close={() => void attemptClose()} actions={footerSlot.actions} />
    </DialogContent>
  </Dialog>;
}
