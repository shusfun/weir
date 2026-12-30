// 快速跳转中「系统设置目录项 → 搜索结果条目」的纯映射：比对导航路径时剥离查询串与锚点，跳转仍保留完整地址。
export interface SettingNavTarget<Icon = unknown> {
  path: string;
  label: string;
  group: string;
  icon: Icon;
}

export interface SettingSectionItem {
  key: string;
  label: string;
}

export interface SettingCatalogItem {
  key: string;
  section: string;
  title: string;
  description: string;
  keywords: string;
  inline?: boolean;
  to?: string;
}

export interface MappedSettingEntry<Icon = unknown> {
  id: string;
  group: string;
  label: string;
  hint: string;
  to: string;
  icon: Icon;
  matchText: string;
}

export function routePathname(to: string): string {
  const cut = to.search(/[?#]/);
  return cut === -1 ? to : to.slice(0, cut);
}

export function mapSystemSettingToEntry<Icon>(
  item: SettingCatalogItem,
  navItems: readonly SettingNavTarget<Icon>[],
  sections: readonly SettingSectionItem[],
  fallbackIcon: Icon,
): MappedSettingEntry<Icon> {
  const targetPath = item.to ? routePathname(item.to) : "";
  const targetNav = targetPath
    ? navItems.find((nav) => nav.path === targetPath)
    : undefined;
  const sectionName = sections.find((sec) => sec.key === item.section)?.label ?? "设置";
  const matchScope = targetNav ? targetNav.label : sectionName;
  return {
    id: "setting:" + item.key,
    group: targetNav ? targetNav.label : "系统设置",
    label: item.title,
    hint: targetNav ? (item.description || targetNav.group) : sectionName,
    to: item.to ?? (item.inline ? `/system?tab=${item.section}` : `/system?tab=${item.section}&setting=${item.key}`),
    icon: targetNav ? targetNav.icon : fallbackIcon,
    matchText: `${item.title} ${item.description} ${item.keywords} ${matchScope}`,
  };
}
