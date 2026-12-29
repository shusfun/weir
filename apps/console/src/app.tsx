// 应用入口：启动检测 → 初始化 / 登录 / 控制台。路由按功能分区。
import { Component, Suspense, useEffect, useState, type ComponentType, type ReactNode } from "react";
import { Link, Navigate, Route, Routes, useLocation, useNavigate } from "react-router-dom";
import { useQueryClient } from "@tanstack/react-query";
import { Button, OrbitNotFound, PageState, useToast } from "@weir/ui";
import { Workspace } from "./components/workspace";
import { GlobalAnnouncement } from "./components/global-announcement";
import { lazyPage, PageSwitch, preloadWhenIdle, SlowHint, type Loader } from "./shell/page-switch";
import { api, ApiError, resetUnauthorizedGuard, setUnauthorizedHandler } from "./api";
import { syncAccountAppearance } from "./appearance";
import { useDocumentTitle } from "./lib/brand";
import { resetConsoleContext } from "./lib/console-context";
import { PrivacyProvider } from "./lib/privacy";
import { resetQueryFailures } from "./lib/query";
import "./style.css";
import { GuideProvider, GuideButton, GuideIdentitySync } from "./components/guide";
import { GateDeleteHost, closeGateDelete } from "./components/gate-delete";
import { resetDraftSnooze } from "./components/draft-confirm";

// 升级后旧标签页里的入口脚本还指向已删除的分块，按需加载会 404：整页重新加载一次换到新版本；
// 30 秒内已重新加载过仍失败就交给 LoadBoundary 显示错误，避免反复刷新
const CHUNK_RELOAD_KEY = "weir-chunk-reload-at";
const CHUNK_RELOAD_WINDOW_MS = 30_000;
class ChunkLoadError extends Error {}
function reloadForNewBuild(error: unknown): Promise<never> {
  try {
    const now = Date.now();
    const last = Number(window.sessionStorage.getItem(CHUNK_RELOAD_KEY) || 0);
    if (!last || now - last > CHUNK_RELOAD_WINDOW_MS) {
      window.sessionStorage.setItem(CHUNK_RELOAD_KEY, String(now));
      window.location.reload();
      return new Promise<never>(() => {});
    }
  } catch {
    // sessionStorage 不可用时直接展示错误边界，避免死循环刷新
  }
  return Promise.reject(new ChunkLoadError(error instanceof Error ? error.message : String(error)));
}

// 按需加载页面并保留组件自身的 props 类型；登录后空闲时预加载（见 shell/page-switch.tsx）
const page = <M extends Record<K, ComponentType<any>>, K extends keyof M>(load: () => Promise<M>, name: K) =>
  lazyPage(load, name, reloadForNewBuild);

