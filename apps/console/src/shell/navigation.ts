// 按功能组织的导航表：侧边栏、顶栏标题、命令面板与旧地址重定向共用这一份配置。
import {
  Gauge,
  MonitorSmartphone,
  Network,
  Radar,
  Server,
  Smartphone,
  Users,
  Megaphone,
  ScrollText,
  Activity,
  Settings2,
  Link2,
  ShieldCheck,
  Cpu,
  Sparkles,
  Route,
  Rss,
  Ticket,
  Waypoints,
  type LucideIcon,
} from "lucide-react";
import { withSearchAnchor } from "../lib/search-anchor";

// roles：admin 只给管理员；user 只给普通用户；all 两者共用同一个页面，内容按权限显示（管理员可按用户筛选）。
export interface NavItem {
  key: string;
  path: string;
  label: string;
  icon: LucideIcon;
  group: (typeof navGroups)[number];
  roles: "admin" | "user" | "all";
  capability?: "issue_codes";
}

export const navGroups = ["工作台", "线路", "账号与分发", "运维", "系统", "个人", "开发"] as const;

export function visibleFor(item: NavItem, admin: boolean, capabilities?: { canIssueCodes?: boolean }) {
  if (!(item.roles === "all" || (item.roles === "admin") === admin)) return false;
  if (item.capability === "issue_codes") return Boolean(capabilities?.canIssueCodes);
  return true;
}

export const navigation: NavItem[] = [
  { key: "overview", path: "/overview", label: "概览", icon: Gauge, group: "工作台", roles: "admin" },
  { key: "linkmap", path: "/linkmap", label: "关系视图", icon: Network, group: "工作台", roles: "admin" },
  { key: "gates", path: "/gates", label: "VPS 与节点", icon: Server, group: "线路", roles: "admin" },
  { key: "proxies", path: "/proxies", label: "落地代理", icon: Waypoints, group: "线路", roles: "admin" },
  { key: "edge-pools", path: "/edge-pools", label: "CF 优选池", icon: Radar, group: "线路", roles: "admin" },
  { key: "kernels", path: "/kernels", label: "内核与驱动", icon: Cpu, group: "线路", roles: "admin" },
  { key: "users", path: "/users", label: "用户", icon: Users, group: "账号与分发", roles: "admin" },
  { key: "codes", path: "/codes", label: "兑换码", icon: Ticket, group: "账号与分发", roles: "admin" },
  { key: "links", path: "/links", label: "订阅链接", icon: Link2, group: "账号与分发", roles: "admin" },
  { key: "client-devices", path: "/my/devices", label: "客户端设备", icon: MonitorSmartphone, group: "账号与分发", roles: "admin" },
  { key: "proxy-policy", path: "/proxy", label: "分组与分流", icon: Route, group: "账号与分发", roles: "admin" },
  { key: "subscriptions", path: "/subscriptions", label: "机场订阅", icon: Rss, group: "账号与分发", roles: "admin" },
  { key: "pages", path: "/pages", label: "公开页面", icon: Megaphone, group: "运维", roles: "admin" },
  { key: "observe", path: "/ops/observe", label: "运行观测", icon: Activity, group: "运维", roles: "admin" },
  { key: "audit", path: "/ops/audit", label: "操作审计", icon: ScrollText, group: "运维", roles: "admin" },
  { key: "system", path: "/system", label: "系统设置", icon: Settings2, group: "系统", roles: "admin" },
  { key: "my-links", path: "/links", label: "我的订阅", icon: Link2, group: "个人", roles: "user" },
  { key: "my-nodes", path: "/my/nodes", label: "我的节点", icon: Smartphone, group: "个人", roles: "user" },
  { key: "my-exits", path: "/my/exits", label: "我的落地代理", icon: Waypoints, group: "个人", roles: "user" },
  { key: "my-devices", path: "/my/devices", label: "客户端设备", icon: MonitorSmartphone, group: "个人", roles: "user" },
  { key: "my-proxy", path: "/proxy", label: "分组与分流", icon: Route, group: "个人", roles: "user" },
  { key: "my-codes", path: "/my/codes", label: "发放兑换码", icon: Ticket, group: "个人", roles: "user", capability: "issue_codes" },
  { key: "security", path: "/security", label: "账户安全", icon: ShieldCheck, group: "个人", roles: "user" },
  // 开发环境专用：生产构建里 import.meta.env.DEV 为 false，菜单项和页面一起被剔除
  ...(import.meta.env.DEV
    ? [{ key: "dev-ui", path: "/dev/ui", label: "动效样例", icon: Sparkles, group: "开发" as const, roles: "admin" as const }]
    : []),
];

