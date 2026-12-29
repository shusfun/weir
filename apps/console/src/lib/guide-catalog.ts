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
  "page:/proxies": 12,
  "page:/proxy": 12,
  "page:/my/nodes": 4,
  "page:/my/exits": 2,
  "page:/system": 13,
  "page:/system:备份与数据": 5,
  "page:/system:域名与证书": 4,
  "page:/system:AI 与护栏": 2,
  "page:/system:数据与运维": 2,
  "page:/kernels": 9,
  "page:/kernels:版本缓存": 7,
  "page:/subscriptions": 9,
  "page:/subscriptions:节点": 3,
  "page:/subscriptions:处理链": 4,
  "page:/subscriptions:默认设置": 2,
  "page:/subscriptions:输出模板": 3,
  "page:/subscriptions:订阅组": 9,
  "page:/subscriptions:订阅检查": 2,
  "page:/pages": 9,
  "page:/users": 10,
  "dialog:创建用户": 5,
  "page:/links": 6,
  "page:/my/codes": 3,
  "page:/codes": 4,
  "page:/codes:兑换码": 4,
  "page:/codes:套餐预设": 3,
  "dialog:新建套餐": 4,
  "dialog:编辑套餐": 4,
  "dialog:生成邀请码": 4,
  "dialog:生成兑换码": 4,
  "page:/system:版本与通知": 7,
  "page:/system:账号与分发": 11,
  "page:/system:AI": 13,
  "page:/gates": 22,
  "page:/edge-pools": 4,
  "dialog:新建节点": 10,
  "dialog:节点详情": 5,
  "dialog:添加 VPS": 5,
  "dialog:VPS 详情": 5,
  "dialog:诊断包预览": 3,
  "dialog:版本与更新": 3,
  "getting-started": 9,
  "page:/ops/audit": 5,
  "page:/overview": 7,
  "page:/ops/observe": 12,
  "page:/ops/observe:系统与任务": 10,
  "page:/ops/observe:AI 判断与费用": 2,
  "page:/ops/observe:退役归档": 2,
  "page:/ops/observe:本机与中心资源": 2,
  "page:/ops/observe:安全事件": 8,
  "page:/ops/observe:订阅流水": 8,
  "page:/linkmap": 5,
  "page:/security": 4,
  "page:/system:我的账号": 4,
  "page:/system:安全": 4,
  "page:/system:节点与下载": 5,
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
    "先看今天有没有事要处理",
    "这里帮你一眼判断全站状态：顶栏标题、通知铃铛和运行观测用同一个待处理计数；下方专门列出业务问题（流量泄漏、快到期的服务器、异常用户或订阅源），方便你不用翻遍所有页面就能发现风险。",
    "有待处理时，直接点列表里的对象链接去修；想看服务器离线或后台任务失败，点「去运行观测」。首次搭建可顺着上线清单逐项打勾；截图前点顶栏眼睛图标（隐私模式）遮住 IP 和二维码。",
  ],
  "/my/nodes": [
    "看看哪些节点能用",
    "这里列出管理员分配给你的全部节点（就是代理软件要连的入口），方便你确认哪些通畅、哪些连不上，免得进口到客户端才发现断线。",
    "点节点可做一次连通实测或并发测速；想看流量走向切到「关系视图」。需要自己整理分流规则去「分组与分流」，拿订阅地址去「我的订阅」。",
  ],
  "/my/exits": [
    "给你的流量加一个出口",
    "这里管理你自己添加的落地代理（比如家宽代理，流量最后会从它出去），这样不用改管理员的节点也能用上自己的出口。",
    "点新建并填好公网地址（不能填内网地址），系统会先替你连一次确认可用再保存。保存后去「分组与分流」绑定到线路即可生效。",
  ],
  "/proxies": [
    "保存并复用外部出口",
    "这里集中存放你买来的家宽或第三方代理（叫「落地代理」），避免每次建节点都要重填密码，还能防止同一出口被多台服务器同时连引起风控。",
    "点「添加落地代理」录入并试连；如果要求固定从某台服务器出去，开启「单源锁定」。保存后回到「VPS 与节点」或「分组与分流」挂到对应线路上。",
  ],
  "/gates": [
    "把服务器接进来并建节点",
    "这里管理你租的服务器（VPS，负责真正跑代理程序）和上面的节点（供客户端连接的入口）。先有在线 VPS，才能建节点和生成订阅。",
    "第一次用先点右上角「添加 VPS」把服务器连上来；看到在线后点「新建节点」挑好协议即可。想查某台机器的资源或流量历史，点开它的文件夹；想批量实测节点，切到「全部节点」。",
  ],
  "/edge-pools": [
    "管理 Cloudflare 优选 IP",
    "如果直连某台 VPS 慢，可以用 Cloudflare（简称 CF）中转并挑出访问最快的 IP（叫「优选池」）。这里帮你按规则自动筛选、晋升或隔离不稳的 IP。",
    "先建一个池并填好候选 IP，再到「VPS 与节点」新建或编辑节点时绑定该池。删除池前会提示哪些节点还在用，避免误删断网。",
  ],
  "/users": [
    "给别人开账号和发订阅",
    "在这里一次性设好对方的流量额度、到期日和能用的节点，省得建完账号还要到处补权限。",
    "点右上角「新建用户」，保存后会直接弹出来他的订阅链接和二维码，发给他就能连。要临时续期或停用，勾选多个人用批量操作，或点行尾「详情」单独改。",
  ],
  "/codes": [
    "生成兑换码和注册邀请码",
    "不想手动一个个建账号时，可以先做好套餐，再批量发兑换码（给人充值流量和天数）或邀请码（允许对方自助注册）。",
    "先切到「套餐预设」配好流量与节点范围，再回「兑换码」点生成。明文只显示这一次，点完立刻复制保存，关掉后就看不到了。",
  ],
  "/my/codes": [
    "帮别人发兑换码",
    "管理员授权后，你可以在这里按指定套餐生成一次性兑换码，并随时看哪些码已经被领走。",
    "点生成后立刻复制明文发给对应的人；关闭弹窗后不再展示原文。",
  ],
  "/my/devices": [
    "管理已配对的客户端设备",
    "在这里给设备生成一次性配对码、查看在线与推送同步状态、下发诊断命令，并按运营商查看线路质量汇总。",
    "点击「配对新设备」选择订阅链接生成配对码；需要排查连接时打开设备详情或下发诊断。切到「线路质量」可按时间范围查看各运营商下的线路成功率与延迟分位。",
  ],
  "/kernels": [
    "管理代理内核版本",
    "VPS 上真正转发流量的是 Xray / sing-box 内核，中心检查订阅用的是 mihomo 内核。这里帮你统一升级版本，避免每台服务器版本混乱导致配置报错。",
    "建议保留推荐版本；要升级多台服务器时发起「灰度滚动升级」，先试一台确认没问题再继续下一批。想改高级配置模板，切到「驱动」标签页。",
  ],
  "/linkmap": [
    "一眼看清流量怎么走",
    "当线路一多，光看列表很难判断某个用户到底走了哪台 VPS、哪条落地出口。这里把连接关系画成图，帮你快速查路径和找瓶颈。",
    "鼠标移到连线上高亮整条路线，点节点或 VPS 直接打开详情。如果某个位置还没拿到数据，会显示「未知」，不会装作正常或 0。",
  ],
  "/links": [
    "复制订阅地址并导入客户端",
    "订阅链接相当于「钥匙」，把地址导入 Clash、Shadowrocket 等代理软件，就能自动拉取你可用的全部节点。",
    "直接点复制或扫码导入，也可以点开「一键导入页」按设备挑软件。如果手里有兑换码，在这里输入即可叠加流量和天数。拉取成功只代表拿到了列表，记得打开代理实际访问一下网页确认连通。",
  ],
  "/proxy": [
    "编排分组和网站分流",
    "如果你想让不同网站走不同出口（比如国内直连、工作域名走家宽、其余自动测速），在这里统一配置，改完后不用手动改手机或电脑上的配置文件。",
    "在左侧调整「策略分组」（多个节点打包自动选快）、「网站分流」（按域名决定走直连还是代理）和「链式线路」，右侧实时预览生成的订阅。改好后在客户端更新一次订阅就生效。",
  ],
  "/subscriptions": [
    "整理第三方机场订阅",
    "除了自己的 VPS，你还可以把外面买的机场订阅或零散节点导进来统一去重、改名、过滤倍率，再按需合成一份订阅组发给自己或朋友。",
    "按标签顺序走：先在「订阅源」粘地址并试拉 → 到「订阅组」勾选来源和筛选条件 → 最后在「订阅检查」验证客户端能不能正常加载。",
  ],
  "/pages": [
    "搭建免登录的公开介绍页",
    "想给访客一个说明页、公告、留言板或服务器在线看板（不泄露后台管理权限和真实 IP），就在这里排版发布。",
    "先编辑内容并预览，确认里面没写私密地址或真实节点后再启用；开启「状态看板」时可只勾选想公开的 VPS 并改用脱敏名字。",
  ],
  "/ops/audit": [
    "查是谁在什么时候改了什么",
    "不管是你自己操作、还是 AI 助手（dsh）经你确认执行或自动收紧防御，都会留记录。排查「配置怎么突然变了」就来这里翻。",
    "可以按类型筛选，点任意一行看中文结论、操作者和关联编号，再结合「运行观测」确认这次修改到底有没有生效。",
  ],
  "/ops/observe": [
    "排查服务器和任务故障",
    "如果顶栏通知变红或有节点连不上，这里把所有底层问题（离线 VPS、失败的后台任务、安全事件、待确认草稿、订阅拉取失败）集中排在前面，帮你尽快定位根因。",
    "先看顶部结论和待办清单，点每条右侧的「去处理」或「去确认」；遇到复杂问题可以跨分区勾选几条，导出一份脱敏诊断包或交给 AI 助手分析。",
  ],
  "/system": [
    "配置全站设置与个人安全",
    "这里把所有系统开关收成左侧八个分区：你的账号安全、站点外观与下载目录、登录注册、域名证书、通知提醒、版本更新、AI 助手护栏以及备份运维。",
    "点左侧分区切页；部分开关点了立刻保存，登录与注册开关和需要填内容的项点对应行弹出设置窗修改后保存。刚装好系统建议先在「我的账号」开启二次验证，再去「通知与提醒」接上报警。",
  ],
  "/security": [
    "保护你的登录账号",
    "在这里修改密码、绑定二次验证（手机动态码，简称 TOTP）、添加通行密钥（指纹/面容登录），以及踢掉不认识的已登录设备。",
    "开启二次验证后务必把恢复码存到安全的地方，先试一下能正常登录再撤销旧设备。不要把验证码或密码发给任何人或 AI 助手。",
  ],
};

