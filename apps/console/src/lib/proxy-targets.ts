import type { ProxyView } from "./core";

export function proxyTargets(view: ProxyView): [string, string][] {
  return [
    ["proxy", "走 PROXY"],
    ["auto", "自动选择"],
    ["direct", "直连"],
    ...view.groups.map((g): [string, string] => ["group:" + g.group.id, g.group.name]),
  ];
}
export function proxyURL(base: string, path = ""): string {
  const user = /\/admin\/users\/(\d+)/.exec(base)?.[1];
  return "/proxy" + path + (user ? "?user=" + user : "");
}