// 分块加载失败或页面渲染出错时显示可重试的错误与真实原因，而不是整页空白
class LoadBoundary extends Component<{ children: ReactNode }, { error: Error | null }> {
  state: { error: Error | null } = { error: null };
  static getDerivedStateFromError(error: unknown) {
    return { error: error instanceof Error ? error : new Error(String(error)) };
  }
  render() {
    const { error } = this.state;
    if (!error) return this.props.children;
    const chunk = error instanceof ChunkLoadError;
    return (
      <div className="auth">
        <PageState kind="error" title={chunk ? "页面加载失败" : "页面出错"} detail={chunk ? `控制台可能刚升级，或网络中断：${error.message}` : error.message} action={<Button onClick={() => window.location.reload()}>重新加载</Button>} />
      </div>
    );
  }
}
const ProxiesPage = page(() => import("./pages/exits"), "ProxiesPage");
const EdgePoolsPage = page(() => import("./pages/edge-pools"), "EdgePoolsPage");
const OverviewPage = page(() => import("./pages/overview"), "OverviewPage");
const MyNodesPage = page(() => import("./pages/my-nodes"), "MyNodesPage");
const ClientDevicesPage = page(() => import("./pages/client-devices"), "ClientDevicesPage");
const MyExitsPage = page(() => import("./pages/my-exits-page"), "MyExitsPage");
const GatesPage = page(() => import("./pages/gates"), "GatesPage");
const SubscriptionsPage = page(() => import("./pages/subscriptions"), "SubscriptionsPage");
const PublicPagesPage = page(() => import("./pages/public-pages"), "PublicPagesPage");
const AuditPage = page(() => import("./pages/audit"), "AuditPage");
const ObservePage = page(() => import("./pages/observe"), "ObservePage");
const KernelsPage = page(() => import("./pages/kernels"), "KernelsPage");
const SystemPage = page(() => import("./pages/system"), "SystemPage");
const SubPage = page(() => import("./pages/sub-page"), "SubPage");
const UsersPage = page(() => import("./pages/users"), "UsersPage");
const GateDetailPage = page(() => import("./pages/object-pages"), "GateDetailPage");
const NodeDetailPage = page(() => import("./pages/object-pages"), "NodeDetailPage");
const UserDetailPage = page(() => import("./pages/object-pages"), "UserDetailPage");
const SourceDetailPage = page(() => import("./pages/object-pages"), "SourceDetailPage");
const ProfileDetailPage = page(() => import("./pages/object-pages"), "ProfileDetailPage");
const PublicPageDetail = page(() => import("./pages/object-pages"), "PublicPageDetail");
const AccountsPage = page(() => import("./features/accounts/page"), "AccountsPage");
const MyCodesPage = page(() => import("./pages/my-codes"), "MyCodesPage");
const LinksPage = page(() => import("./pages/links"), "LinksPage");
const ProxyPage = page(() => import("./pages/proxy"), "ProxyPage");
const SecurityPage = page(() => import("./pages/security"), "SecurityPage");
const LinkMapPage = page(() => import("./pages/linkmap"), "LinkMapPage");
const LoginPage = page(() => import("./pages/login"), "LoginPage");
const SetupPage = page(() => import("./pages/setup"), "SetupPage");
const PublicPage = page(() => import("./pages/public-page"), "PublicPage");
// 动效样例页只在开发环境存在：生产构建里 import.meta.env.DEV 为 false，这个分支和页面一起被剔除
const DevUiPage = import.meta.env.DEV ? page(() => import("./pages/dev-ui"), "DevUiPage") : null;
// 交互整理原型：同样只在开发环境；不接接口、不需要登录
const ProtoApp = import.meta.env.DEV ? page(() => import("./proto"), "ProtoApp") : null;

// 普通用户可访问页面的按需加载器，避免普通账号空闲预加载管理员页分块
const userConsolePages: Record<string, Loader> = {
  "/links": LinksPage.loader,
  "/my/nodes": MyNodesPage.loader,
  "/my/exits": MyExitsPage.loader,
  "/my/devices": ClientDevicesPage.loader,
  "/my/codes": MyCodesPage.loader,
  "/proxy": ProxyPage.loader,
  "/security": SecurityPage.loader,
};

// 控制台各页面：导航时按路径找到要预先准备的代码
const consolePages: Record<string, Loader> = {
  ...userConsolePages,
  "/overview": OverviewPage.loader,
  "/proxies": ProxiesPage.loader,
  "/edge-pools": EdgePoolsPage.loader,
  "/gates": GatesPage.loader,
  "/users": UsersPage.loader,
  "/codes": AccountsPage.loader,
  "/kernels": KernelsPage.loader,
  "/system": SystemPage.loader,
  "/subscriptions": SubscriptionsPage.loader,
  "/pages": PublicPagesPage.loader,
  "/ops/audit": AuditPage.loader,
  "/ops/observe": ObservePage.loader,
  "/linkmap": LinkMapPage.loader,
  ...(DevUiPage ? { "/dev/ui": DevUiPage.loader } : {}),
};
const normalizePath = (pathname: string) => pathname.replace(/\/+$/, "") || "/";
// 仅按当前角色匹配预加载器，避免普通用户进入管理员路由时先下载管理员分块再重定向。
const matchPageForRole = (pathname: string, admin: boolean) =>
  (admin ? consolePages : userConsolePages)[normalizePath(pathname)];

