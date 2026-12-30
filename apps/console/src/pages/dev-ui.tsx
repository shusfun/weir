import { applyTheme, readTheme, ThemeControl, type ThemeMode } from "../theme";
// 动效样例页：只在开发环境注册（app.tsx 路由与 navigation.ts 菜单都在 import.meta.env.DEV 分支里），生产构建不包含。
// 在控制台外壳里打开（侧边栏「开发 → 动效样例」），主题切换用顶栏或页内样例的 ThemeToggle。
// 逐条展示 @weir/ui 的交互反馈、Wave 1B 18 项原语升级与新增样例，以及表单（校验、确认框、单选、折叠）的写法。
import { useEffect, useState, type ReactNode } from "react";
import {
  ActionButton,
  ActionGroup,
  Badge,
  BorderBeam,
  BouncyGroup,
  BreakdownBar,
  Button,
  ButtonGroup,
  BulkBar,
  Card,
  CardContent,
  CardFooter,
  CardHeader,
  CardStack,
  CardTitle,
  Carousel,
  CheckMark,
  Checkbox,
  CheckboxField,
  Chip,
  ChoiceCard,
  Collapsible,
  CopyButton,
  CopyField,
  DateTimePicker,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogTitle,
  DotCrowd,
  DotMatrix,
  DotPulse,
  DraftRecheck,
  Drawer,
  DrawerClose,
  DrawerContent,
  DrawerTrigger,
  DshFrame,
  Field,
  FilePicker,
  FlipCard,
  FlipCardToggle,
  FlowBoard,
  FolderGrid,
  FolderSlot,
  Form,
  FormGrid,
  FormSection,
  GlassFolder,
  GlobeBackground,
  HealthList,
  HealthStrip,
  InlineMorph,
  Input,
  InsightBanner,
  LaneMap,
  Menu,
  MenuCheckboxItem,
  MenuContent,
  MenuGroup,
  MenuItem,
  MenuLabel,
  MenuSeparator,
  MenuShortcut,
  MenuTrigger,
  MenuToggle,
  MetricStrip,
  MotionProvider,
  Notice,
  OptionRow,
  OrbitNotFound,
  OtpInput,
  PageHeader,
  PasswordInput,
  PhoneFrame,
  PipelineBoard,
  Popover,
  PopoverClose,
  PopoverContent,
  PopoverDescription,
  PopoverHeader,
  PopoverTitle,
  PopoverTrigger,
  PrivacyEyeIcon,
  Radio,
  RadioGroup,
  Readout,
  ResizableSplit,
  ScrollArea,
  SearchInput,
  SectionHeader,
  Segmented,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  SkeletonTable,
  Slider,
  Sparkline,
  SplitButton,
  Squircle,
  StackedTags,
  StatusLamp,
  SwitchField,
  SwitchGroup,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
  Tabs,
  TabsList,
  TabsPanel,
  TabsTab,
  TextLink,
  ThemeIcon,
  ThemeToggle,
  Ticket,
  Timeline,
  TimelineItem,
  Tooltip,
  TooltipProvider,
  TraceSheet,
  TrafficRing,
  TrafficUsage,
  VersionCell,
  useBurst,
  useConfirm,
  useMotionTier,
  usePrompt,
  useToast,
  type ActionState,
  type BouncyGroupItem,
  type LampTone,
} from "@weir/ui";
import { Sparkles } from "lucide-react";
import { QRCodeSVG } from "qrcode.react";
import { ObjectContext } from "../components/object-context";
import { buildObjectContextDemo, type ObjectContextDemoScenario } from "../lib/object-context-demo";
import { ComboboxDemo } from "./dev-ui-combobox";

function Demo({ index, title, description, children }: { index: number; title: string; description: string; children: ReactNode }) {
  return (
    <Card>
      <CardContent className="stack">
        <SectionHeader title={`${index}. ${title}`} description={description} />
        {children}
      </CardContent>
    </Card>
  );
}

const rows = [
  { name: "东京 01", proto: "VLESS · REALITY", used: "12.4 GB" },
  { name: "香港 02", proto: "Hysteria2", used: "3.1 GB" },
  { name: "新加坡 03", proto: "Trojan · WS", used: "860 MB" },
];

const photos = ["#2f4bd0", "#30a46c", "#e5484d", "#f5a524", "#8e4ec6"].map((color, i) => (
  <svg key={color} viewBox="0 0 400 260" role="img" aria-label={`示例照片 ${i + 1}`}>
    <defs>
      <linearGradient id={`photo-${i}`} x1="0" y1="0" x2="1" y2="1">
        <stop offset="0" stopColor={color} />
        <stop offset="1" stopColor="#111318" />
      </linearGradient>
    </defs>
    <rect width="400" height="260" fill={`url(#photo-${i})`} />
    <circle cx={90 + i * 50} cy="90" r="34" fill="rgb(255 255 255 / 0.35)" />
    <path d="M0 220 L120 140 L210 200 L290 120 L400 210 L400 260 L0 260 Z" fill="rgb(0 0 0 / 0.35)" />
    <text x="24" y="240" fill="#fff" fontSize="20" fontWeight="600">照片 {i + 1}</text>
  </svg>
));

const cards = ["订阅源", "手动节点", "订阅组", "分发", "公开页"].map((name, i) => ({ id: i, name }));

function LongDialogForm({ onContinue }: { onContinue: () => void }) {
  return <Form onSubmit={onContinue}>
    <Button variant="outline" onClick={onContinue}>打开二级弹窗</Button>
    {Array.from({ length: 18 }, (_, i) => <Field key={i} label={`示例字段 ${i + 1}`}><Input defaultValue={`内容 ${i + 1}`} /></Field>)}
    <ScrollArea orientation="both" gutter="stable" className="h-[calc(var(--weir-gap-41)*3)]">
      <div className="w-max whitespace-pre p-[var(--weir-space-2)] font-mono">{Array.from({ length: 12 }, (_, i) => `示例 ${i + 1}：${"横向内容 ".repeat(20)}`).join("\n")}</div>
    </ScrollArea>
    <DialogFooter><Button type="submit">检查并继续</Button></DialogFooter>
  </Form>;
}