export function currentNav(pathname: string, admin = true) {
  return navigation.find((item) => (item.roles === "all" || (item.roles === "admin") === admin) && (pathname === item.path || pathname.startsWith(item.path + "/")));
}

// 机场订阅页唯一一套标签：来源 → 节点 → 处理链 → 默认设置 → 输出模板 → 订阅组 → 订阅检查
export const subscriptionSteps = [
  { kind: "sources", label: "订阅源", caption: "上游订阅与用量" },
  { kind: "nodes", label: "节点", caption: "导入 · 分组 · 去重" },
  { kind: "operators", label: "处理链", caption: "筛选 · 重命名" },
  { kind: "defaults", label: "默认设置", caption: "全局默认 · 转换" },
  { kind: "templates", label: "输出模板", caption: "策略组与规则" },
  { kind: "profiles", label: "订阅组", caption: "组合 · 预览 · 分享" },
  { kind: "checks", label: "订阅检查", caption: "内核加载校验" },
] as const;
export const subscriptionKinds: readonly string[] = subscriptionSteps.map((s) => s.kind);

// 运行观测分区（?tab=）：与 observe.tsx 保持单一真源对齐（无判断记录时由页面隐藏 ai）。
export const observeSections = [
  { key: "system", label: "系统与任务" },
  { key: "security", label: "安全事件" },
  { key: "subscriptions", label: "订阅流水" },
  { key: "archives", label: "退役归档" },
  { key: "resources", label: "本机与中心资源" },
  { key: "ai", label: "AI 判断与费用" },
] as const;

// 系统设置分区（?tab=）与设置弹窗目录（供设置页与快速跳转共用，不引入具体表单代码分块）
// 设置按用户要办的事分为 8 区（真分页）；key 是地址栏 ?tab= 的稳定值。
export const systemSections = [
  { key: "me", label: "我的账号" },
  { key: "site", label: "站点与分发" },
  { key: "login", label: "注册与登录" },
  { key: "domain", label: "域名与证书" },
  { key: "notify", label: "通知与提醒" },
  { key: "update", label: "版本与下载" },
  { key: "ai", label: "AI 与护栏" },
  { key: "data", label: "数据与运维" },
] as const;

export interface SystemSettingItem {
  key: string;
  section: (typeof systemSections)[number]["key"];
  title: string;
  description: string;
  keywords: string;
  // 内联在分区里、没有弹窗的设置项：跳到分区本身，不带 setting 参数。
  inline?: boolean;
  // 指向独立页面（如链路页）的检索入口。
  to?: string;
  // 落页后滚动并短暂高亮的通用搜索锚点（配合 lib/search-anchor.ts）。
  anchor?: string;
}

