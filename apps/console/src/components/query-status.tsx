// 全局读取状态：中心断线、后台查询失败。浮在左下角（避开右侧主操作按钮与右下角 dsh 按钮），不占页面布局，出现和消失都不挤动侧栏、顶栏与主区。
// 断线用警告色（恢复后自动消失）；后台读取失败用错误色，写明失败来源并提供「重试」。
import { useSyncExternalStore } from "react";
import { onlineManager } from "@tanstack/react-query";
import { Button } from "@weir/ui";
import { ApiError, isTransient } from "../api";
import { useQueryFailures, visibleBackgroundFailures } from "../lib/query";

const querySourceLabels: Record<string, string> = {
  gates: "VPS 列表",
  gate: "VPS 详情",
  "gate-archives": "退役归档",
  "gate-history": "VPS 历史",
  "gate-rates": "速率探针",
  "gate-traffic": "VPS 流量",
  "local-gate": "本机执行端",
  nodes: "节点列表",
  node: "节点详情",
  "node-choices": "可选节点",
  exits: "落地代理",
  "pending-exits": "待确认出口",
  "edge-pools": "CF 优选池",
  "edge-pool-candidates": "优选候选",
  kernels: "内核与驱动",
  "kernel-recommended": "推荐版本",
  "kernel-releases": "上游版本",
  drivers: "内核驱动",
  users: "用户列表",
  codes: "兑换码",
  "access-codes": "兑换码",
  "me-access-codes": "我的兑换码",
  "me-access-code-plans": "发码套餐",
  links: "订阅链接",
  "link-stats": "订阅统计",
  "me-links": "我的订阅",
  "me-nodes": "我的节点",
  "me-exits": "我的落地代理",
  "me-usage": "节点用量",
  proxy: "分组与分流",
  routes: "服务端分流",
  chains: "链式线路",
  subscriptions: "机场订阅",
  "subscription-sources": "订阅源",
  "subscription-nodes": "外部节点",
  "subscription-settings": "订阅设置",
  "subscription-profiles": "订阅组",
  pages: "公开页面",
  linkmap: "关系视图",
  audit: "操作审计",
  notices: "通知",
  "self-account": "账户信息",
  "self-sessions": "登录设备",
  "self-passkeys": "通行密钥",
  "public-policy": "登录策略",
  "observe-gates": "运行观测",
  "observe-tasks": "后台任务",
  "observe-observations": "AI 判断",
  "observe-analyses": "人工分析",
  "observe-subscription-runs": "订阅流水",
  "observe-system-health": "系统健康",
  "ops-records": "运维记录",
  "ops-hotspots": "热点问题",
  "defense-events": "安全事件",
  "defense-blocks": "封禁列表",
  "protection-actions": "安全护栏",
  "protection-policy": "护栏策略",
  dsh: "AI 助手",
  laya: "Laya 推理",
  "ai-drafts": "AI 草稿",
  "self-update-status": "版本更新",
  "sync-status": "同步状态",
  assets: "资产汇总",
  "retention-policy": "保留策略",
  "global-announcement": "全局公告",
  "command-search": "快速搜索",
  pairing: "配对状态",
  "center-origin": "中心地址",
  "browser-test-config": "浏览器测试",
  "traffic-leaks": "流量泄漏",
};

function querySourceLabel(queryKey: readonly unknown[]): string {
  const head = typeof queryKey[0] === "string" ? queryKey[0] : "";
  return head && Object.prototype.hasOwnProperty.call(querySourceLabels, head)
    ? querySourceLabels[head]
    : "后台数据";
}

export function QueryStatus() {
  const online = useSyncExternalStore((notify) => onlineManager.subscribe(notify), () => onlineManager.isOnline(), () => true);
  const failures = useQueryFailures();
  const transient = failures.filter((f) => isTransient(f.error));
  const disconnected = transient.length > 0;
  const upstreamOnly = disconnected && transient.every((f) => f.error instanceof ApiError && f.error.code === "upstream_unavailable");
  const background = visibleBackgroundFailures(failures);
  const reasons = [...new Set(background.map((f) => `${querySourceLabel(f.query.queryKey)}：${String(f.error)}`))];
  if (online && !disconnected && background.length === 0) return null;
  const bad = background.length > 0;
  return (
    <div className="query-status" data-tone={bad ? "bad" : "warn"} role={bad ? "alert" : "status"}>
      <span className="query-status-lamp" aria-hidden />
      <div className="min-w-0 flex-1">
        {!online && <p>网络已断开，当前显示上次读取的数据；恢复后自动继续</p>}
        {online && disconnected && <p>{upstreamOnly ? "上游服务暂时不可用，正在重试，恢复后自动继续" : "中心暂时连不上（更新或重启时属正常），恢复后自动继续"}</p>}
        {reasons.map((reason) => <p key={reason} title={reason}>{reason}</p>)}
      </div>
      {bad && <Button size="sm" variant="ghost" onClick={() => { for (const f of background) void f.query.fetch().catch(() => {}); }}>重试</Button>}
    </div>
  );
}