export function DevUiPage() {
  const toast = useToast();
  const burst = useBurst();
  const [checked, setChecked] = useState(true);
  const [switchA, setSwitchA] = useState(true);
  const [switchB, setSwitchB] = useState(false);
  const [choice, setChoice] = useState(0);
  const [replay, setReplay] = useState(0);
  const [originDemo, setOriginDemo] = useState(false);
  const [volume, setVolume] = useState(40);
  const [amount, setAmount] = useState(1280);
  const [loading, setLoading] = useState(true);
  const [menu, setMenu] = useState(false);
  const [privacyMasked, setPrivacyMasked] = useState(false);
  const [dialog, setDialog] = useState(false);
  const [longDialog, setLongDialog] = useState(false);
  const [nestedDialog, setNestedDialog] = useState(false);

  return (
    <>
    <GlobeBackground
      nodes={[
        { id: "sh", lat: 31.2, lon: 121.5, tone: "ok", label: "样例 A" },
        { id: "sg", lat: 1.35, lon: 103.82, tone: "info", label: "样例 B" },
        { id: "la", lat: 34.05, lon: -118.2, tone: "bad", label: "样例 C" },
        { id: "gap", lat: Number.NaN, lon: 139.7, tone: "unknown" },
      ]}
      links={[{ from: "sh", to: "sg", tone: "info" }, { from: "sh", to: "la", tone: "warn" }]}
    />
    <div className="weir-above-globe stack">
        <ThemeControl />
      <PageHeader title="动效样例" description="@weir/ui 的交互反馈。右下角地球用的是样例坐标，不是线上节点；登录页不要传入真实节点。手机宽度不渲染地球。" />
      <Card variant="inset"><CardHeader title="公共卡片标题" description="标题和说明共用边线，操作区独立。" actions={<Button variant="outline">操作</Button>} /><CardContent className="stack"><ActionGroup><Button>主要操作</Button><CopyButton variant="outline" value="Weir UI">复制示例</CopyButton><Button variant="ghost">次要操作</Button></ActionGroup><ActionGroup><Badge>强调标签</Badge><Badge variant="soft" tone="neutral">中性标签</Badge></ActionGroup></CardContent></Card>
        <Card size="lg">
          <CardHeader><CardTitle>大号卡片对齐</CardTitle></CardHeader>
          <CardContent>标题、正文与底栏共用横向内边距。</CardContent>
          <CardFooter><Button variant="outline">底栏操作</Button></CardFooter>
        </Card>
        <div className="grid gap-4 lg:grid-cols-2">
          <Demo index={1} title="按压回弹" description="按下下沉并缩小，松手冲过原位再落回。">
            <ActionGroup>
              <Button>主操作</Button>
              <Button variant="outline">次要操作</Button>
              <Button variant="ghost">幽灵键</Button>
              <Button variant="secondary">已选中</Button>
              {(["xs", "sm", "default", "lg"] as const).map(size => <Button key={size} size={size} variant="outline">{size}</Button>)}
              {(["icon-xs", "icon-sm", "icon", "icon-lg"] as const).map(size => <Button key={size} size={size} variant="outline" aria-label={size}><Sparkles /></Button>)}
              <Button busy={loading} busyText="正在保存" onClick={() => setLoading(true)}>保存设置</Button>
              <Button variant="link" onClick={() => setLoading(v => !v)}>切换忙碌状态</Button>
            </ActionGroup>
          </Demo>
          <Demo index={2} title="弹性开关" description="按住拨钮横向拉长；切换时行进中保持拉长，落位压回原宽。">
            <div className="flex flex-wrap gap-x-6">
              <SwitchField label="默认尺寸" checked={switchA} onCheckedChange={setSwitchA} />
              <SwitchField label="小尺寸" size="sm" checked={switchB} onCheckedChange={setSwitchB} />
            </div>
          </Demo>

          <Demo index={3} title="按压反馈" description="按下缩到 0.97 并叠一层填充色，松手按弹簧回弹；减少动态效果时只变颜色。">
            <Button size="lg" className="w-full">
              大面积主操作
            </Button>
            <div className="grid gap-3 sm:grid-cols-2">
              {["SQLite 单机", "PostgreSQL + Redis"].map((name, i) => (
                <ChoiceCard key={name} selected={choice === i} render={<button type="button" />} onClick={() => setChoice(i)} className="text-left">
                  <strong>{name}</strong>
                  <small className="text-[var(--weir-ink-3)]">点击卡片任意位置</small>
                </ChoiceCard>
              ))}
            </div>
            <OptionRow>
              <Checkbox defaultChecked />
              <span>
                <strong>勾选行</strong>
                <small className="text-[var(--weir-ink-3)]">整行可点，按下叠填充色</small>
              </span>
            </OptionRow>
          </Demo>

          <Demo index={4} title="点击爆散" description="只留给关键的那一下，例如安装完成。">
            <Button onClick={(e) => burst(e.nativeEvent)}>
              <Sparkles />
              完成关键操作
            </Button>
          </Demo>

          <Demo index={5} title="成功勾选" description="对勾沿路径一笔画出；首屏已勾选的直接显示。复制：复制图标缩小淡出、对勾放大并描绘。">
            <CopyField label="订阅地址" value="https://example.com/sub/demo" />
            <div className="actions">
              <CopyButton variant="outline" value="weir">复制示例文本</CopyButton>
              <CopyButton value="weir" aria-label="复制示例文本" />
              <CheckboxField label="复选框" checked={checked} onCheckedChange={setChecked} />
              <Button variant="outline" onClick={() => toast("已保存", { description: "配置已下发到 3 台 VPS。" })}>成功提示</Button>
            </div>
            <div className="actions">
              <span className="text-[var(--weir-ok)] [&>svg]:size-10">
                <CheckMark key={replay} circle />
              </span>
              <Button variant="ghost" size="sm" onClick={() => setReplay((v) => v + 1)}>重播</Button>
            </div>
          </Demo>

          <Demo index={6} title="液态滑块" description="填充、滑钮、数值同频移动；拖动时直接跟手。">
            <div className="pt-8">
              <Slider aria-label="音量" value={volume} onValueChange={(v) => setVolume(v as number)} />
            </div>
            <div className="actions">
              <Button variant="outline" size="sm" onClick={() => setVolume(10)}>10</Button>
              <Button variant="outline" size="sm" onClick={() => setVolume(90)}>90</Button>
            </div>
          </Demo>

          <Demo index={7} title="数字滚动" description="所有位同时出发、同时慢慢停下。">
            <Readout label="本月流量" value={amount} unit="GB" framed />
            <div className="actions">
              <Button variant="outline" size="sm" onClick={() => setAmount((v) => v + Math.ceil(Math.random() * 400))}>增加</Button>
              <Button variant="outline" size="sm" onClick={() => setAmount((v) => Math.max(0, v - Math.ceil(Math.random() * 400)))}>减少</Button>
            </div>
          </Demo>

          <Demo index={8} title="骨架落位" description="骨架在真实表格里，行高与数据一致，切换时不跳。">
            <Button variant="outline" size="sm" className="self-start" onClick={() => setLoading((v) => !v)}>
              {loading ? "显示数据" : "显示骨架"}
            </Button>
            {loading ? (
              <SkeletonTable columns={["节点", "协议", "用量"]} rows={3} />
            ) : (
              <Card>
                <CardContent>
                  <Table>
                    <TableHeader>
                      <TableRow>
                        <TableHead>节点</TableHead>
                        <TableHead>协议</TableHead>
                        <TableHead>用量</TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {rows.map((r) => (
                        <TableRow key={r.name}>
                          <TableCell>{r.name}</TableCell>
                          <TableCell>{r.proto}</TableCell>
                          <TableCell>{r.used}</TableCell>
                        </TableRow>
                      ))}
                    </TableBody>
                  </Table>
                </CardContent>
              </Card>
            )}
          </Demo>

          <Demo index={9} title="卡片翻面" description="两面各自藏好背面；背向的一面不可聚焦。">
            <FlipCard
              front={
                <div className="weir-panel stack p-5">
                  <strong>订阅地址</strong>
                  <small className="text-[var(--weir-ink-3)]">翻到背面查看二维码说明</small>
                  <FlipCardToggle className="justify-self-start">查看背面</FlipCardToggle>
                </div>
              }
              back={
                <div className="weir-panel stack p-5">
                  <strong>二维码</strong>
                  <small className="text-[var(--weir-ink-3)]">用客户端扫码导入，地址只显示一次。</small>
                  <FlipCardToggle className="justify-self-start">返回正面</FlipCardToggle>
                </div>
              }
            />
          </Demo>

          <Demo index={10} title="汉堡变叉与隐私眼" description="单个 SVG 沿同一路径拓扑连续形变；省电与减少动态效果时直接切换。">
            <div className="actions">
              <Button variant="outline" size="icon" aria-label={menu ? "关闭菜单" : "打开菜单"} aria-expanded={menu} onClick={() => setMenu((v) => !v)}>
                <MenuToggle open={menu} />
              </Button>
              <Button
                variant="outline"
                size="icon"
                aria-label={privacyMasked ? "取消隐私遮罩" : "开启隐私遮罩"}
                aria-pressed={privacyMasked}
                onClick={() => setPrivacyMasked((v) => !v)}
              >
                <PrivacyEyeIcon masked={privacyMasked} />
              </Button>
              <Badge variant="soft" tone="neutral">{privacyMasked ? "已遮罩（闭眼）" : "明文（睁眼）"}</Badge>
              <small className="text-[var(--weir-ink-3)]">移动端导航与全局隐私模式共用这两枚连续形变图标。</small>
            </div>
          </Demo>

          <Demo index={11} title="卡片抽走" description="拖走顶卡或按方向键；后面的卡露出边缘并依次补位。">
            <CardStack
              items={cards}
              getKey={(c) => c.id}
              label="功能卡片"
              renderItem={(c) => (
                <div className="stack p-5">
                  <strong>{c.name}</strong>
                  <small className="text-[var(--weir-ink-3)]">向左或向右拖动，甩出即可切到下一张。</small>
                </div>
              )}
            />
          </Demo>

          <Demo index={12} title="底部抽屉" description="升到位后停顿一拍，内容再落稳；可下滑关闭。窄屏下普通弹窗也从底部升起。">
            <div className="actions">
              <Drawer>
                <DrawerTrigger render={<Button variant="outline" />}>打开底部抽屉</DrawerTrigger>
                <DrawerContent
                  title="分享订阅组"
                  description="拖动顶部把手向下滑即可关闭。"
                  footer={<DrawerClose render={<Button />}>完成</DrawerClose>}
                >
                  <p className="text-[var(--weir-ink-2)]">匿名访客通过分享链接只能看到订阅组内的节点，不包含用户账号信息。</p>
                </DrawerContent>
              </Drawer>
              <Button variant="outline" onClick={() => setDialog(true)}>打开普通弹窗</Button>
              <Button variant="outline" onClick={() => setLongDialog(true)}>打开长表单弹窗</Button>
            </div>
            <Dialog open={longDialog} onOpenChange={setLongDialog}>
              <DialogContent size="lg">
                <DialogTitle>长表单与固定底栏</DialogTitle>
                <DialogDescription>正文独立滚动，轨道与字段、焦点环分别占位。</DialogDescription>
                <LongDialogForm onContinue={() => setNestedDialog(true)} />
                <Dialog open={nestedDialog} onOpenChange={setNestedDialog}>
                  <DialogContent><DialogTitle>二级确认</DialogTitle><DialogDescription>关闭后回到长表单原来的滚动位置。</DialogDescription><DialogFooter><Button onClick={() => setNestedDialog(false)}>返回表单</Button></DialogFooter></DialogContent>
                </Dialog>
              </DialogContent>
            </Dialog>
            <Dialog open={dialog} onOpenChange={setDialog}>
              <DialogContent>
                <DialogTitle>普通弹窗</DialogTitle>
                <DialogDescription>宽度 640px 以下改为底部呈现，接口和焦点行为不变。</DialogDescription>
                <DialogFooter>
                  <Button variant="outline" onClick={() => setDialog(false)}>关闭</Button>
                </DialogFooter>
              </DialogContent>
            </Dialog>
          </Demo>

          <Demo index={13} title="照片跟手" description="拖动时照片跟着手指转起来，松手按速度吸附到最近一张。">
            <Carousel slides={photos} label="示例照片" />
          </Demo>

          <Demo index={14} title="从点击处展开" description="标签键、分体按钮按下缩放并叠填充；点开的弹窗从按下的位置展开、收回到那里。">
            <div className="flex flex-wrap gap-2">
              <Chip tone="ok" meta="在线" onClick={() => setOriginDemo(true)}>VLESS + REALITY</Chip>
              <Chip tone="bad" meta="连不上" onClick={() => setOriginDemo(true)}>Hysteria2</Chip>
              <Chip add onClick={() => setOriginDemo(true)}>＋ 协议</Chip>
            </div>
            <SplitButton
              main={<CopyButton size="sm" variant="outline" value="https://example.com/sub/demo">复制</CopyButton>}
              items={[{ label: "二维码", onSelect: () => setOriginDemo(true) }, "separator", { label: "删除", danger: true, onSelect: () => toast("已删除") }]}
            />
            <Dialog open={originDemo} onOpenChange={setOriginDemo}>
              <DialogContent size="sm">
                <DialogTitle>从这里展开</DialogTitle>
                <DialogDescription>关闭时收回到刚才按下的位置。</DialogDescription>
              </DialogContent>
            </Dialog>
          </Demo>
        </div>
        <FormDemo />
        <MaterialDemos />
        <Wave1BDemos />
        <ComboboxDemo />
    </div>
    </>
  );
}