export const systemSettingItems: readonly SystemSettingItem[] = [
  // 1. me：我的账号
  { key: "account", section: "me", title: "账户安全", description: "密码、二次验证、通行密钥与已登录设备", keywords: "passkey totp mfa 密码 会话 二步验证" },
  { key: "appearance", section: "me", title: "外观与动效", description: "主题与省电档", keywords: "暗色 明亮 省电 地球 theme", inline: true },
  // 2. site：站点与分发
  { key: "logo", section: "site", title: "站点品牌与图标", description: "站点名称、支持地址与控制台图标", keywords: "logo 品牌 图标 名称 支持地址 brand" },
  { key: "clients", section: "site", title: "客户端下载目录", description: "订阅一键导入页提供的各平台客户端安装包与导入方式", keywords: "client clash singbox shadowrocket 客户端 下载 导入" },
  { key: "announcements", section: "site", title: "全局公告", description: "登录控制台后在顶部展示的通知横幅", keywords: "announcement notice 公告 通知 横幅" },
  // 3. login：注册与登录
  { key: "accounts", section: "login", title: "注册与账号策略", description: "邀请码、兑换码、邮箱后缀与发信限额", keywords: "邀请码 兑换码 邮箱 后缀 altcha 发码" },
  { key: "login-policy", section: "login", title: "登录方式", description: "二次验证、通行密钥与注册开关", keywords: "注册 验证 totp 登录" },
  { key: "turnstile", section: "login", title: "人机验证", description: "Cloudflare Turnstile 配置", keywords: "turnstile captcha 验证码 cloudflare" },
  // 4. domain：域名与证书
  { key: "cloudflare", section: "domain", title: "Cloudflare 托管与精确证书", description: "Cloudflare API 凭据、一级子域名与按 VPS 精确证书", keywords: "cloudflare cf dns 域名 证书 一级子域名 精确证书 迁移" },
  { key: "certs", section: "domain", title: "节点证书", description: "ACME 证书来源、申请与自动续签", keywords: "cert ssl tls acme 证书 域名 https 1panel" },
  { key: "certs-manage", section: "domain", title: "证书库", description: "上传与删除节点证书", keywords: "cert upload delete 证书库 上传 删除" },
  // 5. notify：通知与提醒
  { key: "notify", section: "notify", title: "Telegram 通知", description: "Telegram 告警与运行通知", keywords: "telegram tg bot 通知 告警" },
  { key: "smtp", section: "notify", title: "邮件服务", description: "登录与通知邮件发送（SMTP）", keywords: "smtp 邮箱 发信 邮件 mail" },
  { key: "alert-rules", section: "notify", title: "提醒规则矩阵", description: "按事件配置铃铛与 Telegram 渠道、VPS 流量阈值与恢复通知", keywords: "alert 提醒 告警 规则 阈值 恢复 通知 铃铛 telegram" },
  // 6. update：版本与下载
  { key: "update", section: "update", title: "版本与更新", description: "中心版本与升级", keywords: "upgrade 升级 自更新 版本" },
  { key: "github", section: "update", title: "下载来源", description: "内核与更新包的 GitHub 来源与下载策略", keywords: "github 镜像 加速 proxy" },
  // 7. ai：AI 与护栏
  { key: "dsh", section: "ai", title: "dsh 服务与版本", description: "AI 助手地址、反代连通检查与版本管理", keywords: "dsh ai deepseek 助手 反代 版本" },
  {
    key: "judge",
    section: "ai",
    title: "判断模型",
    description: "OpenAI、Anthropic、Gemini 或兼容中转站：协议、接口地址、API Key、模型与试判",
    keywords: "judge openai 中转 模型 判断 api key anthropic claude gemini responses 协议 拉取模型",
  },
  { key: "ai-profile", section: "ai", title: "AI 偏好与观察点", description: "汇总时区与各观察点判断准则、置信度阈值", keywords: "ai profile 观察点 置信度 时区 skill 偏好" },
  { key: "ai-optimization", section: "ai", title: "模型单价与预算", description: "CF 优选持续自动优化、模型单价与预算上限（用量费用明细见运行观测）", keywords: "ai optimization cost budget token 持续优化 优选 费用 预算 用量 单价" },
  { key: "protection", section: "ai", title: "自动安全处置护栏", description: "临时收紧上限、保护网段与域名", keywords: "防御 封禁 护栏 限流 安全" },
  { key: "auto-optimize", section: "ai", title: "自优化护栏", description: "自动优化的模式、每小时上限、冷却与熔断", keywords: "auto optimize 自优化 影子 自动 熔断 冷却 上限 补位" },
  // 8. data：数据与运维
  { key: "public-layers", section: "data", title: "公开数据图层", description: "3D 地球公开监测图层（RIPE Atlas、Tor、OONI、Radar）的开关、拉取方式与 Token", keywords: "public layers globe 3d ripe atlas tor ooni radar 地球 图层" },
  { key: "retention", section: "data", title: "数据保留", description: "观测与审计历史记录的保留周期", keywords: "清理 天数 日志 保留" },
  { key: "backup", section: "data", title: "备份与恢复", description: "本地导出、导入预览与 WebDAV 自动备份", keywords: "backup webdav 备份 恢复 导出 导入" },
  { key: "api", section: "data", title: "API 令牌", description: "创建与撤销外部接口访问凭据", keywords: "api token 令牌 密钥 接口" },
  { key: "worker-policy", section: "data", title: "后台任务预算", description: "控制中心与 VPS 后台任务并发与重试预算", keywords: "worker policy 后台 任务 预算 并发" },
  { key: "restart-window", section: "data", title: "重启等待窗口", description: "需要重启内核的变更等低峰再下发", keywords: "restart 重启 低峰 等待 窗口 立即生效 连接数" },
  {
    key: "geoip",
    section: "data",
    title: "IP 定位 / 国家数据",
    description: "国家数据状态与刷新",
    keywords: "geoip 国家 IP 定位 定位库 分发 刷新 mmdb",
    anchor: "geoip",
    to: withSearchAnchor("/linkmap", "geoip"),
  },
];
