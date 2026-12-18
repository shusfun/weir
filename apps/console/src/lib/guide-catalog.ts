import type { CtxLayer } from "./console-context";

// 五篇面向任务的简洁实战教程目录：
// 1. 管理员首配与上线路径（onboarding / 概览 / 系统设置）
// 2. VPS 管理、建节点与同机端口避坑（/gates / 节点向导 / 节点详情 / 内核与驱动）
// 3. 落地代理、内部中转（Relay）、单源锁定与分组分流（/proxies / /proxy / /subscriptions / /linkmap）
// 4. Cloudflare 托管域名与优选 IP 全链路接入（/edge-pools / 系统设置域名与证书 / 节点 CDN 接入与分段实测）
// 5. 用户分发、品牌导入与 Laya / dsh 排障说明（/users / /codes / /links / /pages / /ops/observe / /ops/audit）

export type GuideStep = {
  id: string;
  title: string;
  text: string;
  target?: string;
  route?: string;
  condition?: string;
  wait?: { method: string; path: string; exact?: boolean };
  action?: string;
};
export type Guide = { id: string; version: number; title: string; steps: GuideStep[] };
export type GuideIdentity = { id: string; role: "admin" | "user" | "guest" };

// 未列出的教程为首版。内容变更只提升对应页面、标签或弹窗的版本。
const versions: Record<string, number> = {
  "page:/exits": 7,
  "page:/proxies": 10,
  "page:/proxy": 10,
  "page:/system": 11,
  "page:/system:备份与数据": 5,
  "page:/system:域名与证书": 2,
  "page:/kernels": 8,
  "page:/kernels:版本缓存": 6,
  "page:/subscriptions": 7,
  "page:/subscriptions:节点": 2,
  "page:/subscriptions:处理链": 2,
  "page:/subscriptions:输出模板": 2,
  "page:/subscriptions:订阅组": 7,
  "page:/pages": 7,
  "page:/users": 8,
  "dialog:创建用户": 3,
  "page:/links": 5,
  "page:/my/codes": 2,
  "page:/codes": 3,
  "page:/codes:兑换码": 3,
  "page:/codes:套餐预设": 2,
  "page:/accounts": 5,
  "dialog:新建套餐": 3,
  "dialog:编辑套餐": 3,
  "dialog:生成邀请码": 3,
  "dialog:生成兑换码": 3,
  "page:/system:版本与通知": 7,
  "page:/system:账号与分发": 10,
  "page:/system:AI": 13,
  "page:/gates": 20,
  "page:/edge-pools": 2,
  "dialog:新建节点": 9,
  "dialog:节点详情": 3,
  "dialog:添加 VPS": 4,
  "dialog:VPS 详情": 3,
  "dialog:诊断包预览": 2,
  "dialog:版本与更新": 2,
  "getting-started": 8,
  "page:/ops/audit": 4,
  "page:/overview": 6,
  "page:/ops/observe": 10,
  "page:/ops/observe:系统与任务": 9,
  "page:/ops/observe:AI 判断": 5,
  "page:/ops/observe:安全事件": 7,
  "page:/ops/observe:订阅流水": 7,
  "page:/linkmap": 3,
  "page:/security": 3,
  "page:/system:我的账号": 3,
  "page:/system:安全": 3,
  "page:/system:节点与下载": 4,
};

const target = (id: string) => `[data-tour="${id}"]`;
const step = (id: string, title: string, text: string, anchor?: string): GuideStep => ({
  id,
  title,
  text,
  target: anchor ? target(anchor) : undefined,
});
const overview = (id: string, title: string, text: string, detail: string): Guide => ({
  id,
  version: 1,
  title,
  steps: [step("overview", title, text, "page-header"), step("work", "在这里操作", detail, "page-content")],
});