// 样例坐标不是线上节点。登录页不要把真实节点传给 GlobeBackground。
function MaterialDemos() {
  const toast = useToast();
  const tier = useMotionTier();
  const [picked, setPicked] = useState("甲");
  const [selectedLane, setSelectedLane] = useState<string | null>("1");
  const [dsh, setDsh] = useState(false);
  const [trace, setTrace] = useState(false);
  const [folder, setFolder] = useState<string | null>(null);
  const [ticketMasked, setTicketMasked] = useState(true);
  useEffect(() => {
    const prev = document.documentElement.dataset.motion;
    return () => {
      if (prev == null) delete document.documentElement.dataset.motion;
      else document.documentElement.dataset.motion = prev;
    };
  }, []);
  function setTier(next: "full" | "balanced" | "lite" | "system") {
    if (next === "system") delete document.documentElement.dataset.motion;
    else document.documentElement.dataset.motion = next;
  }
  return (
    <div className="grid gap-[var(--weir-space-4)] lg:grid-cols-2">
      <Demo index={16} title="动效档位" description="当前档位来自 useMotionTier。省电档停掉持续动画。离开本页会还原原来的档位。">
        <p className="m-0 text-body">当前：{tier}</p>
        <div className="actions">
          {(["full", "balanced", "lite", "system"] as const).map((name) => (
            <Button key={name} type="button" variant="outline" size="sm" onClick={() => setTier(name)}>{name === "system" ? "跟随系统" : name}</Button>
          ))}
        </div>
        <MotionProvider tier="lite">
          <p className="m-0 text-meta text-[var(--weir-ink-3)]">子树覆盖为省电，不影响上面的读数。</p>
          <TierEcho />
        </MotionProvider>
      </Demo>

      <Demo index={17} title="关键指标与走势" description="缺数显示未知，走势断开处不连成 0。有效点少于 3 个时显示样本不足。入场描线只在极致档。">
        <MetricStrip items={[
          { label: "在线", value: 2, unit: "台", delta: { text: "1", direction: "up", better: "up" } },
          { label: "24 小时重启", value: null, unit: "次", delta: null },
          { label: "待确认", value: 1, caption: "草稿" },
        ]} />
        <div className="actions">
          <Sparkline label="样例延迟" tone="info" values={[12, 18, null, 9, 14, 11]} />
          <Sparkline label="少于三点" tone="warn" values={[12, 18]} />
          <Sparkline label="没有样本" values={null} />
        </div>
        <div className="stack-tight">
          <BreakdownBar
            segments={[
              { key: "direct", label: "直连代理", shortLabel: "直连", tone: "accent", value: "12.4 GiB", pct: 62, widthPct: 62 },
              { key: "relay", label: "中转落地", shortLabel: "中转", tone: "ok", value: "5.2 GiB", pct: 26, widthPct: 26 },
              { key: "non_proxy", label: "非代理流量", shortLabel: "非代理", tone: "warn", value: "2.4 GiB", pct: 12, widthPct: 12 },
            ]}
          />
          <BreakdownBar
            segments={[
              { key: "direct", label: "直连代理", shortLabel: "直连", tone: "accent", value: "8.0 GiB", pct: 80, widthPct: 80 },
              { key: "relay", label: "中转落地", shortLabel: "中转", tone: "ok", value: null, pct: null, widthPct: 0 },
              { key: "non_proxy", label: "非代理流量", shortLabel: "非代理", tone: "neutral", value: "2.0 GiB", pct: 20, widthPct: 20 },
            ]}
            note="部分分类尚未上报，缺失项显示「未知」。"
          />
        </div>
      </Demo>

      <Demo index={18} title="点阵与群像" description="悬停能看到是谁。点一下定位到下面的名字。流量未知不用 0 代替。">
        <DotMatrix label="本月额度" value={13} max={21} valueText="11.8 GiB / 100 GiB" />
        <DotMatrix label="昨日流量" value={null} max={null} />
        <HealthStrip buckets={["ok", "ok", "ok", "degraded", "ok", "ok", "down", "ok", "ok", "ok", "ok", "ok", "unknown", "unknown", "ok", "ok", "ok", "ok", "ok", "ok", "ok", "ok", "ok", "ok"]} />
        <HealthStrip label="无记录健康条" buckets={null} />
        <DotCrowd
          members={[
            { id: "甲", name: "甲", weight: 0.8, tone: "ok" },
            { id: "乙", name: "乙", weight: 0.2, tone: "warn" },
            { id: "丙", name: "丙", weight: null, tone: "unknown" },
          ]}
          onSelect={setPicked}
        />
        <p className="m-0 text-body">当前定位：{picked}</p>
        <div className="stack-tight" aria-label="状态灯尺寸与状态对照">
          <span className="text-meta text-[var(--weir-ink-3)]">状态灯（各尺寸 × 各状态，含 off 与 unknown 对比）</span>
          {(
            [
              { label: "sm", size: "sm" },
              { label: "默认", size: undefined },
              { label: "lg", size: "lg" },
            ] as const
          ).map(({ label, size }) => (
            <div key={label} className="flex flex-wrap items-center gap-[var(--weir-gap-13)]">
              <span className="w-8 text-fine text-[var(--weir-ink-3)]">{label}</span>
              {(["ok", "warn", "bad", "info", "active", "idle", "off", "unknown"] as LampTone[]).map((tone) => (
                <span key={tone} className="inline-flex items-center gap-[var(--weir-gap-5)] text-fine text-[var(--weir-ink-2)]">
                  <StatusLamp tone={tone} size={size} label={`${label} ${tone}`} />
                  {tone}
                </span>
              ))}
            </div>
          ))}
        </div>
      </Demo>

      <Demo index={19} title="玻璃文件夹与超椭圆" description="新增卡片与文件夹同宽同高。打开与收起回到同一锚点，可连续反向点击或按 Escape。省电档在前盖上静态高亮，键盘保留焦点环。">
        <FolderGrid expandedId={folder} onExpandedChange={setFolder} items={["甲", "乙"].map(id => ({ id, label: id, folder: open => <GlassFolder name={`文件夹 ${id}`} observations={false} expanded={open} controls={`folder-content-${id}`} files={[]} onClick={() => setFolder(open ? null : id)} />, content: <Notice>文件夹 {id} 的内容。点击收起图标回到原位。</Notice> }))}><FolderSlot title="添加 VPS" caption="用 SSH 一次装好" onClick={() => toast("打开添加 VPS")} /></FolderGrid>
        <GlassFolder
          name="样例 VPS"
          address={null}
          status={{ tone: "bad", text: "DNS 被污染" }}
          headEnd={<StackedTags interactive={false} items={[{ label: "VLESS", tone: "info" }, { label: "REALITY", tone: "ok" }, "Hysteria2", "Trojan"]} maxVisible={2} />}
          cpu={22}
          traffic={{ percent: 84, text: "840 GB / 1 TB", caption: "周期流量" }}
          caption="CPU 22% · 2 个节点"
          metric={null}
          metricUnit="ms"
          metricLabel="国内延迟"
          files={[{ id: "a", title: "VLESS", meta: "43512", tone: "ok" }, { id: "b", chained: true, kind: "中转 ⇢", title: "Shadowsocks", meta: "→ 另一台", tone: "ok" }]}
          onClick={() => toast("打开样例详情")}
        />
        <GlassFolder name="另一台" hue={1} address="203.0.113.9" cpu={null} traffic={{ percent: null, caption: "周期流量" }} caption="CPU 未知 · 0 个节点" files={[]} />
        <Squircle path className="px-[var(--weir-space-4)] py-[var(--weir-space-3)]">
          <strong>路径超椭圆</strong>
          <p className="m-0 text-meta text-[var(--weir-ink-3)]">描边和投影跟着路径。</p>
        </Squircle>
      </Demo>

      <Demo index={20} title="时间线与洞察" description="重启用故障色，AI 判断用强调色。缺记录不写成正常。">
        <InsightBanner
          title="样例节点的证书快要到期"
          confidence={null}
          progress="已交给 dsh"
          more={1}
          trace={<TextLink render={<a href="#trace" />}>trace</TextLink>}
          action={<Button size="sm" variant="outline" onClick={() => toast("查看草稿")}>查看草稿</Button>}
        />
        <Notice tone="insight">短洞察也可以用 Notice 的 insight。</Notice>
        <Timeline>
          <TimelineItem time="09:41:02" tone="restart" title="内核整进程重启" description="配置版本 18 · 证书轮换" tags="断开 2 条" trace={<TextLink render={<a href="#trace" />}>trace</TextLink>} />
          <TimelineItem time={null} tone="ai" title="模型判断不需要改" description="置信度未知" />
          <TimelineItem time="10:02:11" tone="hot" title="热更新，未重启" />
        </Timeline>
      </Demo>

      <Demo index={21} title="体检与 dsh 外框" description="外框可以拖、改大小、缩成胶囊，缩小期间内容保活不卸载。">
        <HealthList items={[
          { id: "dns", name: "系统 DNS", status: "ok", label: "实测通过" },
          { id: "cert", name: "证书", status: "warn", label: "9 天后到期", onHandle: () => toast("去处理证书") },
          { id: "cpu", name: "宿主机 CPU", status: null, label: null },
        ]} />
        <div className="grid gap-3 sm:grid-cols-3">{[{ used: 0, quota: 100 }, { used: 95, quota: 100 }, { used: 120, quota: 100 }, { used: null, quota: null }, { used: 1, quota: 0 }, { used: 5, quota: 0, unlimited: true }].map((v, i) => <TrafficUsage key={i} {...v} />)}</div>
        <TrafficRing used={40.1 * 2 ** 30} quota={42 * 2 ** 30} />
        <Button type="button" variant="outline" onClick={() => setDsh(true)}>打开 dsh 外框</Button>
        {dsh && (
          <DshFrame pageLabel={null} draftCount={1} ready={false} progress={null} onClose={() => setDsh(false)} steps={[
            { label: "下载 dsh", status: "done" },
            { label: "等它启动", status: "current", caption: "已等 7 秒" },
            { label: "填写 API Key", status: "upcoming" },
          ]}>
            <p className="m-0 text-[var(--weir-ink-3)]">这里只留给 dsh 自己的界面。</p>
          </DshFrame>
        )}
      </Demo>

      <Demo index={22} title="画板部件" description="流水线、轨道、票据、预览框、批量条和版本格。样例只在这一页。">
        <FlowBoard label="样例步骤条" steps={[{ label: "模型判断", value: "96%", status: "complete" }, { label: "你确认", value: "待确认", status: "current" }]} />
        <PipelineBoard
          label="样例流水线"
          steps={[
            { name: "订阅源", value: 2, note: "刷新正常", status: "ok", active: true, onSelect: () => toast("已切到订阅源") },
            { name: "处理链", value: 3, note: "1 项待核对", status: "warn", onSelect: () => toast("已切到处理链") },
            { name: "拉取任务", value: 1, note: "正在同步", status: "running", onSelect: () => toast("已切到拉取任务") },
            { name: "订阅检查", value: 2, note: "1 条未通过", status: "bad", onSelect: () => toast("已切到订阅检查") },
            { name: "订阅组", value: null, note: "数量未知", status: "unknown", onSelect: () => toast("已切到订阅组") },
          ]}
        />
        <LaneMap
          label="样例轨道"
          selectedId={selectedLane}
          onSelect={(id) => { setSelectedLane(id); toast(`已选中轨道 #${id}`); }}
          lanes={[
            { id: "1", from: "OpenAI 规则", to: "美西家宽" },
            { id: "2", from: "流媒体规则", to: "香港直出" },
          ]}
        />
        <div className="actions">
          <Button type="button" variant="outline" size="sm" onClick={() => setTicketMasked((v) => !v)}>
            <PrivacyEyeIcon masked={ticketMasked} />
            {ticketMasked ? "取消票据二维码遮罩" : "恢复票据二维码遮罩"}
          </Button>
        </div>
        <div className="stack" role="group" aria-label="样例票据">
          <Ticket
            name="样例主力链接"
            meta="示范用户 · 长期有效 · 2 个节点"
            url={ticketMasked ? "https://•••.•••/sub/••••••••" : "https://example.com/sub/demo-token"}
            last="12:30"
            tone="ok"
            days={["ok", "ok", "warn", "ok", "ok"]}
            note="最近 21 天的拉取 · 点击二维码先揭开遮罩再放大"
            qr={<QRCodeSVG value="https://example.com/sub/demo-token" size={77} bgColor="transparent" fgColor="currentColor" title="样例订阅二维码" />}
            qrZoomTitle="样例扫码导入"
            qrMask={ticketMasked}
            tools={
              <ButtonGroup attached>
                <Button type="button" size="xs" variant="outline" onClick={() => toast("导出 Clash 配置")}>Clash</Button>
                <Button type="button" size="xs" variant="outline" onClick={() => toast("导出 Loon 配置")}>Loon</Button>
              </ButtonGroup>
            }
            footer={
              <Collapsible title="凭据明细">
                <span className="text-fine text-[var(--weir-ink-2)]">VLESS · REALITY · 端口 443</span>
              </Collapsible>
            }
          />
          <Ticket name="已停用样例链接" meta="使用者未知" url={null} disabled note="近 24 小时拉取未知" />
        </div>
        <PhoneFrame title="样例预览" fallback={<p>没有公开地址</p>} />
        <BulkBar count={2}><Button size="sm" variant="outline">样例操作</Button></BulkBar>
        <p className="m-0">版本 <VersionCell version="" /> / <VersionCell version={null} /></p>
        <DraftRecheck blocked detail="样例：只有真的拦下才在业务页出现。" />
        <Button type="button" variant="outline" onClick={() => setTrace(true)}>打开断线侧栏</Button>
        <TraceSheet
          open={trace}
          onOpenChange={setTrace}
          description="样例 VPS · 采集于 2026/11/20 12:38:17 · 不完整（仅保留 VPS 近期本地记录）"
          footer={
            <>
              <Button type="button" variant="outline" onClick={() => toast("已复制 trace_id")}>复制 trace</Button>
              <Button type="button" onClick={() => toast("导出诊断包（样例）")}>导出诊断包</Button>
            </>
          }
        >
          <Timeline>
            <TimelineItem time="2026/11/20 11:46:41" tone="fail" title="执行任务 · 失败" description="VPS 网络请求 · 查询发布版本失败" tags={<><span>用时 8535 ms</span><Badge variant="soft" tone="neutral">release_query_failed</Badge></>} />
            <TimelineItem time={null} tone="unknown" title="环节未知" />
          </Timeline>
        </TraceSheet>
      </Demo>
    </div>
  );
}

