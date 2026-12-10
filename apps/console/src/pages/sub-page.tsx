// 浏览器打开订阅地址时的一键导入页：不需要登录，只显示本链接的用量、到期与节点名称（不含凭据）。
import { useState } from "react";
import { useParams } from "react-router-dom";
import { ArrowUpRight, ExternalLink, Sparkles } from "lucide-react";
import { QRCodeSVG } from "qrcode.react";
import { Badge, Button, Card, CardContent, CopyField, Meter, Notice, PageHeader, Readout, SectionHeader, Segmented } from "@weir/ui";
import { api } from "../api";
import { useQuery } from "../lib/query";
import { isHttpUrl, useBrand, useDocumentTitle } from "../lib/brand";
import { SubscriptionGuide } from "../components/subscription-guide";
import { detectPlatform, importClients, platformLabels, recommendedClientsFor, withTarget, type ClientPlatform } from "../lib/import-clients";
import { State } from "../components/feedback";
import { bytes, date } from "../lib/models";
import { protocolNames } from "../lib/core";

interface Info {
  name: string;
  brand_name?: string;
  import_name?: string;
  support_url?: string;
  logo_version?: string;
  quota: number;
  unlimited: boolean;
  used: number;
  expires_at?: string | null;
  next_reset?: string | null;
  url: string;
  nodes: { name: string; protocol: string; chain: boolean; available: boolean }[];
  compatibility: {
    target: string;
    included_nodes: number;
    excluded_nodes: { name: string; protocol?: string; reason: string }[];
    affected_groups: { name: string; removed: boolean; reason: string }[];
    warnings?: { name?: string; reason: string }[];
    affected_rules: { name?: string; reason: string }[];
  }[];
}

const platformOptions: [ClientPlatform, string][] = [
  ["windows", "Windows"],
  ["macos", "macOS"],
  ["ios", "iPhone / iPad"],
  ["android", "Android"],
  ["linux", "Linux"],
];

const quickSteps = [
  { step: "1", title: "安装推荐客户端", detail: "优先使用下方已高亮的本平台推荐客户端。" },
  { step: "2", title: "点一键导入", detail: "如浏览器未唤起应用，复制上方订阅地址到客户端手动添加。" },
  { step: "3", title: "确认已就绪", detail: "客户端内能看到剩余流量或节点列表，即表示配置成功。" },
] as const;

