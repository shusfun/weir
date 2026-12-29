// 快速跳转（Ctrl/⌘ + K）：聚合搜索服务端对象、页面、系统设置与可执行命令。
import { useEffect, useMemo, useState, type ReactNode } from "react";
import { useNavigate } from "react-router-dom";
import { useQueryClient } from "@tanstack/react-query";
import { useQuery } from "../lib/query";
import {
  Badge,
  Button,
  Dialog,
  DialogContent,
  DialogTitle,
  Kbd,
  PageState,
  ScrollArea,
  StatusLamp,
  ThemeIcon,
  useToast,
  type LampTone,
} from "@weir/ui";
import {
  AlertTriangle,
  ArrowUpCircle,
  Bot,
  CornerDownLeft,
  Eye,
  GitFork,
  Link2,
  Plus,
  Radar,
  Route,
  Rss,
  Search,
  Server,
  Settings2,
  User,
  Waypoints,
  type LucideIcon,
} from "lucide-react";
import { api } from "../api";
import { objectHref, useObjectSearch } from "../lib/objects";
import { maskSensitiveText, usePrivacy } from "../lib/privacy";
import { navigation, systemSections, systemSettingItems, visibleFor } from "./navigation";
import { draftOriginLabel, reopenDrafts } from "../components/draft-confirm";
import { useDrafts } from "../lib/drafts";
import { openDsh, type DshView } from "../components/dsh";
import { readAppearance, saveAppearance } from "../appearance";
import { systemIsDark, useThemeMode, type ThemeMode } from "../theme";
import { updateStatusKey } from "../components/update-watcher";

interface Entry {
  id: string;
  group: string;
  label: string;
  hint?: string;
  status?: string;
  tag?: string;
  tagTone?: "info" | "warn" | "ok" | "bad" | "neutral";
  to?: string;
  run?: () => void;
  icon?: LucideIcon;
  iconNode?: ReactNode;
}

const searchGroupIcons: Record<string, LucideIcon> = {
  gate: Server,
  node: Waypoints,
  user: User,
  exit: Waypoints,
  edge_pool: Radar,
  profile: Rss,
  link: Link2,
  chain: GitFork,
  route: Route,
};

const themeLabels: Record<ThemeMode, string> = {
  light: "浅色",
  dark: "深色",
  system: "跟随系统",
};

function searchStatusTone(status?: string): LampTone | null {
  switch (status) {
    case "ok":
    case "active":
      return "ok";
    case "warning":
    case "pending":
    case "stale":
      return "warn";
    case "failed":
    case "expired":
    case "critical":
      return "bad";
    case "idle":
      return "idle";
    case "disabled":
    case "revoked":
    case "empty":
      return "off";
    case "unknown":
      return "unknown";
    default:
      return null;
  }
}