const pages: Record<string, [string, string, string]> = {
  "/overview": [
    "管理员首配与运行概览",
    "顶部上线清单按序引导完成品牌配置、接入首台 VPS、新建并实测节点与创建用户分发；完成或隐藏后不再打扰。下方仅聚焦业务待办（已撤销凭据流量泄漏、即将或已到期 VPS/外购代理、异常节点、异常账户与失败订阅源），运行基础设施排障集中在「运行观测」。",
    "按分类筛选待办或点击对象链接直达处理；右侧展示管理库存入口与原币种月均成本、到期资产摘要。演示或截图前可随时点击顶栏「隐私模式」眼睛开关，一键脱敏 IP、域名与二维码。",
  ],
  "/my/nodes": [
    "我的节点",
    "在「节点」查看已授权的节点与当前状态，在「链路」查看流量从哪里进、从哪里出。",
    "需要自定义策略分组、网站分流或自建链式线路时前往「分组与分流」，取得地址前往「我的订阅」。",
  ],
  "/proxies": [
    "落地代理与单源锁定",
    "集中维护可复用的外部落地代理资料，支持单源入口锁定（避免静态住宅代理因多台入口 VPS 并发而触发风控）、到期时间预警与仅管理员可见的财务备注（修改到期与备注不触发内核重载）。",
    "保存后按需绑定到节点或分流规则；启用单源锁定后只能在指定入口 VPS 使用与实测，原入口 VPS 删除后自动保留凭据并转为待重绑。删除前会列出受影响的节点、链式线路与规则，确认后一并清理。",
  ],
  "/gates": [
    "VPS 与节点管理",
    "VPS 是运行 Xray / sing-box 的执行端服务器；折叠卡第一层展示地域、实时吞吐与叠放状态/到期标签，展开第二层查看内核/系统规格与 7d/30d/90d 在线率及节点清单，顶部可切换查看「已退役归档」。",
    "点击 VPS 玻璃文件夹展开或进入详情查看 1h–90d 资源历史、流量与 P50/P90 速率探针；切到「全部节点」可筛选全部直连节点、CF 优选节点与隐藏中转节点（详情可查看入口引用与编辑中转备注）。",
  ],
  "/edge-pools": [
    "CF 优选候选池",
    "按策略（Top-K、探索比例、最小独立用户门限与自动晋升/隔离）维护 Cloudflare 优选候选的五态生命周期，并在 NetBucket 评分矩阵中查看 k-匿名聚合评分。",
    "候选条目支持独立增删改与合法状态迁移，累计隔离过多时提示建议退役；删除前强制执行引用预览，仍有节点在使用时阻止误删并列出关联节点。",
  ],
  "/exits": [
    "落地代理",
    "落地代理决定流量最终出口，仅列出独立可复用出口资料（已排除跨机隐藏中转指向），并在引用 VPS 列以状态灯实时区分在线与离线机器；最近实测文案附带执行检测的来源 VPS。",
    "支持直连、代理、单条节点链接或机场订阅节点。先保存资料，引用到节点或分流时再由对应 VPS 实测验证；删除前会预览并提示全部受影响对象。",
  ],
  "/users": [
    "用户与分发",
    "创建用户时一次设好授权节点、机场订阅组、流量额度与到期时间，保存后自动生成首条订阅链接。",
    "勾选可批量续期或停用（停用前列出影响清单确认）；点「调整授权」直接修改节点与订阅组权限。不限制流量需显式开启「不限额度」，关闭时 0 代表无可用流量。",
  ],
  "/codes": [
    "兑换码与邀请码",
    "签发一次性兑换码和注册邀请码；切到「套餐预设」维护复用的流量、有效期与授权模板。",
    "兑换码须关联启用的套餐预设；邀请码用于注册，可不附带套餐。明文仅生成时展示一次，请立即复制保存；修改套餐预设不影响已签发的旧码。",
  ],
  "/accounts": [
    "兑换码与邀请码",
    "签发一次性兑换码和注册邀请码；切到「套餐预设」维护复用的流量、有效期与授权模板。",
    "兑换码须关联启用的套餐预设；邀请码用于注册，可不附带套餐。明文仅生成时展示一次，请立即复制保存。",
  ],
  "/my/codes": [
    "发放兑换码",
    "获管理员授权后，可在此按指定套餐预设生成一次性兑换码并追踪领用状态。",
    "明文仅生成时展示一次，请及时复制保存并发送给对应用户。",
  ],
  "/kernels": [
    "内核与驱动",
    "Xray 与 sing-box 在 VPS 上承载入站与中转；mihomo 用于中心实测与订阅核对。上方按 VPS 列出运行版本差异，并支持「内核灰度滚动升级」按金丝雀首台与分批策略渐进升级多台 VPS。",
    "优先保留推荐版本；切换默认版本会影响未锁定的 VPS。发起内核灰度升级时可指定金丝雀首台、每批数量与单批超时，支持运行中暂停、继续与中止，单批失败会自动暂停。二进制缓存、架构覆盖与配置模板驱动收在下方标签页。",
  ],
  "/linkmap": [
    "实时链路拓扑",
    "实时展示用户、入口 VPS、内部中转与实际出口之间的流量关系与吞吐速率。",
    "按用户或线路排查走向，点击节点可直达详情。缺失采样或定位时显示未知，绝不伪装成正常或 0。",
  ],
  "/links": [
    "订阅链接与品牌导入",
    "订阅地址是客户端拉取节点配置的凭证，支持多条链接分别对应不同设备，并可打开品牌化「一键导入页」选客户端导入。",
    "兑换开放时可输入兑换码叠加权益（授权取并集、有效期顺延、按月流量记入本周期）。拉取日志只证明拿到配置，连接可用仍需以节点实测与客户端访问为准。",
  ],
  "/proxy": [
    "分组与分流（ADR 0038）",
    "左侧集中维护客户端「策略分组」「网站分流」（直连支持开启彻底绕过代理：免 FakeIP / 排除 TUN）与「链式线路」，右侧实时预览生成的 Clash / Surge / sing-box / 小火箭 订阅结果；管理员可切换查看任意用户。",
    "调整策略分组与网站分流后，客户端下次更新完整订阅生效；管理员可在「网站分流」审阅误判走代理的国内域名，在「链式线路」查看自动测速与版本记录。",
  ],
  "/subscriptions": [
    "机场订阅编排",
    "按「订阅源 → 节点 → 处理链 → 输出模板 → 订阅组」流水线整理第三方机场订阅与零散节点。",
    "添加订阅源时可指定由哪台 VPS 拉取并先试拉；在「订阅组」按地区、倍率与关键词实时过滤组合并分配给用户或公开页。外部机场节点不经自有 VPS，不扣用户自建流量额度。",
  ],
  "/pages": [
    "公开页面",
    "配置访客无需登录即可查看的站点介绍页、订阅展示卡、脱敏节点状态看板与留言板；客户端下载目录与全局公告位于「系统设置 → 站点与分发」。",
    "先预览再发布或启用；开启「状态看板」可勾选白名单 VPS 并设置脱敏公开名称、地区及展示指标（CPU/内存/流量/24h 可用率），按需启用令牌（#token=）保护；订阅卡片仅能选用已明确发布分享的订阅组，请勿写入真实节点或私密地址。",
  ],
  "/ops/audit": [
    "操作审计",
    "追踪管理员本人、dsh 起草确认及 dsh 护栏内自动处置的完整操作记录，涵盖注册、用码与节点变更。",
    "点击行查看中文结论与详情里的原始代码和关联编号，结合运行观测定位真实生效情况。",
  ],
  "/ops/observe": [
    "运行观测与排障",
    "按「系统与任务」「安全事件」「订阅流水」组织，开启或使用过 AI 初筛时显示「AI 判断」，优先暴露失败与待处理条目。",
    "可跨分区勾选最多 20 项生成脱敏诊断包导出或交给 dsh 分析；在「系统与任务」查看健康环、VPS 后台任务时间线与预算限制。",
  ],
  "/system": [
    "系统设置",
    "按任务分为九组：我的账号、站点与分发、注册与登录、域名与证书、通知与提醒、版本与下载、AI、安全护栏、数据。行尾仅标出需关注项。",
    "开关在行上即时生效；点击设置行打开对应弹窗维护完整表单，包含站点品牌与客户端下载目录、Cloudflare 一级子域名托管与按 VPS 精确证书、提醒规则矩阵、版本更新与 VPS 灰度滚动升级等。",
  ],
  "/security": [
    "账户安全",
    "管理登录密码、两步验证（TOTP）、通行密钥与已登录设备。",
    "开启两步验证后务必保管恢复码，确认新方式可正常登录再撤销旧设备，勿向任何人或助手透漏验证码与密码。",
  ],
};