export function SubPage() {
  const { token = "" } = useParams();
  const brand = useBrand();
  const detectedPlatform = detectPlatform();
  const [platform, setPlatform] = useState<ClientPlatform>(detectedPlatform);
  const info = useQuery({ queryKey: ["sub-info", token], queryFn: () => api("/sub-info/" + token) as Promise<Info>, retry: false });
  useDocumentTitle(info.data?.name || "订阅导入");

  if (info.isPending || info.error)
    return (
      <main className="auth">
        <State loading={info.isPending} error={info.error} onRetry={() => info.refetch()} />
      </main>
    );

  const d = info.data;
  const compatibility = (d.compatibility ?? []).map((report) => ({
    ...report,
    excluded_nodes: report.excluded_nodes ?? [],
    affected_groups: report.affected_groups ?? [],
    affected_rules: report.affected_rules ?? [],
    warnings: report.warnings ?? [],
  }));
  const affected = compatibility.filter((report) => report.included_nodes === 0 || report.excluded_nodes.length || report.affected_groups.length || report.affected_rules.length || report.warnings.length);
  const brandName = d.brand_name?.trim() || brand.name;
  const importName = d.import_name?.trim() || (d.name ? `${brandName} · ${d.name}` : brandName);
  const title = d.name ? `${brandName} · ${d.name}` : brandName;
  const supportUrl = isHttpUrl(d.support_url) ? d.support_url!.trim() : isHttpUrl(brand.support_url) ? brand.support_url : "";
  const recommended = recommendedClientsFor(platform);

  return (
    <main className="subscription-import-page">
      <PageHeader
        title={title}
        description="按当前设备选择推荐客户端一键导入；也可复制订阅地址或扫码添加到客户端。"
        actions={supportUrl ? <Button variant="outline" render={<a href={supportUrl} target="_blank" rel="noopener noreferrer" />}>需要帮助<ExternalLink /></Button> : undefined}
      />
      <Card>
        <CardContent className="grid gap-4 sm:grid-cols-[1fr_auto]">
          <div className="stack min-w-0">
            <div className="grid gap-3 sm:grid-cols-3">
              <Readout label="已用" value={bytes(d.used)} caption={d.unlimited ? "不限额度" : `共 ${bytes(d.quota)}`} />
              <Readout label="到期" value={d.expires_at ? date(d.expires_at) : "长期有效"} />
              <Readout label="下次重置" value={d.next_reset ? date(d.next_reset) : "不重置"} />
            </div>
            {!d.unlimited && d.quota > 0 && <Meter label="流量使用" value={d.used} max={d.quota} />}
            <CopyField label="订阅地址" value={d.url} />
          </div>
          <div className="qr-code justify-self-center"><QRCodeSVG value={d.url} size={168} title="订阅二维码" /></div>
        </CardContent>
      </Card>

      <Card data-tour="first-import-guide">
        <CardContent className="stack">
          <SectionHeader
            flush
            title={<span className="flex flex-wrap items-center gap-2"><Sparkles className="size-4 text-[var(--weir-accent-text)]" /><span>首次使用引导</span><Badge variant="soft" tone="info">{platform === detectedPlatform ? `已识别当前平台：${platformLabels[platform]}` : platformLabels[platform]}</Badge></span>}
            description="安装客户端 → 点一键导入 → 能看到剩余流量/节点列表即配置成功"
            actions={<Segmented aria-label="选择系统平台" size="sm" value={platform} onValueChange={(v) => setPlatform(v as ClientPlatform)} options={platformOptions} />}
          />
          <ol className="m-0 grid list-none gap-3 p-0 sm:grid-cols-3">
            {quickSteps.map((s) => (
              <li key={s.step} className="rounded-[var(--weir-radius)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] p-3">
                <div className="flex items-center gap-2">
                  <Badge variant="soft" tone="info" className="tabular-nums">第 {s.step} 步</Badge>
                  <strong className="text-body">{s.title}</strong>
                </div>
                <p className="mt-1 mb-0 text-meta text-[var(--weir-ink-2)]">{s.detail}</p>
              </li>
            ))}
          </ol>
          <div className="stack-tight">
            <span className="text-meta font-medium text-[var(--weir-ink-2)]">{platformLabels[platform]} 推荐客户端</span>
            <div className="grid gap-2 sm:grid-cols-3">
              {recommended.map((c, index) => {
                const report = compatibility.find((r) => r.target === c.target);
                const unavailable = report?.included_nodes === 0;
                const url = withTarget(d.url, c.target);
                const primary = index === 0 && !unavailable;
                return (
                  <div
                    key={c.name}
                    className={"flex flex-col justify-between gap-2 rounded-[var(--weir-radius)] border p-3 " + (primary ? "border-[var(--weir-accent)] bg-[var(--weir-accent-soft)]" : "border-[var(--weir-line-soft)] bg-[var(--weir-panel)]")}
                  >
                    <div className="min-w-0">
                      <div className="flex items-center justify-between gap-2">
                        <strong className="min-w-0 truncate text-body" title={c.name}>{c.name}</strong>
                        {index === 0 && <Badge variant="soft" tone={unavailable ? "warn" : "ok"}>{unavailable ? "无兼容节点" : "推荐"}</Badge>}
                      </div>
                      <small className="block text-[var(--weir-ink-3)]">{c.platforms} · {c.target}</small>
                    </div>
                    {unavailable ? (
                      <Button size="sm" variant="outline" disabled>无兼容节点</Button>
                    ) : (
                      <Button size="sm" variant={primary ? "default" : "outline"} render={<a href={c.href(url, importName)} />}>
                        一键导入<ArrowUpRight />
                      </Button>
                    )}
                  </div>
                );
              })}
            </div>
          </div>
          {supportUrl && (
            <Notice tone="info">
              遇到连接或导入问题？查看 <a href={supportUrl} target="_blank" rel="noopener noreferrer" className="underline underline-offset-4">帮助与支持页面</a>。
            </Notice>
          )}
        </CardContent>
      </Card>

      {affected.length > 0 && (
        <Card>
          <CardContent className="stack">
            <SectionHeader flush title="客户端兼容情况" description="仅导入目标客户端支持的节点；没有兼容节点的格式暂不可导入。" />
            <ul className="grid gap-3">
              {affected.map((report) => (
                <li key={report.target} className="stack">
                  <div className="flex flex-wrap items-center gap-2">
                    <Badge variant="soft" tone="warn">{report.target}</Badge>
                    <span className="text-body tabular-nums">可导入 {report.included_nodes} 个节点，遗漏 {report.excluded_nodes.length} 个</span>
                  </div>
                  <ul className="grid gap-1 text-body text-[var(--weir-ink-2)]">
                    {report.excluded_nodes.map((node, i) => <li key={`${node.name}-${i}`}>{node.name}：{node.reason}</li>)}
                    {report.affected_groups.map((group, i) => <li key={`${group.name}-${i}`}>分组「{group.name}」：{group.reason}</li>)}
                    {report.warnings.map((warning, i) => <li key={`warning-${i}`}>{warning.name}：{warning.reason}</li>)}
                    {report.affected_rules.map((rule, i) => <li key={`${rule.name ?? "rule"}-${i}`}>规则{rule.name ? `「${rule.name}」` : ""}：{rule.reason}</li>)}
                  </ul>
                </li>
              ))}
            </ul>
          </CardContent>
        </Card>
      )}
      <SubscriptionGuide items={[...new Set(importClients.map((c) => c.target))].map((target) => ({ title: importName, target, url: withTarget(d.url, target), unavailableReason: compatibility.find((report) => report.target === target)?.included_nodes === 0 ? "此格式没有兼容节点，请选择其他客户端或联系管理员。" : undefined }))} />
      <Card>
        <CardContent className="stack">
          <h2 className="text-base font-semibold tabular-nums">节点（{d.nodes.length}）</h2>
          {d.nodes.length === 0 ? (
            <State empty="暂无可用节点" />
          ) : (
            <ul className="grid gap-2 sm:grid-cols-2">
              {d.nodes.map((n, i) => (
                <li key={i} className="flex min-w-0 items-center justify-between gap-2">
                  <span className="min-w-0 truncate" title={n.name}>{n.name}</span>
                  <span className="actions shrink-0">
                    <Badge variant="soft" tone="neutral">{protocolNames[n.protocol] ?? n.protocol}</Badge>
                    {n.chain && <Badge variant="soft" tone="neutral">链式</Badge>}
                    {!n.available && <Badge variant="soft" tone="warn">暂不可用</Badge>}
                  </span>
                </li>
              ))}
            </ul>
          )}
        </CardContent>
      </Card>
    </main>
  );
}
