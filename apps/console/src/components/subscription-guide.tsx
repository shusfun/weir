import { useId, useState } from "react";
import { QRCodeSVG } from "qrcode.react";
import { ArrowUpRight, Monitor, Smartphone } from "lucide-react";
import { Badge, Button, Card, CardContent, ChoiceCard, CopyField, Dialog, DialogContent, DialogDescription, DialogFooter, DialogTitle, IconTile, Notice, SectionHeader, Segmented } from "@weir/ui";
import { importClients } from "../lib/import-clients";
import { subscriptionTargetLabel } from "../lib/distribution-view";
import { unixSeconds } from "../lib/models";
import { MaskedQR, maskURLHost, usePrivacy } from "../lib/privacy";

export type GuideSubscription = { id?: string; title: string; target: string; url: string; expiresAt?: number; unavailableReason?: string };
const devices = [["ios", "iPhone / iPad", "iOS"], ["android", "Android", "Android"], ["desktop", "电脑", "Windows · macOS · Linux"]] as const;
type Device = typeof devices[number][0];

// 导入只包装传入的地址；固定格式快照不能靠追加参数转成其他格式。
export function SubscriptionGuide({ items }: { items: GuideSubscription[] }) {
  const id = useId();
  const { masked } = usePrivacy();
  const [device, setDevice] = useState<Device>("ios");
  const [selected, setSelected] = useState("");
  const [qr, setQr] = useState<GuideSubscription | null>(null);
  const clients = importClients.filter((c) => items.some((i) => i.target === c.target) && (c.platforms === "全平台" || (device === "desktop" ? /Windows|macOS|Linux/.test(c.platforms) : c.platforms.includes(device === "ios" ? "iOS" : "Android"))));
  const client = clients.find((c) => c.name === selected) ?? clients[0];
  const compatible = client ? items.filter((i) => i.target === client.target) : items;
  const activeQR = qr && items.some((i) => (qr.id && i.id ? i.id === qr.id : i.url === qr.url)) ? qr : null;
  return <section className="subscription-guide" aria-labelledby={id} data-tour="subscription-guide">
    <div><p className="subscription-guide-eyebrow">开始使用</p><h2 id={id}>三步连接你的设备</h2><p className="subscription-guide-lead">选择设备和客户端，再添加订阅。配置由发布者提供。</p></div>
    <div className="subscription-guide-devices" role="group" aria-label="选择设备">
      {devices.map(([value, label, caption]) => <ChoiceCard key={value} selected={device === value} render={<button type="button" aria-pressed={device === value} />} onClick={() => { setDevice(value); setSelected(""); }}>
        <IconTile tone={device === value ? "accent" : "neutral"}>{value === "desktop" ? <Monitor /> : <Smartphone />}</IconTile><strong>{label}</strong><small>{caption}</small>
      </ChoiceCard>)}
    </div>
    <div className="subscription-guide-clients">
      <SectionHeader flush title="选择客户端" description="仅列出支持这些订阅格式的客户端。电脑选项包含不同桌面系统，请核对下方支持范围。" />
      {client ? <Segmented aria-label="选择客户端" value={client.name} onValueChange={setSelected} options={clients.map((c) => [c.name, c.name] as const)} /> : <Notice>当前没有适配此设备的一键导入方式，可下载配置或复制地址后手动添加。</Notice>}
      {client && <small>{client.name} · {client.platforms}</small>}
      {client?.target === "clash" && (
        <Notice tone="info">
          Clash / Mihomo 订阅为完整内联配置；FlClash 默认每 1440 分钟（24 小时）更新主配置并忽略 <code>Profile-Update-Interval</code>，可在客户端手动调小更新间隔。
        </Notice>
      )}
      {client?.target === "shadowrocket" && (
        <Notice tone="info">
          Shadowrocket 配置模式会自动导入完整代理分组与分流规则，并按分组自动更新节点。
        </Notice>
      )}
    </div>
    <div className="subscription-guide-results">
      {compatible.map((item) => {
        const expired = item.expiresAt != null && item.expiresAt * 1000 <= Date.now();
        const url = new URL(item.url, location.origin).href;
        return <Card key={item.id ?? item.url} size="lg"><CardContent className="subscription-guide-result">
          <SectionHeader flush title={item.title} description={item.expiresAt ? `有效期至 ${unixSeconds(item.expiresAt)}` : "选择客户端后添加订阅"} actions={<Badge variant="soft" tone={expired ? "warn" : "info"}>{expired ? "已到期" : subscriptionTargetLabel(item.target)}</Badge>} />
          {expired ? <Notice tone="warn">此订阅已到期，请联系发布者更新。</Notice> : item.unavailableReason ? <Notice tone="warn">{item.unavailableReason}</Notice> : <>
            <CopyField label="订阅地址" value={url} displayValue={maskURLHost(url, masked)} />
            <div className="subscription-guide-actions">
              {client && <Button className="whitespace-nowrap" render={<a href={client.href(url, item.title)} />}>导入 {client.name}<ArrowUpRight aria-hidden /></Button>}
              <Button className="whitespace-nowrap" variant={client ? "outline" : "default"} render={<a href={url} download />}>下载配置</Button>
              <Button className="whitespace-nowrap" variant="outline" onClick={() => setQr(item)}>二维码</Button>
            </div>
          </>}
        </CardContent></Card>;
      })}
    </div>
    <Notice>先安装所选客户端，再点导入；浏览器没有唤起客户端时，复制订阅地址到客户端手动添加。订阅地址包含访问凭据，请妥善保管。</Notice>
    <Dialog open={!!activeQR} onOpenChange={(open) => !open && setQr(null)}><DialogContent>
      <DialogTitle>订阅二维码</DialogTitle><DialogDescription>{activeQR?.title} · 使用客户端扫描添加</DialogDescription>
      {activeQR && (
        <div className="subscription-guide-qr">
          <MaskedQR masked={masked}>
            <QRCodeSVG value={new URL(activeQR.url, location.origin).href} size={193} title="订阅二维码" />
          </MaskedQR>
        </div>
      )}
      <DialogFooter><Button variant="outline" onClick={() => setQr(null)}>关闭</Button></DialogFooter>
    </DialogContent></Dialog>
  </section>;
}