// 每个标签独立版本；只改一处内容不会让其他教程重新标记更新。
const tabs: Record<string, Record<string, [string, string]>> = {
  "/my/nodes": {
    "节点": ["查看授权和测速", "列表展示已获授权节点与实时状态。直连节点可触发连通性实测，也可作为个人链式线路入口。"],
    "链路": ["查看出口与流量", "点击线路查看入口 VPS、实际出口与实时流量；没有采样时显示未知。"],
  },
  "/codes": {
    "兑换码": ["签发与历史", "选择生成兑换码或邀请码，可按类型、状态和套餐预设筛选。明文仅展示一次，请立即复制或导出。"],
    "套餐预设": ["维护套餐预设", "设定流量、天数与授权节点范围供发码复用；不限流量须显式打开，编辑预设不影响已签发的旧码。"],
  },
  "/accounts": {
    "兑换码": ["签发与历史", "选择生成兑换码或邀请码，可按类型、状态和套餐预设筛选。"],
    "套餐预设": ["维护套餐预设", "设定流量、天数与授权节点范围供发码复用。"],
  },
  "/kernels": {
    "版本缓存": ["内核版本、缓存与灰度升级", "查看版本档案、中心缓存、各 VPS 运行版本与内核灰度滚动升级；VPS 优先按摘要直拉，失败时再由中心分发。"],
    "驱动": ["内核驱动", "控制不同版本内核生成配置的规则模板；调整前先校验差异，支持从历史版本恢复。"],
    "订阅检查": ["订阅检查", "检查渲染出的客户端订阅能否被对应内核加载并定位真实错误；配置加载成功不代表客户端已连上代理。"],
  },
  "/subscriptions": {
    "订阅源": ["添加订阅源", "填入机场订阅地址并选定拉取 VPS，点试拉核对可用节点数与地区分布后再保存。"],
    "节点": ["节点", "导入单条或多条外部节点链接并整理分组；仅用于订阅组合，不会在自有 VPS 开放端口。"],
    "处理链": ["处理链", "统一配置订阅默认处理链、地区命名与转换规则，修改后通过右侧预览核对输出效果。"],
    "输出模板": ["输出模板", "基于内置模板定制策略组与分流规则，保存前执行全量配置合法性检查。"],
    "订阅组": ["组合订阅组", "左侧选定来源（支持最多三层嵌套子组）、挑选条件与输出模板，右侧用已有缓存实时预览筛选数量。"],
  },
  "/system": {
    "我的账号": ["我的账号", "检查两步验证提醒与登录设备数量，点击进入密码、TOTP、通行密钥及外观与省电档设置。"],
    "账号与分发": ["账号与分发", "管理注册、用码策略、邮件服务（SMTP）、站点品牌 Logo、客户端下载目录与全局公告。"],
    "安全": ["安全策略", "即时切换两步验证与通行密钥开关，配置 Cloudflare Turnstile 人机验证与自动安全处置护栏上限。"],
    "节点与下载": ["节点证书、GitHub 来源与域名", "维护节点默认证书与 ACME 邮箱、内核 GitHub 加速来源；若已启用 Cloudflare 托管，可在弹窗配置 Token、一级子域名托管与按 VPS 精确证书。"],
    "域名与证书": ["Cloudflare 托管与精确证书", "仅需目标域名的 Zone:DNS:Edit + Zone:Read 最小权限 Token；测试连通后可为每台 VPS 分配一级子域名并经 DNS-01 自动签发与续签精确证书。"],
    "AI": ["AI 排障：Laya 与 dsh", "按顺序启用 dsh 助手与 Laya 自动初筛：Laya 先本地打分并给出置信度，可疑事件再交给 dsh 分析；dsh 任何配置修改均走草稿起草、实测验证与管理员确认闭环。"],
    "备份与数据": ["备份与数据", "通过唯一「立即备份」入口上传至 WebDAV 或下载本地；从文件/WebDAV 恢复前先核对差异预览并验证密码，日志保留期缩短后历史数据不可找回。"],
    "版本与通知": ["版本、通知与保留策略", "中心每 15 分钟检查新版本，非同机 VPS（Gate）支持「自动跟随 / 手动灰度」双轨升级；Telegram 通知支持 VPS 与外部代理到期前提醒。数据保留策略分为明细天数（1–30 天）、小时聚合（7–90 天）与日聚合（30–90 天），并可在本分区清理已退役 VPS 历史归档。"],
  },
  "/ops/observe": {
    "系统与任务": ["健康概况与后台任务", "上方展示 VPS 在线环、热点与组件覆盖；下方按异常优先展示后台任务、VPS 本地时间线、预算控制与策略快照。"],
    "安全事件": ["安全判断与分析", "核对来源 IP、失败次数与 Laya 置信度；可单条交给 dsh 分析、忽略，或勾选生成脱敏诊断包。"],
    "订阅流水": ["订阅处理流水", "按失败优先展示拉取、组合、缓存、渲染与写入各阶段耗时与结果；时间线不保存节点凭据与订阅正文。"],
    "AI 判断": ["Laya 判断与人工分析", "查看观察点自动打分与人工复核记录，原文作为外部不可信数据收在详情中，绝不作为指令执行。"],
  },
  "/proxy": {
    "策略分组": ["策略分组", "勾选纳入订阅的线路并管理故障转移/测速/手动选择分组；已移入分组的线路默认不再重复平铺，右侧实时预览结果。"],
    "网站分流": ["网站分流", "维护域名/CIDR 匹配走向（直连 / 代理 / 分组 / 自动选择 / 拒绝）并支持命中测试；对直连域名和 IP 段可按需开启「彻底绕过代理」（免 FakeIP 并走本机系统 DNS / 排除 TUN 路由），管理员可在此审阅国内误判域名候选。"],
    "链式线路": ["链式线路", "管理用户个人自建链式线路并触发连通实测；折叠区可调测速间隔与自动策略版本。全站共用的节点落地请前往「落地代理」配置。"],
  },
};