export function CommandPalette({
  open,
  onOpenChange,
  admin,
  canIssueCodes = false,
}: {
  open: boolean;
  onOpenChange: (v: boolean) => void;
  admin: boolean;
  canIssueCodes?: boolean;
}) {
  const navigate = useNavigate();
  const client = useQueryClient();
  const toast = useToast();
  const { masked, toggle: togglePrivacy } = usePrivacy();
  const theme = useThemeMode();
  const [query, setQuery] = useState("");
  const [debouncedText, setDebouncedText] = useState("");
  const [active, setActive] = useState(0);

  const rawTrimmed = query.trim();
  const actionsOnly = rawTrimmed.startsWith(">");
  const text = (actionsOnly ? rawTrimmed.slice(1) : rawTrimmed).trim();
  const textLower = text.toLowerCase();

  useEffect(() => {
    if (!open || actionsOnly || !text) {
      setDebouncedText("");
      return;
    }
    const timer = window.setTimeout(() => setDebouncedText(text), 180);
    return () => window.clearTimeout(timer);
  }, [open, actionsOnly, text]);

  // ADR 0038：仅在后台读取 dsh / Laya 启用状态，未启用时静音隐藏 AI 相关动作，不展示报错或不可用按钮。
  const dshQuery = useQuery({
    queryKey: ["dsh"],
    queryFn: () => api("/admin/dsh") as Promise<DshView>,
    enabled: open && admin,
    retry: false,
  });
  const layaQuery = useQuery({
    queryKey: ["laya"],
    queryFn: () => api("/admin/defense/laya") as Promise<{ enabled: boolean }>,
    enabled: open && admin,
    retry: false,
  });
  const dshEnabled = admin && Boolean(dshQuery.data?.settings?.enabled);
  const layaEnabled = admin && Boolean(layaQuery.data?.enabled);
  const aiEnabled = dshEnabled || layaEnabled;

  const drafts = useDrafts({
    enabled: open && aiEnabled,
    retry: false,
  });

  const searchQuery = useObjectSearch(debouncedText, 8, {
    enabled: open && !actionsOnly && debouncedText.length > 0,
    admin,
  });

  useEffect(() => {
    if (open) {
      setQuery("");
      setDebouncedText("");
      setActive(0);
    }
  }, [open]);

  const entries = useMemo(() => {
    const match = (value: string) => !textLower || value.toLowerCase().includes(textLower);
    const list: Entry[] = [];

    const effectiveDark = theme === "dark" || (theme === "system" && systemIsDark());

    const commands: (Entry & { keywords: string })[] = [
      ...(admin
        ? [
            {
              id: "cmd:add-gate",
              group: "操作",
              label: "添加 VPS",
              hint: "VPS 与节点",
              keywords: "添加 新增 vps gate invite 安装",
              to: "/gates?invite=1",
              icon: Plus,
            },
            {
              id: "cmd:add-node",
              group: "操作",
              label: "新建节点",
              hint: "节点向导",
              keywords: "新建 添加 节点 node wizard",
              to: "/gates?new=any",
              icon: Waypoints,
            },
            {
              id: "cmd:add-user",
              group: "操作",
              label: "新建用户",
              hint: "用户管理",
              keywords: "新建 添加 用户 user account",
              to: "/users",
              icon: User,
            },
            {
              id: "cmd:add-exit",
              group: "操作",
              label: "添加落地代理",
              hint: "落地代理",
              keywords: "添加 新建 落地代理 exit proxy socks5",
              to: "/proxies",
              icon: Waypoints,
            },
            {
              id: "cmd:view-issues",
              group: "操作",
              label: "查看待处理异常",
              hint: "概览待办",
              keywords: "查看 待处理 异常 告警 待办 故障 流量泄漏 overview",
              to: "/overview",
              icon: AlertTriangle,
            },
            ...(dshEnabled
              ? [
                  {
                    id: "cmd:open-dsh",
                    group: "操作",
                    label: "打开 / 恢复 AI 助手",
                    hint: "dsh",
                    keywords: "打开 恢复 ai 助手 dsh 对话",
                    run: () => openDsh(),
                    icon: Bot,
                  },
                ]
              : []),
            {
              id: "cmd:check-update",
              group: "操作",
              label: "检查系统更新",
              hint: "版本与更新",
              keywords: "检查 系统 更新 升级 upgrade update",
              run: () => {
                navigate("/system?tab=update&setting=update");
                void api("/admin/system/update/check", "POST")
                  .then(async () => {
                    await Promise.all([
                      client.invalidateQueries({ queryKey: updateStatusKey }),
                      client.invalidateQueries({ queryKey: ["notices"] }),
                    ]);
                    toast("已检查系统更新", { tone: "ok" });
                  })
                  .catch((err) => {
                    toast("检查系统更新失败", {
                      tone: "bad",
                      description: err instanceof Error ? err.message : String(err),
                    });
                  });
              },
              icon: ArrowUpCircle,
            },
          ]
        : []),
      {
        id: "cmd:toggle-privacy",
        group: "操作",
        label: masked ? "关闭隐私模式（显示 IP 与地址）" : "开启隐私模式（隐藏 IP 与地址）",
        hint: masked ? "已开启" : "已关闭",
        keywords: "切换 隐私 隐藏 ip 地址 脱敏 privacy mask",
        run: () => togglePrivacy(),
        icon: Eye,
      },
      {
        id: "cmd:toggle-theme",
        group: "操作",
        label: effectiveDark ? "切换到浅色主题" : "切换到深色主题",
        hint: `当前：${themeLabels[theme]}`,
        keywords: "切换 深浅 主题 深色 浅色 暗色 明亮 跟随系统 theme dark light",
        run: () => {
          const next: ThemeMode = effectiveDark ? "light" : "dark";
          saveAppearance({ ...readAppearance(), theme: next });
          toast(next === "dark" ? "已切换为深色主题" : "已切换为浅色主题", { tone: "ok" });
        },
        iconNode: <ThemeIcon mode={theme} />,
      },
    ];

    const matchingCommands = commands.filter((cmd) => match(`${cmd.label} ${cmd.hint ?? ""} ${cmd.keywords}`));
    const matchingDrafts: Entry[] = aiEnabled
      ? (drafts.data?.drafts ?? [])
          .filter((draft) =>
            match(`${draft.steps?.[0]?.title ?? ""} ${draft.explain ?? ""} ${draft.id} ${draftOriginLabel(draft.origin)} 待确认 草稿 ai`),
          )
          .map((draft) => ({
            id: "draft:" + draft.id,
            group: "待确认 AI 草稿",
            label: draft.steps?.[0]?.title || draft.explain || "确认 AI 草稿",
            hint: draftOriginLabel(draft.origin),
            tag: "草稿",
            tagTone: "info" as const,
            run: () => reopenDrafts(draft.id),
            icon: Bot,
          }))
      : [];

    if (actionsOnly) {
      list.push(...matchingCommands, ...matchingDrafts);
      return list.slice(0, 40);
    }

    // 普通输入时先展示服务端聚合搜索分组（已有防抖查询结果），再合并可执行命令、AI 草稿、页面与设置。
    if (text && debouncedText === text) {
      for (const group of searchQuery.data?.groups ?? []) {
        const icon = searchGroupIcons[group.kind] ?? Search;
        for (const item of group.items) {
          const target = item.ref ? objectHref(item.ref, { admin }) : item.href;
          if (!target) continue;
          list.push({
            id: `search:${group.kind}:${item.id}`,
            group: group.label,
            label: maskSensitiveText(item.title, masked),
            hint: item.subtitle ? maskSensitiveText(item.subtitle, masked) : undefined,
            status: item.status,
            to: target,
            icon,
          });
        }
      }
    }

    list.push(...matchingCommands, ...matchingDrafts);

    list.push(
      ...navigation
        .filter((item) => visibleFor(item, admin, { canIssueCodes }) && match(`${item.label} ${item.group}`))
        .map((item) => ({
          id: "nav:" + item.key,
          group: "页面",
          label: item.label,
          hint: item.group,
          to: item.path,
          icon: item.icon,
        })),
    );

    if (admin) {
      const defaultSettings = new Set([
        "backup",
        "update",
        ...(dshEnabled ? ["dsh"] : []),
        ...(layaEnabled ? ["laya"] : []),
      ]);
      for (const s of systemSettingItems) {
        const sectionName = systemSections.find((sec) => sec.key === s.section)?.label ?? "设置";
        if (textLower ? match(`${s.title} ${s.description} ${s.keywords} ${sectionName}`) : defaultSettings.has(s.key)) {
          list.push({
            id: "setting:" + s.key,
            group: "系统设置",
            label: s.title,
            hint: sectionName,
            to: s.inline ? `/system?tab=${s.section}` : `/system?tab=${s.section}&setting=${s.key}`,
            icon: Settings2,
          });
        }
      }
    }

    return list.slice(0, 40);
  }, [
    actionsOnly,
    admin,
    aiEnabled,
    canIssueCodes,
    client,
    debouncedText,
    drafts.data,
    dshEnabled,
    layaEnabled,
    masked,
    navigate,
    searchQuery.data,
    text,
    textLower,
    theme,
    toast,
    togglePrivacy,
  ]);

  useEffect(() => setActive(0), [query]);

  function go(entry: Entry | undefined, newTab = false) {
    if (!entry) return;
    onOpenChange(false);
    entry.run?.();
    if (!entry.to) return;
    if (newTab) window.open(entry.to, "_blank", "noopener");
    else navigate(entry.to);
  }

  const searching = !actionsOnly && text.length > 0 && (text !== debouncedText || searchQuery.isFetching);
  let lastGroup = "";

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent size="md" placement="palette" className="gap-0 p-0 max-sm:p-0" showCloseButton={false}>
        <DialogTitle className="sr-only">快速跳转</DialogTitle>
        <div className="command-search">
          <Search size={17} />
          <input
            autoFocus
            role="combobox"
            aria-expanded="true"
            aria-controls="command-list"
            aria-activedescendant={entries[active] ? "command-" + entries[active].id : undefined}
            aria-label="搜索页面、设备、用户、订阅组或执行命令"
            placeholder="搜索对象（支持异常/离线/到期）、页面或输入 > 执行操作"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "ArrowDown") {
                e.preventDefault();
                setActive((v) => Math.min(entries.length - 1, v + 1));
              } else if (e.key === "ArrowUp") {
                e.preventDefault();
                setActive((v) => Math.max(0, v - 1));
              } else if (e.key === "Enter") {
                e.preventDefault();
                go(entries[active], e.metaKey || e.ctrlKey);
              }
            }}
          />
          <Kbd>Esc</Kbd>
        </div>
        {entries.length ? (
          <ScrollArea className="command-list-scroll">
            {searchQuery.isError && !actionsOnly && debouncedText.length > 0 && (
              <div className="flex items-center justify-between gap-2 border-b border-[var(--weir-line)] px-3 py-1.5 text-meta text-[var(--weir-bad-ink)]">
                <span>对象搜索失败：{searchQuery.error instanceof Error ? searchQuery.error.message : String(searchQuery.error)}</span>
                <Button size="xs" variant="ghost" onClick={() => void searchQuery.refetch()}>重试</Button>
              </div>
            )}
            <ul className="command-list" id="command-list" role="listbox" aria-label="跳转结果">
              {entries.map((entry, index) => {
                const heading = entry.group !== lastGroup;
                lastGroup = entry.group;
                const Icon = entry.icon;
                const tone = searchStatusTone(entry.status);
                return (
                  <li key={entry.id} role="presentation">
                    {heading && <div className="command-group weir-engraved" role="presentation">{entry.group}</div>}
                    <div
                      id={"command-" + entry.id}
                      role="option"
                      aria-selected={index === active}
                      className="command-item"
                      onMouseEnter={() => setActive(index)}
                      onClick={() => go(entry)}
                    >
                      {entry.iconNode ?? (Icon ? <Icon /> : null)}
                      {entry.tag && <Badge variant="soft" tone={entry.tagTone ?? "neutral"} className="shrink-0">{entry.tag}</Badge>}
                      <span className="min-w-0 truncate">{entry.label}</span>
                      {tone && <StatusLamp tone={tone} label={entry.status} />}
                      {entry.hint && <small>{entry.hint}</small>}
                    </div>
                  </li>
                );
              })}
            </ul>
          </ScrollArea>
        ) : searchQuery.isError ? (
          <PageState
            size="sm"
            className="justify-center px-4 py-6"
            kind="error"
            title="搜索失败"
            detail={searchQuery.error instanceof Error ? searchQuery.error.message : String(searchQuery.error)}
            action={<Button size="sm" variant="outline" onClick={() => void searchQuery.refetch()}>重新加载</Button>}
          />
        ) : (
          <PageState
            size="sm"
            className="justify-center px-4 py-6"
            kind={searching ? "loading" : "empty"}
            title={searching ? "正在搜索…" : "没有匹配项"}
          />
        )}
        <div className="command-foot">
          <span><Kbd>↑</Kbd><Kbd>↓</Kbd> 选择</span>
          <span><Kbd><CornerDownLeft size={11} /></Kbd> 执行</span>
          <span>Ctrl 回车在新标签打开</span>
          <span>输入 &gt; 只搜操作</span>
        </div>
      </DialogContent>
    </Dialog>
  );
}