// 每个标签独立版本；只改一处内容不会让其他教程重新标记更新。
const tabs: Record<string, Record<string, [string, string]>> = {
  "/my/nodes": {
    "节点": ["挑一个节点测一下通不通", "看到连不上的节点可以先点实测或并发压测确认原因，不用反复在客户端里盲试。"],
    "关系视图": ["看清出口和实时速率", "点任意线路查看它从哪台 VPS 进、从哪里出以及当前速度；暂时没采集到的会标「未知」。"],
  },
  "/my/devices": {
    "设备": ["配对、排查与撤销设备", "查看每台客户端设备的在线状态、推送摘要和最近诊断结果；已撤销设备需要重新配对。"],
    "线路质量": ["按运营商查看线路表现", "切换 1 小时到 7 天查看成功率、p50/p90 与断流次数；样本不足时不会显示 0% 或假数字。"],
  },
  "/codes": {
    "兑换码": ["发码和查领用记录", "挑好套餐后点生成，就能得到一次性兑换码或邀请码；明文只显示这一次，记得当场复制保存。"],
    "套餐预设": ["提前配好可复用的套餐", "在这里设定流量、天数和可用节点，后面发码直接选它就行；改套餐不会影响已经发出去的旧码。"],
  },
  "/kernels": {
    "版本缓存": ["升级内核和管理缓存", "查看各台 VPS 当前跑的是哪个版本，需要统一升级时点「灰度滚动升级」，分批推进更稳妥；VPS 会优先自己下载并校验，失败时才经中心转发。"],
    "驱动": ["调整配置生成模板", "驱动决定怎么把你的节点设置翻译成内核配置文件。一般不用动；要改的话先看差异校验，随时可以恢复到历史版本。"],
  },
  "/subscriptions": {
    "订阅源": ["导入外部订阅并试拉", "填入机场订阅地址并选一台 VPS 帮着拉取，先点试拉看能不能拿到节点，确认数量和地区正常再保存。"],
    "节点": ["手加零散节点链接", "手里只有单条节点链接时粘贴到这里整理分组；它们只用于合成订阅，不会改动你自己的 VPS。"],
    "处理链": ["批量改名和过滤节点", "用筛选、重命名规则把杂乱的节点名理顺，改完直接看右侧预览确认效果。"],
    "默认设置": ["定好全站默认处理规则", "给所有订阅组设一套通用的命名和转换习惯，新建组时就不用重复调。"],
    "输出模板": ["定制客户端分组模板", "想让生成的订阅自带某套策略组和分流规则，就在这里改内置模板；保存前会自动检查格式是否合法。"],
    "订阅组": ["把来源打包成一份订阅", "左侧勾选订阅源或子组、设好过滤条件和模板，右侧马上预览剩多少节点。做好后即可预览或用真实内核实测。"],
    "订阅检查": ["发出去前先验一遍格式", "用真实内核加载检查你生成的订阅，提前发现语法错误。注意检查通过只说明格式没错，实际能不能上网还是要客户端连一次。"],
  },
  "/system": {
    "我的账号": ["改密码和开二次验证", "先检查二次验证和已登录设备是否安全，再按需调整界面外观和省电档。"],
    "账号与分发": ["管注册、邮件和站点品牌", "想开放注册、发验证码邮件、换网站 Logo、写全站公告或配置客户端下载链接，都在这一页点开设置。"],
    "安全": ["收紧登录和自动化风控", "在这里要求开启二次验证或通行密钥、加人机验证（防机器人暴力试密码），并限制 AI 自动处置的上限。"],
    "节点与下载": ["配默认证书和下载加速", "设好节点证书、内核下载加速源（GitHub 代理）；如果接了 Cloudflare，还可以托管域名并自动给 VPS 签证书。"],
    "域名与证书": ["统一管域名和 TLS 证书", "接入 Cloudflare 托管域名、设置默认自动证书（ACME），并在「证书库」里集中上传或删掉过期证书。"],
    "AI 与护栏": ["控制 AI 助手权限和预算", "在这里开关 dsh（对话助手）和 Laya（本地初筛模型），并设好每月预算和自动处置护栏，防止 AI 乱改配置或超支。"],
    "数据与运维": ["做好备份和保留策略", "设置日志留多久、定期自动备份、管理外部 API 令牌，并控制后台任务并发数以免压垮小机器。"],
  },
  "/ops/observe": {
    "系统与任务": ["先看健康概况和失败任务", "上面一眼看 VPS、证书和热点有没有亮灯；下面把失败的后台任务排在最前，点开可查 VPS 上的每一步执行时间线。"],
    "安全事件": ["核对可疑访问并处置", "这里列出异常登录或攻击来源，可结合 AI 初筛评分判断要不要忽略、交给 dsh 分析，或勾选导出脱敏诊断包。"],
    "订阅流水": ["查订阅为什么拉不下来", "失败的拉取、组合、缓存或渲染步骤都会排在前面，直接告诉你卡在哪一步以及原因。"],
    "退役归档": ["翻看或清理下线服务器", "已经退役的 VPS 历史数据留在这里备查；确认不再需要后可以彻底清理释放空间。"],
    "本机与中心资源": ["管中心本机和看负载", "启停中心自带的本机执行端（Gate），并查看中心服务器自己的 CPU、内存和磁盘占用。"],
    "AI 判断与费用": ["核对 AI 打分和账单", "看 Laya 自动判断了哪些事件、你复核过的记录，以及近 30 天 AI 到底花了多少钱。"],
  },
  "/proxy": {
    "策略分组": ["把节点打包自动选快", "勾选要放进订阅的线路，编排自动测速、故障切换或手动选择分组，右侧马上预览生成结果。"],
    "网站分流": ["指定域名走直连还是代理", "新增规则让某些域名或 IP 直连、走代理、走某个分组或直接拦截，并用命中测试验证。对直连规则可开启「彻底绕过代理」（免 FakeIP / 排除 TUN），防止国内网站打不开或变慢。"],
    "链式线路": ["管理个人中转线路", "查看或修改你的个人链式代理（A 进 B 出）并做一次连通实测；给全站节点共用的出口请去「落地代理」配置。"],
  },
};