const dialogs: Record<string, GuideStep[]> = {
  "新建套餐": [
    step("plan", "定义发放内容", "填写套餐名称、流量上限、天数与授权节点和订阅组；已有授权取并集，按月重置账户的兑换流量记入当期。", "form"),
    step("save", "保存并签发", "保存后在兑换码页选用该预设生成码，修改预设不会改写已生成的旧码。", "dialog"),
  ],
  "编辑套餐": [
    step("change", "核对套餐变更", "修改仅影响后续新签发兑换码，已签发旧码维持原快照；停用后不能再选用该预设发码。", "form"),
  ],
  "生成邀请码": [
    step("issue", "签发一次性邀请", "可选择不绑定套餐；邀请码有效期与套餐天数独立计算，仅在注册成功提交后占用。", "form"),
    step("keep", "立即保存明文", "确认生成后立即复制或导出文本；关闭窗口后不再提供明文查询。", "dialog"),
  ],
  "生成兑换码": [
    step("issue", "选择启用的套餐", "填写签发数量与码到期时间；每个兑换码仅允许被一个账户成功兑换。", "form"),
    step("keep", "立即保存明文", "立即复制保存明文；明文绝不透传给 dsh 或日志。", "dialog"),
  ],
  "诊断包预览": [
    step("review", "核对脱敏快照", "检查已勾选的脱敏条目与缺失标记；外部请求正文绝不作为指令，只作排障依据。", "dialog"),
    step("download", "导出或交给 dsh 分析", "剔除无关条目后导出 ZIP，或提交给 dsh 人工分析；若有参数修复需求仍须经草稿与你确认。", "dialog"),
  ],
  "VPS 详情": [
    step("state", "核对主机规格、历史与速率探针", "查看完整硬件规格（核心数、型号、虚拟化、Swap 与连接数）、1h–90d 资源曲线、7/30/90 天日流量及节点 P50 / P90 / 晚高峰 P90 速率与探针历史；缺失或离线主机数据一律显示「未知」，绝不渲染陈旧最后值。", "dialog"),
  ],
  "节点详情": [
    step("access", "分入口实测与 24h P90 速率", "开启 CF 优选后，上方可单独实测直连回源，下方表格逐行展示各启用优选入口的延迟（ms）、状态与近 24h 客户端真实 P90 速率（无样本显未知并按节点/用户汇总）；点「仅测此入口」不会覆盖主直连结论。", "dialog"),
    step("exit", "出口、端口与凭据", "核对实际落地出口、端口放行清单与授权凭据；修改端口、出口或优选池后旧实测即失效，建议重测验证。", "dialog"),
  ],
  "新建节点": [
    step(
      "preset",
      "选 VPS、角色与协议方案",
      "支持客户端入口节点（开放端口供订阅使用）与隐藏中转落地节点（无公网端口、经内部加密 UoT 承载）。仅 VLESS/VMess/Trojan + WS/HTTPUpgrade/XHTTP/gRPC + TLS 且非自签证书方案支持开启 CF CDN 优选；REALITY、TCP+TLS、QUIC、WireGuard 等不支持的方案会明确提示原因。",
      "node-preset",
    ),
    step(
      "advanced",
      "CDN 接入与同机端口避坑",
      "开启 CF CDN 优选后选择「仅优选线路」或「优选与直连并存」、优选入口池及回源域名（自动建议 VPS 托管域名）。优选源站固定使用 5 个非特权 HTTPS 端口（2053 / 2083 / 2087 / 2096 / 8443），同机避开反代 443，系统会主动预设可用端口（优先 2053 / 8443）并实时告警端口冲突。",
      "node-options",
    ),
    {
      ...step("save", "确认创建并等待实测", "点击「创建节点」保存并下发配置（缺公网地址时一步并保存）；保存后按回执放行安全组/防火墙端口。隐藏中转节点无需公网探活，随 VPS 同步就绪。", "node-submit"),
      wait: { method: "POST", path: "/admin/nodes", exact: true },
    },
  ],
  "创建用户": [
    step("account", "填写账户资料", "邮箱作为登录账号，备注方便识别；初始密码留空将自动生成，仅展示一次请妥善保管。", "form"),
    step("quota", "额度、有效期与授权范围", "不限流量须显式开启「不限额度」，关闭时 0 代表无流量；可同时勾选可用节点与机场订阅组。", "user-plan"),
    {
      ...step("save", "保存并取得订阅", "点击保存后立即进入用户详情并生成首条订阅链接。", "user-submit"),
      wait: { method: "POST", path: "/admin/users", exact: true },
    },
  ],
  "添加 VPS": [
    step("mode", "选择接入方式", "单机安装可直接在中心启用本机执行端；远程 VPS 可选 SSH 一键安装或复制一次性安装命令。", "vps-install"),
    step("credentials", "核对指纹与凭证", "SSH 方式请核对主机指纹，密码/私钥仅用于本次安装；复制命令内含短时一次性凭证，切勿公开。", "vps-install"),
    step("result", "等待上线与心跳", "确认安装任务完成并见 VPS 在线心跳后再开始建节点或绑定 Cloudflare 托管域名；按 Esc 退出教程不会中断后台安装。", "vps-install"),
  ],
  "版本与更新": [
    step("center", "中心更新与 VPS 版本同步", "上方管理中心自更新与回退；下方「VPS（Gate）版本同步」默认「自动跟随」只读查看各 VPS 同步状态，同机 VPS 随中心一并更新。", "dialog"),
    step("rollout", "手动灰度与失败暂停", "切换为「手动灰度」后可规划金丝雀首台、每批数量与单批超时；运行中支持暂停、继续或中止，遇失败或超时自动暂停保护剩余节点。", "dialog"),
  ],
};