type Account = {
  id?: number;
  email?: string;
  role?: string;
  allow_chain?: boolean;
  can_issue_codes?: boolean;
  password_weak?: boolean;
  password_weak_reason?: string;
};
function NotFoundPage({ home }: { home: string }) {
  const navigate = useNavigate();
  return (
    <OrbitNotFound
      code="404"
      title="找不到这个页面"
      description="链接可能已失效，或当前账号没有对应路由。"
      action={<Button render={<Link to={home} />}>返回首页</Button>}
      secondaryAction={<Button variant="outline" onClick={() => navigate(-1)}>返回上一页</Button>}
    />
  );
}

const loading = (title: string) => <PageState kind="loading" title={title} />;
function BrandTitle({ title }: { title?: string }) {
  useDocumentTitle(title);
  return null;
}

function Console() {
  const queryClient = useQueryClient();
  const toast = useToast();
  const [status, setStatus] = useState<"loading" | "setup" | "login" | "ready" | "error">("loading");
  const [me, setMe] = useState<Account>({});
  const [failure, setFailure] = useState("");
  async function boot() {
    setStatus("loading");
    try {
      const state = await api("/setup/status");
      if (!state.installed) return setStatus("setup");
      try {
        const account = (await api("/me")) as Account;
        resetUnauthorizedGuard();
        setMe(account);
        setStatus("ready");
        void syncAccountAppearance(account.id);
      } catch (e) {
        // 只有 401（没登录或会话过期）才去登录页；中心 5xx、网络断开时显示可重试的错误，不让人白白重新登录
        if (e instanceof ApiError && e.status === 401) return setStatus("login");
        throw e;
      }
    } catch (e) {
      setFailure(e instanceof Error ? e.message : String(e));
      setStatus("error");
    }
  }
  useEffect(() => {
    void boot();
  }, []);
  useEffect(() => {
    if (status === "ready") return preloadWhenIdle(Object.values(me.role === "admin" ? consolePages : userConsolePages));
  }, [status, me.role]);
  const loginRequired = (expired = false) => {
    closeGateDelete();
    resetConsoleContext();
    resetDraftSnooze();
    resetQueryFailures();
    queryClient.clear();
    setMe({});
    setStatus("login");
    if (expired) {
      toast("登录已过期", { description: "请重新登录后继续。", tone: "warn" });
    }
  };
  useEffect(() => {
    if (status !== "ready") {
      setUnauthorizedHandler(null);
      return;
    }
    setUnauthorizedHandler(() => loginRequired(true));
    return () => setUnauthorizedHandler(null);
  }, [status]);
  async function logout() {
    try {
      await api("/auth/logout", "POST");
    } catch {
      toast("退出请求未确认", { description: "已清除本页会话；如在公共设备上，请关闭浏览器。", tone: "warn" });
    }
    resetUnauthorizedGuard();
    loginRequired(false);
  }

  if (status === "loading") return <div className="auth"><BrandTitle />{loading("正在连接控制中心…")}</div>;
  if (status === "error")
    return (
      <div className="auth">
        <BrandTitle title="连接失败" />
        <PageState kind="error" title="无法连接控制中心" detail={failure} action={<Button onClick={boot}>重试</Button>} />
      </div>
    );
  if (status !== "ready")
    return <><GuideIdentitySync id="anonymous" role="guest" /><GuideButton standalone /><div data-tour="auth-content"><Suspense fallback={<div className="auth">{loading("正在加载账户页面…")}</div>}>{status === "setup" ? <SetupPage done={boot} /> : <LoginPage done={boot} />}</Suspense></div></>;

  const admin = me.role === "admin";
  const home = admin ? "/overview" : "/links";
  const guard = (node: ReactNode) => (admin ? node : <Navigate to="/links" replace />);
  return (
    <Workspace
      admin={admin}
      email={me.email ?? ""}
      userId={me.id}
      passwordWeak={!!me.password_weak}
      passwordWeakReason={me.password_weak_reason ?? ""}
      canIssueCodes={!!me.can_issue_codes}
      onLogout={logout}
    >
      <GuideIdentitySync id={String(me.id ?? "anonymous")} role={admin ? "admin" : "user"} />
      <GateDeleteHost />
      <main className="shell-main">
        <SlowHint>正在加载页面…</SlowHint>
        <div className="stack">
          <GlobalAnnouncement audience="authenticated" />
          <PageSwitch match={(pathname) => matchPageForRole(pathname, admin)}>
            {(location) => (
          <div className="page-content" data-tour="page-content">
          <Suspense fallback={loading("正在加载页面…")}>
            <Routes location={location}>
              <Route path="/" element={<Navigate to={home} replace />} />
              <Route path="/login" element={<Navigate to={home} replace />} />
              <Route path="/overview" element={guard(<OverviewPage />)} />
              <Route path="/my/nodes" element={<MyNodesPage linkMap={<LinkMapPage admin={false} embedded />} />} />
              <Route path="/my/exits" element={<MyExitsPage />} />
              <Route path="/my/devices" element={<ClientDevicesPage admin={admin} />} />
              <Route path="/proxies" element={guard(<ProxiesPage />)} />
              <Route path="/edge-pools" element={guard(<EdgePoolsPage />)} />
              <Route path="/gates" element={guard(<GatesPage />)} />
              <Route path="/gates/:id" element={guard(<GateDetailPage />)} />
              <Route path="/nodes/:id" element={guard(<NodeDetailPage />)} />
              <Route path="/users" element={guard(<UsersPage />)} />
              <Route path="/users/:id" element={guard(<UserDetailPage />)} />
              <Route path="/codes" element={guard(<AccountsPage />)} />
              <Route path="/my/codes" element={<MyCodesPage canIssueCodes={!!me.can_issue_codes} />} />
              <Route path="/kernels" element={guard(<KernelsPage />)} />
              <Route path="/system" element={guard(<SystemPage />)} />
              <Route path="/subscriptions" element={guard(<SubscriptionsPage />)} />
              <Route path="/subscriptions/sources/:id" element={guard(<SourceDetailPage />)} />
              <Route path="/subscriptions/profiles/:id" element={guard(<ProfileDetailPage />)} />
              <Route path="/pages" element={guard(<PublicPagesPage />)} />
              <Route path="/pages/:id" element={guard(<PublicPageDetail />)} />
              <Route path="/ops/audit" element={guard(<AuditPage />)} />
              <Route path="/ops/observe" element={guard(<ObservePage />)} />
              <Route path="/linkmap" element={guard(<LinkMapPage admin />)} />
              <Route path="/links" element={<LinksPage admin={admin} />} />
              <Route path="/proxy" element={<ProxyPage admin={admin} />} />
              <Route path="/security" element={admin ? <Navigate to="/system?tab=me&setting=account" replace /> : <SecurityPage loginRequired={loginRequired} />} />
              {DevUiPage && <Route path="/dev/ui" element={guard(<DevUiPage />)} />}
              <Route path="*" element={<NotFoundPage home={home} />} />
            </Routes>
          </Suspense>
          </div>
            )}
          </PageSwitch>
        </div>
      </main>
    </Workspace>
  );
}

export default function Application() {
  return (
    <PrivacyProvider>
      <GuideProvider><LoadBoundary>
        <Routed />
      </LoadBoundary></GuideProvider>
    </PrivacyProvider>
  );
}

function Routed() {
  const { pathname } = useLocation();
  if (ProtoApp && pathname.startsWith("/dev/proto"))
    return <Suspense fallback={loading("正在加载原型…")}><ProtoApp /></Suspense>;
  if (pathname.startsWith("/sub/"))
    return (
      <Suspense fallback={loading("正在加载订阅…")}>
        <div data-tour="public-content"><GuideIdentitySync id="anonymous" role="guest" /><GuideButton standalone /><Routes>
          <Route path="/sub/:token" element={<SubPage />} />
        </Routes></div>
      </Suspense>
    );
  if (pathname.startsWith("/p/"))
    return (
      <Suspense fallback={loading("正在加载页面…")}>
        <div data-tour="public-content"><GuideIdentitySync id="anonymous" role="guest" /><PublicPage /></div>
      </Suspense>
    );
  return <Console />;
}