const dialogs: Record<string, GuideStep[]> = {
  "新建套餐": [
    step("plan", "先定这个套餐给什么", "起个好认的名字，填上流量、有效天数和可用节点/订阅组，以后发码直接复用，不用每次重填。", "form"),
    step("save", "保存后去发码", "点保存，然后回「兑换码」页面选中这个套餐批量生成码。以后改套餐不会影响已经发出去的旧码。", "dialog"),
  ],
  "编辑套餐": [
    step("change", "改之前确认影响范围", "修改只对新生成的兑换码生效，已经发出去的旧码还按原套餐走；想停发就在这里停用。", "form"),
  ],
  "生成邀请码": [
    step("issue", "设好有效期和数量", "邀请码用来允许别人自助注册，可以顺便绑一个套餐，也可以不绑。对方注册成功后码才会作废。", "form"),
    step("keep", "马上把明文复制走", "生成后窗口里只显示这一次明文，立刻复制或导出保存，关掉就再也查不到了。", "dialog"),
  ],
  "生成兑换码": [
    step("issue", "选好套餐和数量", "挑一个启用的套餐，填要生成几张和过期时间；每张码只能被一个账号兑换一次。", "form"),
    step("keep", "马上把明文复制走", "生成后立刻复制保存，系统不会保留明文，也不会把它发给 AI 或写入日志。", "dialog"),
  ],
  "诊断包预览": [
    step("review", "导出前先扫一眼脱敏内容", "确认里面只有排障需要的状态摘要，没有密码、密钥或不想外发的隐私内容。", "dialog"),
    step("download", "下载或交给 dsh 分析", "去掉不需要的条目后点下载 ZIP，或交给 AI 助手帮你看原因。就算它提出修复方案，也必须经你弹窗确认才会真的改。", "dialog"),
  ],
  "VPS 详情": [
    step("state", "查配置、趋势和是不是真卡顿", "在这里看这台服务器的硬件规格、1 小时到 90 天的资源曲线、日流量以及实测速率（P50/P90 代表中位和高分位速度）。连不上或没采到的数据一律写「未知」，不会拿旧值充数。", "dialog"),
    step("optimize", "一键网络调优", "基于真实内核参数检测主机网络状态；点击「一键网络优化」可应用推荐参数并展示改前/改后对比，应用失败会自动回滚。", "gate-optimize"),
    step("benchmark", "基准体检", "点击「基准体检」测出网带宽、三网回程、落地 RTT 与 IP 纯净度；未测过或接口暂不可用时如实显示状态，不拿旧值充数。", "gate-benchmark"),
  ],
  "节点详情": [
    step("access", "分别测直连和优选入口", "开了 CF 优选后，上面测直连回源，下面逐行看每个优选 IP 的延迟和速度。单测某个候选不会冲掉主直连结果，方便你对比哪条更快。", "dialog"),
    step("exit", "改完配置记得重测", "在这里核对出口位置、需要放行的端口和连接凭据。只要改了端口、出口或优选池，旧的实测结果就会作废，记得点一次重测。", "dialog"),
  ],
  "新建节点": [
    step("preset", "选服务器和协议方案",
      "先选节点跑在哪台 VPS 上，再挑类型（普通节点给客户端连；隐藏中转只做内部转发，不开公网端口）。不确定怎么选时，直连优先 VLESS + REALITY；想走 Cloudflare 优选，选带 WS / HTTPUpgrade / XHTTP / gRPC + TLS 且非自签证书的方案。",
      "node-preset"),
    step("advanced", "避开同机端口冲突",
      "开启 CF 优选后选优选池和回源域名。因为 Cloudflare 固定只回源到 2053 / 2083 / 2087 / 2096 / 8443 这几个 HTTPS 端口，系统会自动帮你避开 443 反代并提示冲突，照着用就行。",
      "node-options"),
    {
      ...step("save", "创建后记得放行端口", "点「创建节点」下发配置；完成后按提示去云厂商安全组或防火墙放行对应端口，然后回节点详情做一次实测。隐藏中转节点不用开公网端口，同步完即可用。", "node-submit"),
      wait: { method: "POST", path: "/admin/nodes", exact: true },
    },
  ],
  "创建用户": [
    step("account", "填好登录邮箱和备注", "邮箱就是对方登录用的账号，备注写昵称方便认人。密码留空会自动生成，只展示这一次，保存后记得复制。", "form"),
    step("quota", "设清流量和能用的节点", "要不限量必须打开「不限额度」开关，关着时填 0 代表完全没流量。顺手把可用节点勾上，一步到位。", "user-plan"),
    {
      ...step("save", "保存后直接拿订阅发给对方", "点保存会自动跳进用户详情，把里面的订阅地址或二维码发给他导入客户端就能用。", "user-submit"),
      wait: { method: "POST", path: "/admin/users", exact: true },
    },
  ],
  "添加 VPS": [
    step("mode", "选一种方式接入服务器", "就在这台机器上用可直接启本机执行端；远程服务器推荐填 SSH 自动安装，也可以复制一次性安装命令自己登上去跑。", "vps-install"),
    step("credentials", "确认指纹并保管好命令", "走 SSH 时核对一下主机指纹（防连错机器），密码或私钥只用这一次。复制的安装命令里含临时凭证，别贴到公开的地方。", "vps-install"),
    step("result", "等它显示在线再建节点", "等安装任务跑完、列表里出现绿色在线心跳，就可以去建节点了。中途按 Esc 关掉教程不会打断后台安装。", "vps-install"),
  ],
  "版本与更新": [
    step("center", "先更中心再看 VPS 同步", "上方管理中心面板自身的更新和回退；下方看各台 VPS（Gate 执行端）是否已自动跟上最新版本号，同机部署的会跟着一起更新。", "dialog"),
    step("rollout", "稳妥起见用手动灰度", "服务器多的话切到「手动灰度」，先升一台试水，没问题再推下一批。遇到失败或超时会自动暂停，保住其余节点。", "dialog"),
  ],
  "自优化护栏": [
    step("guardrails", "配置运行模式与护栏", "先用影子模式观察；自动模式仅执行加资源类动作，受上限、冷却与熔断约束。", "auto-optimize-settings"),
  ],
  "重启等待窗口": [
    step("window", "设置低峰等待窗口", "需要重启内核的变更会按所选窗口等待连接回落再下发。", "restart-window-settings"),
  ],
};