export const onboarding: Guide = {
  id: "getting-started",
  version: versions["getting-started"],
  title: "从初始化到上线验证",
  steps: [
    step(
      "prepare",
      "1. 首配准备：站点品牌、隐私脱敏与通知",
      "安装命令：curl -sSL https://raw.githubusercontent.com/shusfun/weir/main/deploy/install-online.sh | bash。完成初始化并登录 HTTPS 控制台后，可在系统设置配置站点标识与 Telegram 通知；若规划使用 Cloudflare 优选，建议同时填好 CF Token（仅需 Zone:DNS:Edit + Zone:Read）开启一级子域名托管与按 VPS 精确证书。截图或演示前可点击顶栏「隐私模式」眼睛开关对 IP、域名与二维码脱敏。",
    ),
    {
      ...step(
        "vps",
        "2. 接入第一台 VPS",
        "前往「VPS 与节点」启用本机执行端或通过 SSH / 命令接入远程 VPS，确认心跳在线、可用端口与面板证书状态正常后再继续。",
        "page-content",
      ),
      condition: '[data-tour-online="true"]',
      route: "/gates",
      action: "打开 VPS 与节点",
    },
    {
      ...step(
        "node",
        "3. 新建并实测第一个节点（可选 CF 优选）",
        "点击「新建节点」：直连首选 VLESS + REALITY；若需套 Cloudflare 优选，请选择 VLESS/VMess/Trojan + WS/HTTPUpgrade/XHTTP/gRPC + TLS，选用全局优选入口池并使用非特权 HTTPS 端口（2053 / 2083 / 2087 / 2096 / 8443，避开反代 443）。创建后在节点详情实测直连与优选入口。",
        "new-node",
      ),
      condition: '[data-tour-has-nodes="true"]',
      wait: { method: "POST", path: "/admin/nodes", exact: true },
      route: "/gates",
      action: "打开建节点页面",
    },
    {
      ...step(
        "routing",
        "4. 按需配置落地代理、中转与分流",
        "多机落地或防静态住宅风控可在「落地代理」配置单源锁定（pin_mode），跨机聚合可用隐藏中转节点（Relay）；客户端策略分组与网站分流统一在「分组与分流」调整。",
        "page-content",
      ),
      route: "/proxies",
      action: "查看落地代理",
    },
    {
      ...step(
        "link",
        "5. 创建用户并取得订阅链接",
        "自己使用可直接前往「订阅链接」复制或打开一键导入页；分配给朋友请在「用户」页建号并设定额度与到期时间。",
        "page-content",
      ),
      route: "/links",
      action: "打开订阅链接",
    },
    {
      ...step(
        "client",
        "6. 客户端导入、流量与排障闭环",
        "在客户端拉取配置并实际测试代理访问；拉取成功仅说明配置下发成功。遇到断连或异常时，前往「运行观测」查看时间线或用 Laya / dsh 诊断排查。",
        "page-content",
      ),
      route: "/links",
    },
  ],
};