function TierEcho() {
  const tier = useMotionTier();
  return <p className="m-0 text-body">子树档位：{tier}</p>;
}

// 表单样例：必填 / 格式 / 跨字段规则在字段下方提示；邮箱填 taken@example.com 模拟服务端返回的字段错误。
function FormDemo() {
  const toast = useToast();
  const confirm = useConfirm();
  const prompt = usePrompt();
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [repeat, setRepeat] = useState("");
  const [region, setRegion] = useState("");
  const [plan, setPlan] = useState("basic");
  const [notify, setNotify] = useState(true);
  const [agree, setAgree] = useState(false);
  const [errors, setErrors] = useState<Record<string, string>>();
  return (
    <Demo index={15} title="表单校验" description="参照 Element Plus：必填项带红色 *，失焦校验，出错后随输入实时更新；提交时聚焦第一个错误。错误行预留空间，不推动布局。">
      <Form
        errors={errors}
        onSubmit={() => {
          if (email === "taken@example.com") return setErrors({ email: "该邮箱已被使用。" });
          setErrors(undefined);
          toast("校验通过", { tone: "ok" });
        }}
      >
        <FormGrid>
          <Field label="邮箱" name="email" hint="填 taken@example.com 试试服务端错误。">
            <Input type="email" required value={email} onChange={(e) => setEmail(e.target.value)} />
          </Field>
          <Field label="地区">
            <Select required value={region} onValueChange={(v) => setRegion(String(v ?? ""))}>
              <SelectTrigger><SelectValue>{region || "请选择"}</SelectValue></SelectTrigger>
              <SelectContent>
                {["东京", "香港", "新加坡"].map((r) => <SelectItem key={r} value={r}>{r}</SelectItem>)}
              </SelectContent>
            </Select>
          </Field>
          <Field label="密码" hint="至少 6 位。">
            <PasswordInput required minLength={6} autoComplete="new-password" value={password} onChange={(e) => setPassword(e.target.value)} />
          </Field>
          <Field label="确认密码" customError={repeat && repeat !== password ? "两次输入的密码不一致" : ""}>
            <PasswordInput required autoComplete="new-password" value={repeat} onChange={(e) => setRepeat(e.target.value)} />
          </Field>
        </FormGrid>
        <FormSection title="窄屏双列（mobileCols={2}）" description="在 390px 窄屏下也保持两列，适合短数字输入。">
          <FormGrid mobileCols={2}>
            <Field label="每小时上限" hint="1–10 次">
              <Input type="number" inputMode="numeric" defaultValue="3" />
            </Field>
            <Field label="冷却时间" hint="5–1440 分钟">
              <Input type="number" inputMode="numeric" defaultValue="30" />
            </Field>
          </FormGrid>
        </FormSection>
        <FormSection title="偏好与协议">
          <RadioGroup aria-label="套餐" className="flex flex-wrap gap-4" value={plan} onValueChange={(v) => setPlan(String(v))}>
            {[["basic", "基础"], ["pro", "专业"], ["team", "团队"]].map(([v, n]) => (
              <label key={v} className="weir-press-fill flex min-h-11 items-center gap-3 rounded-[var(--weir-radius-sm)] px-2 text-body"><Radio value={v} />{n}</label>
            ))}
          </RadioGroup>
          <SwitchGroup>
            <SwitchField placement="end" label="接收通知" description="开关与说明整行可点，SwitchGroup 提供凹面分组。" checked={notify} onCheckedChange={setNotify} />
          </SwitchGroup>
          <Field customError={agree ? "" : "请先阅读并同意"}>
            <CheckboxField label="我已阅读使用说明" checked={agree} onCheckedChange={setAgree} />
          </Field>
        </FormSection>
        <Collapsible title="高级选项">
          <Notice>折叠区内容。展开 / 收起有高度过渡。</Notice>
        </Collapsible>
        <Collapsible variant="section" title="分区折叠" summary="状态未知 · 等待有效观测">
          <p>整行展开，标题与正文对齐。长摘要省略，完整说明放在正文中；省电档直接切换。</p>
          <ActionGroup wrap={false}>
            <Button type="button" variant="outline" onClick={() => toast("已打开设置样例")}>设置</Button>
            <Button type="button" variant="outline" onClick={() => toast("已打开详情样例")}>详情</Button>
          </ActionGroup>
        </Collapsible>
        <div className="actions">
          <Button type="submit">提交</Button>
          <Button type="button" variant="outline" onClick={async () => toast((await confirm({ title: "删除这个节点？", description: "使用它的订阅会立即失效。", confirmText: "删除", tone: "danger" })) ? "已确认" : "已取消")}>确认框</Button>
          <Button
            type="button"
            variant="outline"
            onClick={async () =>
              toast(
                (await confirm({
                  title: "修改「东京-1 VLESS」的端口？",
                  description: "端口变了，Xray 必须重启一次：",
                  impact: [
                    { label: "会断开的连接", value: "6 条（3 个用户）", tone: "warn" },
                    { label: "影响的节点", value: "东京-1 上的 3 个" },
                    { label: "客户端要做的", value: "更新订阅" },
                  ],
                  confirmText: "修改并重启",
                  tone: "danger",
                }))
                  ? "已确认"
                  : "已取消",
              )
            }
          >
            高影响确认框
          </Button>
          <Button type="button" variant="outline" onClick={async () => { const v = await prompt({ title: "重命名分组", label: "新分组名", defaultValue: "香港", required: true }); toast(v === null ? "已取消" : "新名称：" + v); }}>输入框</Button>
        </div>
      </Form>
    </Demo>
  );
}