export const onboarding: Guide = {
  id: "getting-started",
  version: versions["getting-started"],
  title: "从零搭好并连上第一个节点",
  steps: [
    step(
      "prepare",
      "1. 做好基础准备",
      "登录面板后，顺手去「系统设置」设好站点标志和 Telegram 报警通知（这样服务器掉线或快到期会第一时间提醒你）。如果打算用 Cloudflare 优选 IP，顺便填好只读范围最小的 CF Token。平时截图前记得点顶栏眼睛图标遮住敏感信息。",
    ),
    {
      ...step(
        "vps",
        "2. 接入第一台 VPS",
        "前往「VPS 与节点」，把你租的服务器连进面板（可以 SSH 一键装，也可以复制命令自己装）。等它显示绿色在线后，再点下一步。",
        "page-content",
      ),
      condition: '[data-tour-online="true"]',
      route: "/gates",
      action: "打开 VPS 与节点",
    },
    {
      ...step(
        "node",
        "3. 新建并实测第一个节点",
        "点「新建节点」开一个给客户端连的入口：直连推荐 VLESS + REALITY；想用 Cloudflare 优选就选 WS / XHTTP / gRPC + TLS，并用 2053 / 8443 等非 443 端口。建好后在节点详情测一次连通性。",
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
        "4. （可选）挂落地出口与分流",
        "如果只要普通翻墙，这步可以先跳过。有家宽代理或想让不同网站走不同出口时，先在「落地代理」录出口，再去「分组与分流」配规则。",
        "page-content",
      ),
      route: "/proxies",
      action: "查看落地代理",
    },
    {
      ...step(
        "link",
        "5. 拿到订阅地址",
        "自己用直接来「订阅链接」复制或扫码；要分给朋友，先去「用户」页给他建个账号并设好流量额度。",
        "page-content",
      ),
      route: "/links",
      action: "打开订阅链接",
    },
    {
      ...step(
        "client",
        "6. 客户端导入并验证能上网",
        "把地址导入代理软件更新一下，选节点打开网页确认能连上。拉取成功只说明拿到了节点列表，真遇到断线就去「运行观测」看报错原因。",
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
        "服务端分流": "配置这台 VPS 的服务端出站分流规则与目标出口；改动经内核检查通过后下发，失败保留上一份有效配置。",
        "内核": "可为这台 VPS 锁定内核版本，不锁定时跟随默认版本；诊断与重启后等待配置回执。",
        "证书": "管理此 VPS 的节点证书与 Cloudflare 托管域名记录；控制台 HTTPS 证书由反代单独维护。",
        "流量": "查看这台 VPS 的历史流量趋势、按日统计与基准体检（出网带宽、三网回程、落地 RTT 与 IP 纯净度）；缺失数据保持未知。",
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
      version: 4,
      title: "公开页面",
      steps: [
        step(
          "browse",
          "浏览公开内容",
          "公开页仅展示管理员公开发布的说明、状态看板与留言板，控制台管理权限不会因此外泄。",
          "public-content",
        ),
      ],
    };
  }
  const info = pages[path];
  if (!info) return null;
  const allowed = ["/my/nodes", "/my/exits", "/my/devices", "/links", "/proxy", "/security", "/my/codes"];
  if (identity.role !== "admin" && !allowed.includes(path)) return null;
  const guide = overview(`page:${path}`, info[0], info[1], info[2]);
  if (path === "/proxies") {
    guide.steps = [step("library", "查看落地代理与引用", info[1], "proxy-library"), step("add", "添加与管理落地代理", info[2], "add-proxy")];
  }
  if (path === "/proxy") {
    guide.steps.push(
      step(
        "scenario-advisor",
        "智能场景编排",
        "系统会自动区分 AI 专线固定落地与日常大流量节点，帮你识别当前场景的就绪项与待完善建议。",
        "scenario-advisor",
      ),
      step(
        "scenario-apply",
        "按推荐配置（先预览再应用）",
        "点击「按推荐配置」会先打开预览弹窗列出将要调整的分组与分流规则，确认无误后再应用；客户端下次更新订阅时生效。",
        "scenario-apply-btn",
      ),
    );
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