export function contextGuide(path: string, context: CtxLayer, identity: GuideIdentity): Guide | null {
  const guide = resolveGuide(path, context, identity);
  return guide ? { ...guide, version: versions[guide.id] ?? guide.version } : null;
}

function resolveGuide(path: string, context: CtxLayer, identity: GuideIdentity): Guide | null {
  if (path.startsWith("/dev/")) return null;
  const dialog = context.dialog?.title;
  if (dialog) {
    const detail = dialog === "VPS 详情" && context.dialog?.step;
    if (detail) {
      const help: Record<string, string> = {
        "概览": "查看流量额度、CPU、内存、流量历史、防火墙、已占用端口（含同机反代占用）及浏览器路径测试；缺失数据保持未知。",
        "节点与出口": "核对这台 VPS 的入站与落地出口关系，点击节点可查看分入口实测与 24h P90 速率。",
        "内核": "可为这台 VPS 锁定内核版本，不锁定时跟随默认版本；诊断与重启后等待配置回执。",
        "证书": "管理此 VPS 的节点证书与 Cloudflare 托管域名记录；控制台 HTTPS 证书由反代单独维护。",
        "体检": "每次心跳随主机观测上报体检项，不会自动更改系统设置或重启内核。",
        "Laya": "仅展示这台 VPS 的 Laya 部署与运行状态；部署、切换与启用请前往 AI 设置统一管理。",
        "断线时间线": "展示内核启停与断线事件记录，支持点击 trace 编号深入核对。",
      };
      return {
        id: `dialog:vps:${detail}`,
        version: 1,
        title: `VPS 详情 · ${detail}`,
        steps: [step("tab", detail, help[detail] ?? "核对当前分区说明与实际状态。", "tab-panel")],
      };
    }
    const steps = dialogs[dialog];
    if (steps) return { id: `dialog:${dialog}`, version: 1, title: dialog, steps };
    return null;
  }
  if (context.page === "初始化") {
    return {
      id: "setup",
      version: 1,
      title: "安装初始化",
      steps: [
        onboarding.steps[0],
        step(
          "setup",
          "完成初始化",
          "依次核对初始化凭证、选择存储（单机新装默认 SQLite 即可）并创建管理员；若数据库内已有账户，请恢复原配置以免覆盖。",
          "auth-content",
        ),
      ],
    };
  }
  if (identity.role === "guest" && !path.startsWith("/sub/") && !path.startsWith("/p/")) {
    return {
      id: `auth:${context.tab ?? "login"}`,
      version: 5,
      title: "登录与账户",
      steps: [
        step(
          "login",
          "登录账户",
          "输入邮箱和密码或使用通行密钥登录；启用邮箱验证、邀请码或人机验证时按界面提示完成验证即可。",
          "auth-content",
        ),
        step("prepare", "管理员首配提示", onboarding.steps[0].text),
      ],
    };
  }
  if (path.startsWith("/sub/")) {
    return {
      id: "public-import",
      version: 4,
      title: "导入订阅",
      steps: [
        step(
          "import",
          "选择设备与客户端",
          "页面按客户端格式列明兼容性及省略节点说明（含直连节点与 CF 优选节点）。选好客户端后复制地址或一键导入，切勿公开含令牌的订阅二维码与链接。",
          "public-content",
        ),
        step(
          "verify",
          "更新订阅并测试连通",
          "在客户端更新配置、选好线路开启代理并测试访问；若链接过期或被停用，请联系管理员或登录控制台「订阅链接」查看。",
          "public-content",
        ),
      ],
    };
  }
  if (path.startsWith("/p/")) {
    return {
      id: "public-page",
      version: 3,
      title: "公开页面",
      steps: [
        step(
          "browse",
          "浏览公开内容与订阅卡片",
          "公开页仅展示管理员明确分享的内容与可用客户端，控制台管理权限不会因此外泄。",
          "public-content",
        ),
      ],
    };
  }
  const info = pages[path];
  if (!info) return null;
  const allowed = ["/my/nodes", "/links", "/proxy", "/security", "/my/codes"];
  if (identity.role !== "admin" && !allowed.includes(path)) return null;
  const guide = overview(`page:${path}`, info[0], info[1], info[2]);
  if (path === "/proxies") {
    guide.steps = [step("library", "查看落地代理与引用", info[1], "proxy-library"), step("add", "添加与管理落地代理", info[2], "add-proxy")];
  }
  if (path === "/overview") {
    guide.steps[1] = step("work", "筛选与处理待办", info[2], "overview-attention");
  }
  const tab = context.tab;
  const detail = tab && tabs[path]?.[tab];
  if (tab) {
    guide.id += `:${tab}`;
    guide.title += ` · ${tab}`;
    const observeReadings = path === "/ops/observe" && tab === "系统与任务";
    guide.steps.push(
      step(
        "tab",
        detail?.[0] ?? tab,
        detail?.[1] ?? `当前位于「${tab}」。先核对当前状态再执行操作；无数据时按引导创建，出错时保留原状态并检查真实原因。`,
        observeReadings ? "observe-readings" : "tab-panel",
      ),
    );
  }
  return guide;
}