const initialBouncyItems: BouncyGroupItem[] = [
  { id: "d1", tone: "info", title: "dsh 起草完成：Tokyo-01 证书自动续签策略", description: "影响 1 台 VPS，可展开后确认或逐条清除。", meta: "2 分钟前" },
  { id: "d2", tone: "warn", title: "节点端口 443 检测到高频探测", description: "建议切换至 REALITY 备用端口组。", meta: "8 分钟前" },
  { id: "d3", tone: "ok", title: "订阅组「主力分流」已同步", description: "已推送至 3 个出口。", meta: "15 分钟前" },
];

function Wave1BDemos() {
  const toast = useToast();
  const tier = useMotionTier();
  const [segH, setSegH] = useState<"all" | "online" | "warn">("all");
  const [segV, setSegV] = useState<"overview" | "nodes" | "audit">("overview");
  const [tabH, setTabH] = useState<string>("status");
  const [tabV, setTabV] = useState<string>("basic");
  const [asyncTabs, setAsyncTabs] = useState<string[]>(["a", "b"]);
  const [actionState, setActionState] = useState<ActionState>("idle");
  const [search, setSearch] = useState("VLESS");
  const [menuAuto, setMenuAuto] = useState(true);
  const [themeMode, setThemeMode] = useState<ThemeMode>(() => readTheme());
  const [otpCode, setOtpCode] = useState("");
  const [redeemCode, setRedeemCode] = useState("");
  const [otpInvalid, setOtpInvalid] = useState(false);
  const [morphIdx, setMorphIdx] = useState(0);
  const [beamOn, setBeamOn] = useState(true);
  const [splitRatio, setSplitRatio] = useState(0.45);
  const [bouncyItems, setBouncyItems] = useState<BouncyGroupItem[]>(initialBouncyItems);
  const [dtEmpty, setDtEmpty] = useState<string | null>(null);
  const [dtFilled, setDtFilled] = useState<string | null>(() => {
    const d = new Date();
    d.setHours(18, 30, 0, 0);
    return d.toISOString();
  });
  const [dtBounded, setDtBounded] = useState<string | null>(() => {
    const d = new Date();
    d.setDate(d.getDate() + 1);
    d.setHours(12, 0, 0, 0);
    return d.toISOString();
  });
  const [dtMin] = useState<string>(() => {
    const d = new Date();
    d.setDate(d.getDate() - 2);
    d.setHours(9, 0, 0, 0);
    return d.toISOString();
  });
  const [dtMax] = useState<string>(() => {
    const d = new Date();
    d.setDate(d.getDate() + 5);
    d.setHours(18, 0, 0, 0);
    return d.toISOString();
  });
  const [dateOnly, setDateOnly] = useState<string | null>(() => {
    const d = new Date();
    d.setDate(d.getDate() + 7);
    const pad = (n: number) => String(n).padStart(2, "0");
    return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
  });
  const [ctxScenario, setCtxScenario] = useState<ObjectContextDemoScenario>("normal");
  const ctxDemo = buildObjectContextDemo(ctxScenario);
  const morphLabels = ["下次实测 30 秒", "正在探测出口…", "实测通过 · 142 ms", "状态未知"];

  const runActionDemo = () => {
    setActionState("busy");
    setTimeout(() => setActionState("ok"), 700);
    setTimeout(() => setActionState("idle"), 2100);
  };

  return (
    <div className="grid gap-[var(--weir-space-4)] lg:grid-cols-2">
      <Demo index={23} title="滑动指示条（Segmented & Tabs）" description="物理弹簧跟随激活项；支持 fullWidth、水平/垂直方向与异步挂载，lite 档直接切位。">
        <div className="grid gap-[var(--weir-space-3)]">
          <Segmented
            aria-label="筛选节点"
            value={segH}
            onValueChange={setSegH}
            fullWidth
            options={[["all", "全部 12"], ["online", "在线 10"], ["warn", "需要注意 2"]] as const}
          />
          <div className="flex flex-wrap items-start gap-[var(--weir-space-4)]">
            <Segmented
              aria-label="垂直导航"
              orientation="vertical"
              size="sm"
              value={segV}
              onValueChange={setSegV}
              options={[["overview", "运行概览"], ["nodes", "节点拓扑"], ["audit", "变更审计"]] as const}
            />
            <div className="min-w-0 flex-1">
              <Tabs value={tabH} onValueChange={(v) => setTabH(String(v))}>
                <TabsList aria-label="横向标签">
                  <TabsTab value="status">实时状态</TabsTab>
                  <TabsTab value="traffic">周期用量</TabsTab>
                  {asyncTabs.map((id) => (
                    <TabsTab key={id} value={id}>异步项 {id.toUpperCase()}</TabsTab>
                  ))}
                </TabsList>
                <TabsPanel value="status"><p className="m-0 text-meta text-[var(--weir-ink-3)]">当前标签：{tabH}</p></TabsPanel>
                <TabsPanel value="traffic"><p className="m-0 text-meta text-[var(--weir-ink-3)]">周期流量读数视图</p></TabsPanel>
                {asyncTabs.map((id) => (
                  <TabsPanel key={id} value={id}><p className="m-0 text-meta text-[var(--weir-ink-3)]">异步挂载面板 {id.toUpperCase()}</p></TabsPanel>
                ))}
              </Tabs>
              <div className="mt-[var(--weir-gap-9)] flex flex-wrap gap-[var(--weir-gap-7)]">
                <Button type="button" size="xs" variant="outline" onClick={() => setAsyncTabs((prev) => prev.includes("c") ? ["a", "b"] : [...prev, "c"])}>
                  {asyncTabs.includes("c") ? "移除异步标签" : "挂载新标签 C"}
                </Button>
              </div>
            </div>
          </div>
          <Tabs orientation="vertical" value={tabV} onValueChange={(v) => setTabV(String(v))}>
            <TabsList aria-label="纵向标签">
              <TabsTab value="basic">基础设置</TabsTab>
              <TabsTab value="certs">证书轮换</TabsTab>
            </TabsList>
            <TabsPanel value="basic"><p className="m-0 text-meta text-[var(--weir-ink-3)]">纵向标签内容：基础设置</p></TabsPanel>
            <TabsPanel value="certs"><p className="m-0 text-meta text-[var(--weir-ink-3)]">纵向标签内容：证书轮换</p></TabsPanel>
          </Tabs>
        </div>
      </Demo>

      <Demo index={24} title="按钮组、状态形变与搜索清除" description="ButtonGroup 边框贴合不裁焦点环；ActionButton 五态防跳宽；SearchInput 弹簧清除键。">
        <div className="grid gap-[var(--weir-space-3)]">
          <div className="flex flex-wrap items-center gap-[var(--weir-space-3)]">
            <ActionButton variant="outline" state={actionState} onClick={runActionDemo}>测试下发</ActionButton>
            <ButtonGroup aria-label="状态切换">
              {(["idle", "busy", "ok", "warn", "error"] as const).map((s) => (
                <Button key={s} size="xs" variant={actionState === s ? "secondary" : "outline"} onClick={() => setActionState(s)}>{s}</Button>
              ))}
            </ButtonGroup>
          </div>
          <SearchInput
            aria-label="搜索节点"
            placeholder="输入关键字试试一键清除…"
            value={search}
            onChange={(e) => setSearch(e.target.value)}
            onClear={() => setSearch("")}
          />
          <p className="m-0 text-meta text-[var(--weir-ink-3)]">当前检索词：{search || "（空）"}</p>
        </div>
      </Demo>

      <Demo index={25} title="源点浮层、流态提示与主题扫光" description="Menu/Popover 在 full 档开启克制磨砂与源点弹入；Tooltip 同组快速切换带流态定位；ThemeToggle 支持 full 档扫光。">
        <div className="flex flex-wrap items-center gap-[var(--weir-space-3)]">
          <Menu>
            <MenuTrigger render={<Button variant="outline" size="sm" />}>展开菜单</MenuTrigger>
            <MenuContent align="start">
              <MenuLabel>节点操作</MenuLabel>
              <MenuGroup>
                <MenuItem onClick={() => toast("已复制配置")}>复制配置 <MenuShortcut>⌘C</MenuShortcut></MenuItem>
                <MenuCheckboxItem checked={menuAuto} onCheckedChange={setMenuAuto}>自动测速</MenuCheckboxItem>
              </MenuGroup>
              <MenuSeparator />
              <MenuItem className="text-[var(--weir-bad-ink)]" onClick={() => toast("已停用", { tone: "warn" })}>停用节点</MenuItem>
            </MenuContent>
          </Menu>

          <Popover>
            <PopoverTrigger render={<Button variant="outline" size="sm" />}>气泡面板</PopoverTrigger>
            <PopoverContent align="start">
              <PopoverHeader>
                <PopoverTitle>源点展开气泡</PopoverTitle>
                <PopoverDescription>full 档带克制磨砂材质，balanced/lite 退为实底。</PopoverDescription>
              </PopoverHeader>
              <div className="flex items-center justify-between px-4 py-3">
                <span className="text-meta text-[var(--weir-ink-2)]">当前动效：{tier}</span>
                <PopoverClose render={<Button size="xs" variant="outline" />}>关闭</PopoverClose>
              </div>
            </PopoverContent>
          </Popover>

          <TooltipProvider delay={150} timeout={500}>
            <ButtonGroup aria-label="提示组">
              <Tooltip title="快捷刷新" shortcut="R" content="立即重测当前 VPS 连通性" side="top">
                <Button size="sm" variant="outline">探测</Button>
              </Tooltip>
              <Tooltip title="同步凭据" shortcut="S" content="合并推送并更新所有授权节点" side="top">
                <Button size="sm" variant="outline">同步</Button>
              </Tooltip>
              <Tooltip content="只读查看诊断摘要" side="top">
                <Button size="sm" variant="outline">摘要</Button>
              </Tooltip>
            </ButtonGroup>
          </TooltipProvider>

          <ThemeToggle
            mode={themeMode}
            withLabel
            onModeChange={setThemeMode}
            applyTheme={(next) => {
              try { localStorage.setItem("weir-theme", next); } catch {}
              applyTheme(next);
            }}
          />
          <span className="inline-flex items-center gap-1 text-meta text-[var(--weir-ink-3)]">
            <ThemeIcon mode={themeMode} /> 单图标变形
          </span>
        </div>
      </Demo>

      <Demo index={26} title="分段验证码" description="OtpInput 支持自动前进、整串粘贴与错误抖动清空。">
        <div className="grid gap-[var(--weir-space-4)]">
          <div className="grid gap-[var(--weir-gap-9)]">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="text-meta font-medium text-[var(--weir-ink-2)]">2FA / TOTP（6 位数字，输 000000 触发抖动清空）</span>
              <Button type="button" size="xs" variant="ghost" onClick={() => setOtpInvalid((v) => !v)}>触发错误抖动</Button>
            </div>
            <OtpInput
              length={6}
              groupSize={3}
              mode="numeric"
              value={otpCode}
              invalid={otpInvalid}
              clearOnInvalid
              onValueChange={(v) => {
                setOtpInvalid(false);
                setOtpCode(v);
              }}
              onComplete={(v) => {
                if (v === "000000") setOtpInvalid(true);
                else toast(`已输入 6 位码：${v}`, { tone: "ok" });
              }}
            />
            <span className="text-meta font-medium text-[var(--weir-ink-2)]">兑换码 / 配对码（8 位字母数字自动大写）</span>
            <OtpInput
              length={8}
              groupSize={4}
              mode="alphanumeric"
              uppercase
              value={redeemCode}
              onValueChange={setRedeemCode}
              onComplete={(v) => toast(`已识别配对码：${v}`, { tone: "info" })}
            />
          </div>
        </div>
      </Demo>

      <Demo index={27} title="叠放标签、脉冲点阵与边框流光" description="StackedTags 节省行宽且不撑高行高；DotPulse 仅 full 档脉冲；BorderBeam 仅 full 档开启。">
        <div className="grid gap-[var(--weir-space-4)]">
          <div className="flex flex-wrap items-center justify-between gap-[var(--weir-gap-9)] rounded-[var(--weir-radius)] border border-[var(--weir-line-soft)] px-[var(--weir-space-3)] py-[var(--weir-gap-9)]">
            <span className="text-body font-medium">Tokyo-Edge-01</span>
            <StackedTags
              items={[
                { label: "VLESS", tone: "info" },
                { label: "REALITY", tone: "ok" },
                { label: "IPv6", tone: "neutral" },
                { label: "BBR", tone: "ok" },
                "443",
              ]}
              maxVisible={3}
            />
          </div>
          <div className="flex flex-wrap items-center justify-between gap-[var(--weir-space-3)]">
            <DotPulse label="模型正在核查规则" tone="accent" />
            <div className="flex items-center gap-[var(--weir-gap-9)]">
              <InlineMorph value={morphLabels[morphIdx]} className="text-body font-medium text-[var(--weir-ink)]" />
              <Button type="button" size="xs" variant="outline" onClick={() => setMorphIdx((i) => (i + 1) % morphLabels.length)}>切换状态</Button>
            </div>
          </div>
          <BorderBeam active={beamOn} tone="accent" radius="card">
            <div className="flex items-center justify-between gap-[var(--weir-space-3)] rounded-[var(--weir-radius-card)] bg-[var(--weir-panel)] p-[var(--weir-space-3)]">
              <div className="min-w-0">
                <strong className="block text-body">BorderBeam 活动包裹器</strong>
                <span className="text-meta text-[var(--weir-ink-3)]">full 档沿圆角缓行 1px 流光，balanced / lite 档静态显示。</span>
              </div>
              <Button type="button" size="xs" variant="outline" onClick={() => setBeamOn((v) => !v)}>{beamOn ? "停用" : "启用"}</Button>
            </div>
          </BorderBeam>
        </div>
      </Demo>

      <Demo index={28} title="弹性分栏、文件选择器、提示栈与 404" description="ResizableSplit 极值阻尼与窄屏堆叠；FilePicker 磁性高亮；BouncyGroup 叠放展开；OrbitNotFound 轨道空状态。">
        <div className="grid gap-[var(--weir-space-4)]">
          <ResizableSplit
            defaultRatio={0.45}
            ratio={splitRatio}
            onRatioChange={setSplitRatio}
            collapseBelow={420}
            className="rounded-[var(--weir-radius-card)] border border-[var(--weir-line-soft)] bg-[var(--weir-well)] p-[var(--weir-gap-9)]"
            first={
              <div className="rounded-[var(--weir-radius-sm)] bg-[var(--weir-panel)] p-[var(--weir-space-3)]">
                <strong className="text-meta">左栏 ({Math.round(splitRatio * 100)}%)</strong>
                <p className="m-0 mt-1 text-fine text-[var(--weir-ink-3)]">双击分隔条复位，方向键步进。</p>
              </div>
            }
            second={
              <div className="rounded-[var(--weir-radius-sm)] bg-[var(--weir-panel)] p-[var(--weir-space-3)]">
                <strong className="text-meta">右栏 ({Math.round((1 - splitRatio) * 100)}%)</strong>
                <p className="m-0 mt-1 text-fine text-[var(--weir-ink-3)]">拖到极值再松手观察阻尼回弹。</p>
              </div>
            }
          />
          <FilePicker accept=".json,.pem,.txt" maxBytes={512 * 1024} onFile={(f) => toast(`已选中 ${f.name}`)} onError={(msg) => toast(msg, { tone: "bad" })} />
          <BouncyGroup
            title="待确认草稿叠放"
            items={bouncyItems}
            onDismiss={(id) => setBouncyItems((prev) => prev.filter((x) => x.id !== id))}
            onDismissAll={() => setBouncyItems([])}
            empty={
              <div className="flex items-center justify-between rounded-[var(--weir-radius)] border border-dashed border-[var(--weir-line)] px-[var(--weir-space-3)] py-[var(--weir-gap-9)] text-meta text-[var(--weir-ink-3)]">
                <span>已清空全部提示</span>
                <Button type="button" size="xs" variant="outline" onClick={() => setBouncyItems(initialBouncyItems)}>恢复样例</Button>
              </div>
            }
          />
          <OrbitNotFound
            action={<Button type="button" size="sm" onClick={() => toast("返回控制台概览")}>返回概览</Button>}
            secondaryAction={<Button type="button" size="sm" variant="outline" onClick={() => toast("重试请求")}>重新加载</Button>}
          />
        </div>
      </Demo>

      <div className="lg:col-span-2">
      <Demo index={29} title="对象上下文（ObjectContext · D1/D4/D8）" description="统一关系与此刻面板：上下游胶囊、24h 健康条、控制通道与实测可达分离、链路卡与最近问题直达 TraceSheet。">
        <Segmented
          aria-label="对象上下文演示场景"
          value={ctxScenario}
          onValueChange={setCtxScenario}
          options={[
            ["normal", "正常链路"],
            ["untested", "在线未实测"],
            ["degraded", "实测失败"],
            ["error", "接口报错"],
          ] as const}
        />
        <ObjectContext
          type={ctxDemo.context?.object.type ?? "link"}
          objectKey={ctxDemo.context?.object.id ?? 1}
          demoData={ctxDemo}
        />
      </Demo>
      </div>

      <div className="lg:col-span-2">
      <Demo index={30} title="日期时间选择（DateTimePicker）" description="统一替代原生 datetime-local 与 date 输入框；支持时间模式（ISO 回调）与纯日期模式（YYYY-MM-DD 回调）、min/max、清空、键盘导航与 Portal 层级。">
        <FormGrid>
          <Field label="时间模式 · 空值" hint={dtEmpty ? `当前值：${dtEmpty}` : "当前值：空（null）"}>
            <DateTimePicker
              value={dtEmpty}
              onValueChange={setDtEmpty}
              placeholder="留空立即生效"
              clearLabel="清空空值示例"
            />
          </Field>
          <Field label="时间模式 · 有值" hint={dtFilled ? `当前值：${dtFilled}` : "当前值：空（null）"}>
            <DateTimePicker
              value={dtFilled}
              onValueChange={setDtFilled}
              clearLabel="清空有值示例"
            />
          </Field>
          <Field label="时间模式 · 带 min / max" hint="仅可选前 2 天 09:00 至后 5 天 18:00，边界日保留时分调整">
            <DateTimePicker
              value={dtBounded}
              onValueChange={setDtBounded}
              min={dtMin}
              max={dtMax}
              clearLabel="清空范围示例"
            />
          </Field>
          <Field label="时间模式 · 禁用" hint="禁用态不可打开浮层，也不显示清空按钮">
            <DateTimePicker
              value={dtFilled}
              disabled
            />
          </Field>
          <Field label="日期模式（mode=&quot;date&quot;）" hint={dateOnly ? `当前值：${dateOnly}` : "当前值：空（null）"}>
            <DateTimePicker
              mode="date"
              value={dateOnly}
              onValueChange={setDateOnly}
              placeholder="选择到期日期"
              clearLabel="清空日期示例"
            />
          </Field>
        </FormGrid>
      </Demo>
      </div>
    </div>
  );
}
