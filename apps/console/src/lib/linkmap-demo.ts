// 关系视图与全球客户端地图演示数据（仅 import.meta.env.DEV 下由切换条启用，生产构建不包含入口）。
// 覆盖 7 种场景：normal 正常、scale 规模 600（600 客户端 / 80 城市 / 6 VPS / 15 出口）、stale VPS 数据中断、
// exit_failed 出口验证失败、city_degraded 某城市失败率高、unsplit 全部分城市未知（Xray 情形）、empty 空。
// 所有场景均支持 admin=false（普通用户视角）：仅返回本人设备城市，不返回 ASN / org / 管理员出口地址 / 未使用出口。
import { LiveStore, type LinkMap, type MapClientPlace, type MapExit, type MapGate, type MapPath, type MapRule, type Rate } from "./linkmap";

export type LinkMapDemoScenario =
  | "normal"
  | "scale"
  | "stale"
  | "exit_failed"
  | "city_degraded"
  | "unsplit"
  | "node_scoped"
  | "unsupported_kernel"
  | "empty";

export const LINKMAP_DEMO_SCENARIOS: readonly { id: LinkMapDemoScenario; label: string }[] = [
  { id: "normal", label: "正常" },
  { id: "scale", label: "规模 600" },
  { id: "stale", label: "数据中断" },
  { id: "exit_failed", label: "出口失败" },
  { id: "city_degraded", label: "城市高失败" },
  { id: "unsplit", label: "分城市未知" },
  { id: "node_scoped", label: "节点级未归属" },
  { id: "unsupported_kernel", label: "内核不支持" },
  { id: "empty", label: "空" },
];

export const LINKMAP_DEMO_SCENARIO_IDS = new Set<string>(LINKMAP_DEMO_SCENARIOS.map((s) => s.id));

export function parseLinkMapDemoScenario(raw: string | null | undefined): LinkMapDemoScenario | null {
  if (!raw || !LINKMAP_DEMO_SCENARIO_IDS.has(raw)) return null;
  return raw as LinkMapDemoScenario;
}

interface CitySeed {
  country: string;
  country_name: string;
  city: string;
  lat: number;
  lon: number;
  province?: string;
  carriers?: readonly ("ct" | "cu" | "cm" | "other")[];
  asns: readonly { asn: number; org: string }[];
  colos: readonly string[];
}

// 80 个全球真实城市（含国内省市运营商与海外主要节点城市）
const WORLD_CITIES: readonly CitySeed[] = [
  // 中国大陆 20 城
  { country: "CN", country_name: "中国", city: "上海", province: "上海", lat: 31.23, lon: 121.47, carriers: ["ct", "cu", "cm"], asns: [{ asn: 4134, org: "Chinanet" }, { asn: 4837, org: "China169" }, { asn: 9808, org: "CMNET" }], colos: ["HKG", "NRT", "SJC"] },
  { country: "CN", country_name: "中国", city: "北京", province: "北京", lat: 39.9, lon: 116.41, carriers: ["cu", "ct", "cm"], asns: [{ asn: 4808, org: "CNCGROUP-BJ" }, { asn: 4847, org: "Chinanet-BJ" }, { asn: 56048, org: "CMNET-BJ" }], colos: ["HKG", "SJC", "ICN"] },
  { country: "CN", country_name: "中国", city: "深圳", province: "广东", lat: 22.54, lon: 114.06, carriers: ["ct", "cm", "cu"], asns: [{ asn: 4134, org: "Chinanet-GD" }, { asn: 56040, org: "CMNET-GD" }], colos: ["HKG", "SIN"] },
  { country: "CN", country_name: "中国", city: "广州", province: "广东", lat: 23.13, lon: 113.26, carriers: ["ct", "cu", "cm"], asns: [{ asn: 4134, org: "Chinanet-GD" }, { asn: 17816, org: "China169-GD" }], colos: ["HKG", "SIN"] },
  { country: "CN", country_name: "中国", city: "杭州", province: "浙江", lat: 30.27, lon: 120.15, carriers: ["ct", "cm"], asns: [{ asn: 4134, org: "Chinanet-ZJ" }, { asn: 56046, org: "CMNET-ZJ" }], colos: ["HKG", "NRT"] },
  { country: "CN", country_name: "中国", city: "成都", province: "四川", lat: 30.57, lon: 104.07, carriers: ["ct", "cm", "cu"], asns: [{ asn: 4134, org: "Chinanet-SC" }, { asn: 9808, org: "CMNET-SC" }], colos: ["HKG", "SIN"] },
  { country: "CN", country_name: "中国", city: "南京", province: "江苏", lat: 32.06, lon: 118.8, carriers: ["ct", "cu"], asns: [{ asn: 4134, org: "Chinanet-JS" }, { asn: 4837, org: "China169-JS" }], colos: ["NRT", "HKG"] },
  { country: "CN", country_name: "中国", city: "武汉", province: "湖北", lat: 30.59, lon: 114.31, carriers: ["ct", "cm"], asns: [{ asn: 4134, org: "Chinanet-HB" }, { asn: 9808, org: "CMNET-HB" }], colos: ["HKG", "NRT"] },
  { country: "CN", country_name: "中国", city: "西安", province: "陕西", lat: 34.34, lon: 108.94, carriers: ["ct", "cu"], asns: [{ asn: 4134, org: "Chinanet-SN" }, { asn: 4837, org: "China169-SN" }], colos: ["HKG", "SJC"] },
  { country: "CN", country_name: "中国", city: "重庆", province: "重庆", lat: 29.56, lon: 106.55, carriers: ["ct", "cm"], asns: [{ asn: 4134, org: "Chinanet-CQ" }], colos: ["HKG", "SIN"] },
  { country: "CN", country_name: "中国", city: "天津", province: "天津", lat: 39.08, lon: 117.2, carriers: ["cu", "cm"], asns: [{ asn: 4837, org: "China169-TJ" }], colos: ["ICN", "SJC"] },
  { country: "CN", country_name: "中国", city: "苏州", province: "江苏", lat: 31.3, lon: 120.59, carriers: ["ct", "cm"], asns: [{ asn: 4134, org: "Chinanet-JS" }], colos: ["NRT", "HKG"] },
  { country: "CN", country_name: "中国", city: "厦门", province: "福建", lat: 24.48, lon: 118.09, carriers: ["ct", "cu"], asns: [{ asn: 4134, org: "Chinanet-FJ" }], colos: ["HKG", "TPE"] },
  { country: "CN", country_name: "中国", city: "青岛", province: "山东", lat: 36.07, lon: 120.38, carriers: ["cu", "cm"], asns: [{ asn: 4837, org: "China169-SD" }], colos: ["ICN", "NRT"] },
  { country: "CN", country_name: "中国", city: "长沙", province: "湖南", lat: 28.23, lon: 112.94, carriers: ["ct", "cm"], asns: [{ asn: 4134, org: "Chinanet-HN" }], colos: ["HKG"] },
  { country: "CN", country_name: "中国", city: "大连", province: "辽宁", lat: 38.91, lon: 121.61, carriers: ["cu", "ct"], asns: [{ asn: 4837, org: "China169-LN" }], colos: ["ICN", "NRT"] },
  { country: "CN", country_name: "中国", city: "郑州", province: "河南", lat: 34.75, lon: 113.62, carriers: ["cu", "cm"], asns: [{ asn: 4837, org: "China169-HA" }], colos: ["HKG", "SJC"] },
  { country: "CN", country_name: "中国", city: "昆明", province: "云南", lat: 25.04, lon: 102.71, carriers: ["ct", "cm"], asns: [{ asn: 4134, org: "Chinanet-YN" }], colos: ["SIN", "HKG"] },
  { country: "CN", country_name: "中国", city: "沈阳", province: "辽宁", lat: 41.8, lon: 123.43, carriers: ["cu", "cm"], asns: [{ asn: 4837, org: "China169-LN" }], colos: ["ICN", "NRT"] },
  { country: "CN", country_name: "中国", city: "乌鲁木齐", province: "新疆", lat: 43.83, lon: 87.62, carriers: ["ct", "cm"], asns: [{ asn: 4134, org: "Chinanet-XJ" }], colos: ["FRA", "HKG"] },
  // 东亚 / 东南亚 16 城
  { country: "HK", country_name: "中国香港", city: "香港", lat: 22.32, lon: 114.17, asns: [{ asn: 4515, org: "PCCW Global" }, { asn: 9269, org: "HKBN" }], colos: ["HKG"] },
  { country: "TW", country_name: "中国台湾", city: "台北", lat: 25.03, lon: 121.56, asns: [{ asn: 3462, org: "HiNet" }, { asn: 9924, org: "TFN" }], colos: ["TPE", "HKG"] },
  { country: "TW", country_name: "中国台湾", city: "高雄", lat: 22.63, lon: 120.3, asns: [{ asn: 3462, org: "HiNet" }], colos: ["TPE"] },
  { country: "JP", country_name: "日本", city: "东京", lat: 35.68, lon: 139.69, asns: [{ asn: 4713, org: "NTT OCN" }, { asn: 2516, org: "KDDI" }, { asn: 17676, org: "SoftBank" }], colos: ["NRT"] },
  { country: "JP", country_name: "日本", city: "大阪", lat: 34.69, lon: 135.5, asns: [{ asn: 4713, org: "NTT OCN" }, { asn: 2497, org: "IIJ" }], colos: ["KIX", "NRT"] },
  { country: "JP", country_name: "日本", city: "福冈", lat: 33.59, lon: 130.4, asns: [{ asn: 2516, org: "KDDI" }], colos: ["KIX"] },
  { country: "KR", country_name: "韩国", city: "首尔", lat: 37.57, lon: 126.98, asns: [{ asn: 4766, org: "Korea Telecom" }, { asn: 9318, org: "SK Broadband" }], colos: ["ICN"] },
  { country: "KR", country_name: "韩国", city: "釜山", lat: 35.18, lon: 129.08, asns: [{ asn: 4766, org: "Korea Telecom" }], colos: ["ICN"] },
  { country: "SG", country_name: "新加坡", city: "新加坡", lat: 1.35, lon: 103.82, asns: [{ asn: 7473, org: "Singtel" }, { asn: 4657, org: "StarHub" }], colos: ["SIN"] },
  { country: "MY", country_name: "马来西亚", city: "吉隆坡", lat: 3.14, lon: 101.69, asns: [{ asn: 4788, org: "TM Net" }], colos: ["KUL", "SIN"] },
  { country: "TH", country_name: "泰国", city: "曼谷", lat: 13.76, lon: 100.5, asns: [{ asn: 45430, org: "SBN-IIG" }], colos: ["BKK", "SIN"] },
  { country: "VN", country_name: "越南", city: "胡志明市", lat: 10.82, lon: 106.63, asns: [{ asn: 7552, org: "Viettel" }], colos: ["SGN", "SIN"] },
  { country: "VN", country_name: "越南", city: "河内", lat: 21.03, lon: 105.85, asns: [{ asn: 45899, org: "VNPT" }], colos: ["HAN", "HKG"] },
  { country: "ID", country_name: "印度尼西亚", city: "雅加达", lat: -6.21, lon: 106.85, asns: [{ asn: 7713, org: "Telkom Indonesia" }], colos: ["CGK", "SIN"] },
  { country: "PH", country_name: "菲律宾", city: "马尼拉", lat: 14.6, lon: 120.98, asns: [{ asn: 9299, org: "PLDT" }], colos: ["MNL", "HKG"] },
  { country: "IN", country_name: "印度", city: "孟买", lat: 19.08, lon: 72.88, asns: [{ asn: 45609, org: "Bharti Airtel" }, { asn: 55836, org: "Reliance Jio" }], colos: ["BOM", "SIN"] },
  // 大洋洲 / 南亚 / 中东 8 城
  { country: "IN", country_name: "印度", city: "班加罗尔", lat: 12.97, lon: 77.59, asns: [{ asn: 24560, org: "Bharti Airtel" }], colos: ["BLR", "SIN"] },
  { country: "AU", country_name: "澳大利亚", city: "悉尼", lat: -33.87, lon: 151.21, asns: [{ asn: 1221, org: "Telstra" }, { asn: 4804, org: "Optus" }], colos: ["SYD"] },
  { country: "AU", country_name: "澳大利亚", city: "墨尔本", lat: -37.81, lon: 144.96, asns: [{ asn: 1221, org: "Telstra" }], colos: ["MEL", "SYD"] },
  { country: "NZ", country_name: "新西兰", city: "奥克兰", lat: -36.85, lon: 174.76, asns: [{ asn: 4771, org: "Spark NZ" }], colos: ["AKL"] },
  { country: "AE", country_name: "阿联酋", city: "迪拜", lat: 25.2, lon: 55.27, asns: [{ asn: 5384, org: "Etisalat" }], colos: ["DXB"] },
  { country: "TR", country_name: "土耳其", city: "伊斯坦布尔", lat: 41.01, lon: 28.98, asns: [{ asn: 9121, org: "Turk Telekom" }], colos: ["IST"] },
  { country: "IL", country_name: "以色列", city: "特拉维夫", lat: 32.09, lon: 34.78, asns: [{ asn: 8551, org: "Bezeq" }], colos: ["TLV"] },
  { country: "SA", country_name: "沙特阿拉伯", city: "利雅得", lat: 24.71, lon: 46.68, asns: [{ asn: 25019, org: "STC" }], colos: ["RUH"] },
  // 欧洲 18 城
  { country: "GB", country_name: "英国", city: "伦敦", lat: 51.51, lon: -0.13, asns: [{ asn: 2856, org: "BT" }, { asn: 5089, org: "Virgin Media" }], colos: ["LHR"] },
  { country: "GB", country_name: "英国", city: "曼彻斯特", lat: 53.48, lon: -2.24, asns: [{ asn: 5607, org: "Sky UK" }], colos: ["MAN", "LHR"] },
  { country: "DE", country_name: "德国", city: "法兰克福", lat: 50.11, lon: 8.68, asns: [{ asn: 3320, org: "Deutsche Telekom" }, { asn: 24940, org: "Hetzner" }], colos: ["FRA"] },
  { country: "DE", country_name: "德国", city: "柏林", lat: 52.52, lon: 13.41, asns: [{ asn: 3320, org: "Deutsche Telekom" }], colos: ["TXL", "FRA"] },
  { country: "DE", country_name: "德国", city: "慕尼黑", lat: 48.14, lon: 11.58, asns: [{ asn: 6805, org: "Telefonica DE" }], colos: ["MUC", "FRA"] },
  { country: "FR", country_name: "法国", city: "巴黎", lat: 48.86, lon: 2.35, asns: [{ asn: 3215, org: "Orange" }, { asn: 12322, org: "Free SAS" }], colos: ["CDG"] },
  { country: "FR", country_name: "法国", city: "马赛", lat: 43.3, lon: 5.37, asns: [{ asn: 3215, org: "Orange" }], colos: ["MRS", "CDG"] },
  { country: "NL", country_name: "荷兰", city: "阿姆斯特丹", lat: 52.37, lon: 4.9, asns: [{ asn: 33915, org: "VodafoneZiggo" }, { asn: 1136, org: "KPN" }], colos: ["AMS"] },
  { country: "CH", country_name: "瑞士", city: "苏黎世", lat: 47.37, lon: 8.54, asns: [{ asn: 3303, org: "Swisscom" }], colos: ["ZRH"] },
  { country: "SE", country_name: "瑞典", city: "斯德哥尔摩", lat: 59.33, lon: 18.07, asns: [{ asn: 3301, org: "Telia SE" }], colos: ["ARN"] },
  { country: "NO", country_name: "挪威", city: "奥斯陆", lat: 59.91, lon: 10.75, asns: [{ asn: 2119, org: "Telenor" }], colos: ["OSL"] },
  { country: "FI", country_name: "芬兰", city: "赫尔辛基", lat: 60.17, lon: 24.94, asns: [{ asn: 1759, org: "Telia FI" }], colos: ["HEL"] },
  { country: "IT", country_name: "意大利", city: "米兰", lat: 45.46, lon: 9.19, asns: [{ asn: 3269, org: "TIM" }], colos: ["MXP"] },
  { country: "ES", country_name: "西班牙", city: "马德里", lat: 40.42, lon: -3.7, asns: [{ asn: 3352, org: "Telefonica ES" }], colos: ["MAD"] },
  { country: "PL", country_name: "波兰", city: "华沙", lat: 52.23, lon: 21.01, asns: [{ asn: 5617, org: "Orange PL" }], colos: ["WAW"] },
  { country: "AT", country_name: "奥地利", city: "维也纳", lat: 48.21, lon: 16.37, asns: [{ asn: 8447, org: "A1 Telekom" }], colos: ["VIE"] },
  { country: "IE", country_name: "爱尔兰", city: "都柏林", lat: 53.35, lon: -6.26, asns: [{ asn: 5466, org: "Eir" }], colos: ["DUB"] },
  { country: "RU", country_name: "俄罗斯", city: "莫斯科", lat: 55.76, lon: 37.62, asns: [{ asn: 12389, org: "Rostelecom" }], colos: ["DME", "FRA"] },
  // 北美 12 城
  { country: "US", country_name: "美国", city: "洛杉矶", lat: 34.05, lon: -118.24, asns: [{ asn: 7922, org: "Comcast" }, { asn: 7018, org: "AT&T" }], colos: ["LAX"] },
  { country: "US", country_name: "美国", city: "旧金山", lat: 37.77, lon: -122.42, asns: [{ asn: 7922, org: "Comcast" }, { asn: 20115, org: "Charter" }], colos: ["SFO", "SJC"] },
  { country: "US", country_name: "美国", city: "西雅图", lat: 47.61, lon: -122.33, asns: [{ asn: 7922, org: "Comcast" }], colos: ["SEA"] },
  { country: "US", country_name: "美国", city: "纽约", lat: 40.71, lon: -74.01, asns: [{ asn: 701, org: "Verizon" }, { asn: 11427, org: "Spectrum" }], colos: ["EWR", "JFK"] },
  { country: "US", country_name: "美国", city: "芝加哥", lat: 41.88, lon: -87.63, asns: [{ asn: 7922, org: "Comcast" }], colos: ["ORD"] },
  { country: "US", country_name: "美国", city: "达拉斯", lat: 32.78, lon: -96.8, asns: [{ asn: 7018, org: "AT&T" }], colos: ["DFW"] },
  { country: "US", country_name: "美国", city: "迈阿密", lat: 25.76, lon: -80.19, asns: [{ asn: 7922, org: "Comcast" }], colos: ["MIA"] },
  { country: "US", country_name: "美国", city: "波士顿", lat: 42.36, lon: -71.06, asns: [{ asn: 701, org: "Verizon" }], colos: ["BOS"] },
  { country: "US", country_name: "美国", city: "阿什本", lat: 39.04, lon: -77.49, asns: [{ asn: 14618, org: "AWS-East" }], colos: ["IAD"] },
  { country: "CA", country_name: "加拿大", city: "温哥华", lat: 49.28, lon: -123.12, asns: [{ asn: 852, org: "Telus" }], colos: ["YVR"] },
  { country: "CA", country_name: "加拿大", city: "多伦多", lat: 43.65, lon: -79.38, asns: [{ asn: 577, org: "Bell Canada" }], colos: ["YYZ"] },
  { country: "MX", country_name: "墨西哥", city: "墨西哥城", lat: 19.43, lon: -99.13, asns: [{ asn: 8151, org: "Uninet" }], colos: ["MEX"] },
  // 南美 / 非洲 6 城
  { country: "BR", country_name: "巴西", city: "圣保罗", lat: -23.55, lon: -46.63, asns: [{ asn: 28573, org: "Claro BR" }, { asn: 26599, org: "Vivo" }], colos: ["GRU"] },
  { country: "BR", country_name: "巴西", city: "里约热内卢", lat: -22.91, lon: -43.17, asns: [{ asn: 28573, org: "Claro BR" }], colos: ["GIG", "GRU"] },
  { country: "AR", country_name: "阿根廷", city: "布宜诺斯艾利斯", lat: -34.6, lon: -58.38, asns: [{ asn: 7303, org: "Telecom AR" }], colos: ["EZE"] },
  { country: "CL", country_name: "智利", city: "圣地亚哥", lat: -33.45, lon: -70.67, asns: [{ asn: 27651, org: "Entel" }], colos: ["SCL"] },
  { country: "ZA", country_name: "南非", city: "约翰内斯堡", lat: -26.2, lon: 28.05, asns: [{ asn: 37457, org: "Telkom SA" }], colos: ["JNB"] },
  { country: "EG", country_name: "埃及", city: "开罗", lat: 30.04, lon: 31.24, asns: [{ asn: 8452, org: "TE Data" }], colos: ["CAI"] },
];

// 确定性伪随机，保证渲染、测试与截图可复现
function makeRng(seed: number) {
  let s = seed >>> 0;
  return () => {
    s = (s * 1664525 + 1013904223) >>> 0;
    return s / 0x100000000;
  };
}

function seedRate(store: LiveStore, kind: "path" | "exit" | "net", key: string | number, bps: number | null, at: number) {
  if (bps === null) return;
  const r: Rate = { up: Math.round(bps * 0.25), down: Math.round(bps * 0.75) };
  const map = kind === "path" ? store.paths : kind === "exit" ? store.exits : store.nets;
  const series = { at: [at - 4000, at - 2000, at], v: [bps * 0.9, bps * 1.05, bps], last: r };
  (map as Map<string | number, typeof series>).set(key, series);
}

function baseNormalGates(): MapGate[] {
  return [
    {
      id: 1,
      name: "东京主节点",
      online: true,
      entry: true,
      state: "applied",
      version: "v0.9.4",
      kernels: { xray: "25.4.30", "sing-box": "1.11.4" },
      place: { known: true, city: "东京", country: "JP", ip: "198.51.100.11", org: "Demo Cloud JP", asn: 64501, lat: 35.68, lon: 139.69 },
      host: { cpu_percent: 18.4, load1: 0.32, mem_used: 612_000_000, mem_total: 2_048_000_000, disk_used: 9_800_000_000, disk_total: 40_000_000_000 },
      nodes: [
        { id: 101, role: "client", name: "inbound vless", protocol: "vless", network: "tcp", security: "reality", port: 443, kernel: "xray", enabled: true, users: 2 },
        { id: 102, role: "client", name: "hy2-mobile", protocol: "hysteria2", network: "udp", security: "tls", port: 8443, kernel: "sing-box", enabled: true, users: 1 },
      ],
    },
    {
      id: 2,
      name: "东京-1",
      online: true,
      entry: true,
      state: "applied",
      version: "v0.9.4",
      kernels: { xray: "25.4.30" },
      place: { known: true, city: "洛杉矶", country: "US", ip: "198.51.100.22", org: "Demo Cloud US", asn: 64502, lat: 34.05, lon: -118.24 },
      host: { cpu_percent: 24.7, load1: 0.45, mem_used: 780_000_000, mem_total: 2_048_000_000, disk_used: 12_400_000_000, disk_total: 40_000_000_000 },
      nodes: [
        { id: 201, role: "client", name: "inbound vless", protocol: "vless", network: "tcp", security: "reality", port: 443, kernel: "xray", enabled: true, users: 1 },
        { id: 202, role: "client", name: "美东入口", protocol: "vless", network: "ws", security: "tls", port: 2083, kernel: "xray", enabled: true, users: 1 },
      ],
    },
    {
      id: 3,
      name: "美国三网",
      online: true,
      entry: true,
      state: "applied",
      version: "v0.9.4",
      kernels: { xray: "25.4.30", "sing-box": "1.11.4" },
      place: { known: true, city: "圣何塞", country: "US", ip: "203.0.113.33", org: "Demo Net US", asn: 64503, lat: 37.33, lon: -121.89 },
      host: { cpu_percent: 12.1, load1: 0.19, mem_used: 480_000_000, mem_total: 2_048_000_000, disk_used: 8_100_000_000, disk_total: 40_000_000_000 },
      nodes: [
        { id: 301, role: "client", name: "us-vless", protocol: "vless", network: "tcp", security: "reality", port: 443, kernel: "xray", enabled: true, users: 1 },
        { id: 309, role: "relay", name: "relay-uot", protocol: "vless", network: "uot", security: "none", port: null, kernel: "sing-box", enabled: true },
      ],
    },
  ];
}

function buildNormal(now: number): {
  map: LinkMap;
  rates: Map<string, number | null>;
  staleGates: number[];
} {
  const gates = baseNormalGates();
  const verified = new Date(now - 240_000).toISOString();
  const recent = (secAgo: number) => new Date(now - secAgo * 1000).toISOString();
  const exits: MapExit[] = [
    {
      id: "exit:1@1",
      exit_ref: 1,
      kind: "direct",
      label: "direct · 东京",
      sub: "东京主节点 本机直连",
      from_gate: 1,
      owner: "admin",
      address: "198.51.100.11",
      place: { known: true, city: "东京", country: "JP", lat: 35.68, lon: 139.69 },
      probe: { ok: true, mode: "proxy", udp: true, latency_ms: 14, at: verified },
      bindings: [{ gate_id: 1, status: "applied", verified_at: verified }],
      link: "/proxies?exit=1",
    },
    {
      id: "exit:2@2",
      exit_ref: 2,
      kind: "direct",
      label: "direct · 洛杉矶",
      sub: "东京-1 本机直连",
      from_gate: 2,
      owner: "admin",
      address: "198.51.100.22",
      place: { known: true, city: "洛杉矶", country: "US", lat: 34.05, lon: -118.24 },
      probe: { ok: true, mode: "proxy", udp: true, latency_ms: 19, at: verified },
      bindings: [{ gate_id: 2, status: "applied", verified_at: verified }],
      link: "/proxies?exit=2",
    },
    {
      id: "exit:11@1",
      exit_ref: 11,
      kind: "socks5",
      label: "小黄鸡-jp-kagoya",
      sub: "日本 · :41082 · 备用住宅",
      remark: "备用住宅",
      from_gate: 1,
      owner: "admin",
      address: "198.51.100.88",
      port: 41082,
      place: { known: true, city: "东京", country: "JP", lat: 35.68, lon: 139.69 },
      probe: { ok: true, mode: "proxy", udp: true, latency_ms: 48, at: verified },
      bindings: [{ gate_id: 1, status: "applied", verified_at: verified }],
      link: "/proxies?exit=11",
    },
    {
      id: "exit:12@1",
      exit_ref: 12,
      kind: "socks5",
      label: "小黄鸡-jp-kagoya",
      sub: "日本 · :42190 · 流媒体主线",
      remark: "流媒体主线",
      from_gate: 1,
      owner: "admin",
      address: "198.51.100.89",
      port: 42190,
      place: { known: true, city: "大阪", country: "JP", lat: 34.69, lon: 135.5 },
      probe: { ok: true, mode: "proxy", udp: true, latency_ms: 53, at: verified },
      bindings: [
        { gate_id: 1, status: "applied", verified_at: verified },
        { gate_id: 2, status: "waiting", reason: "配置下发中，等待回执" },
      ],
      link: "/proxies?exit=12",
    },
    {
      id: "exit:12@2",
      exit_ref: 12,
      kind: "socks5",
      label: "小黄鸡-jp-kagoya",
      sub: "日本 · :42190 · 流媒体主线",
      remark: "流媒体主线",
      from_gate: 2,
      owner: "admin",
      address: "198.51.100.89",
      port: 42190,
      place: { known: true, city: "大阪", country: "JP", lat: 34.69, lon: 135.5 },
      probe: { ok: true, mode: "proxy", udp: true, latency_ms: 53, at: verified },
      bindings: [
        { gate_id: 1, status: "applied", verified_at: verified },
        { gate_id: 2, status: "waiting", reason: "配置下发中，等待回执" },
      ],
      link: "/proxies?exit=12",
    },
    {
      id: "exit:15@2",
      exit_ref: 15,
      kind: "http",
      label: "美东 HTTP",
      sub: "美国 · :8080 · 办公白名单",
      remark: "办公白名单",
      from_gate: 2,
      owner: "admin",
      address: "203.0.113.55",
      port: 8080,
      place: { known: true, city: "纽约", country: "US", lat: 40.71, lon: -74.01 },
      probe: { ok: true, mode: "proxy", udp: false, latency_ms: 76, at: verified },
      bindings: [{ gate_id: 2, status: "applied", verified_at: verified }],
      link: "/proxies?exit=15",
    },
    {
      id: "exit:19@1",
      exit_ref: 19,
      kind: "node",
      label: "跨 VPS 中转 → 美国三网",
      sub: "圣何塞 · relay-uot",
      from_gate: 1,
      to_gate: 3,
      to_node: 309,
      owner: "admin",
      address: "203.0.113.33",
      place: { known: true, city: "圣何塞", country: "US", lat: 37.33, lon: -121.89 },
      probe: { ok: true, mode: "proxy", udp: true, latency_ms: 112, at: verified },
      bindings: [{ gate_id: 1, status: "applied", verified_at: verified }],
      link: "/proxies?exit=19",
    },
    {
      id: "exit:24@3",
      exit_ref: 24,
      kind: "socks5",
      label: "bob-家宽住宅",
      sub: "台湾 · :10811 · 用户自建",
      remark: "自建家宽",
      from_gate: 3,
      owner: "self",
      address: "198.51.100.71",
      port: 10811,
      place: { known: true, city: "台北", country: "TW", lat: 25.03, lon: 121.56 },
      probe: { ok: true, mode: "proxy", udp: true, latency_ms: 138, at: verified },
      bindings: [{ gate_id: 3, status: "applied", verified_at: verified }],
      link: "/proxies?exit=24",
    },
  ];
  const paths: MapPath[] = [
    { id: "p:1:101:1", user_id: 1, user: "你", link_id: 1, link: "主力手机订阅", node_id: 101, node: "inbound vless", gate_id: 1, route: "direct", exit_id: "exit:1@1", today_bytes: 4_820_000_000 },
    { id: "p:1:102:2", user_id: 1, user: "你", link_id: 2, link: "桌面分流订阅", node_id: 102, node: "hy2-mobile", gate_id: 1, route: "nodechain", exit_id: "exit:19@1", today_bytes: 5_430_000_000 },
    { id: "p:1:201:6", user_id: 1, user: "你", link_id: 6, link: "iPad 差旅订阅", node_id: 201, node: "inbound vless", gate_id: 2, route: "nodechain", exit_id: "exit:15@2", today_bytes: 2_380_000_000 },
    { id: "p:2:201:3", user_id: 2, user: "alice", link_id: 3, link: "Mac 办公订阅", node_id: 201, node: "inbound vless", gate_id: 2, route: "direct", exit_id: "exit:2@2", today_bytes: 8_310_000_000 },
    { id: "p:2:202:4", user_id: 2, user: "alice", link_id: 4, link: "美东 HTTP 专线", node_id: 202, node: "美东入口", gate_id: 2, route: "nodechain", exit_id: "exit:15@2", today_bytes: 2_150_000_000 },
    { id: "p:3:301:5", user_id: 3, user: "bob", link_id: 5, link: "客厅 AppleTV", node_id: 301, node: "us-vless", gate_id: 3, chain_id: 7, chain: "bob-住宅链", route: "chain", exit_id: "exit:24@3", today_bytes: 6_720_000_000 },
  ];
  const rules: MapRule[] = [
    { id: 1, gate_id: 1, node_id: 101, priority: 1001, domain: "*.netflix.com", label: "*.netflix.com", exit_id: "exit:12@1", enabled: true },
    { id: 2, gate_id: 1, node_id: 101, priority: 1002, domain: "*.dmm.com", label: "*.dmm.com", exit_id: "exit:11@1", enabled: true },
    { id: 3, gate_id: 2, node_id: 201, priority: 1003, domain: "*.abema.tv", label: "*.abema.tv", exit_id: "exit:12@2", enabled: true },
  ];
  const clientPlaces: MapClientPlace[] = [
    {
      id: "cp:1:CN-sh",
      link_id: 1,
      link: "主力手机订阅",
      user_id: 1,
      user: "你",
      gate_id: 1,
      node_id: 101,
      exit_id: "exit:1@1",
      via: "direct",
      country: "CN",
      country_name: "中国",
      province: "上海",
      city: "上海",
      lat: 31.23,
      lon: 121.47,
      asn: 4134,
      org: "Chinanet",
      carrier: "ct",
      conns: 18,
      rate: 1_842_000,
      rate_split: "exact",
      bytes: 4_820_000_000,
      errors: 0,
      low_goodput: 0,
      last_seen_at: recent(8),
    },
    {
      id: "cp:2:CN-sz",
      link_id: 2,
      link: "桌面分流订阅",
      user_id: 1,
      user: "你",
      gate_id: 1,
      node_id: 102,
      exit_id: "exit:19@1",
      via: "edge",
      country: "CN",
      country_name: "中国",
      province: "广东",
      city: "深圳",
      lat: 22.54,
      lon: 114.06,
      asn: 9808,
      org: "CMNET-GD",
      carrier: "cm",
      colo: "HKG",
      conns: 31,
      rate: 9_620_000,
      rate_split: "exact",
      bytes: 5_430_000_000,
      errors: 1,
      low_goodput: 0,
      last_seen_at: recent(3),
    },
    {
      id: "cp:6:JP-tyo",
      link_id: 6,
      link: "iPad 差旅订阅",
      user_id: 1,
      user: "你",
      gate_id: 2,
      node_id: 201,
      exit_id: "exit:15@2",
      via: "direct",
      country: "JP",
      country_name: "日本",
      city: "东京",
      lat: 35.68,
      lon: 139.69,
      asn: 4713,
      org: "NTT OCN",
      conns: 9,
      rate: 940_000,
      rate_split: "exact",
      bytes: 2_380_000_000,
      errors: 0,
      low_goodput: 0,
      last_seen_at: recent(21),
    },
    {
      id: "cp:3:US-lax",
      link_id: 3,
      link: "Mac 办公订阅",
      user_id: 2,
      user: "alice",
      gate_id: 2,
      node_id: 201,
      exit_id: "exit:2@2",
      via: "direct",
      country: "US",
      country_name: "美国",
      city: "洛杉矶",
      lat: 34.05,
      lon: -118.24,
      asn: 7922,
      org: "Comcast",
      conns: 24,
      rate: 3_240_000,
      rate_split: "exact",
      bytes: 8_310_000_000,
      errors: 0,
      low_goodput: 0,
      last_seen_at: recent(5),
    },
    {
      id: "cp:3:GB-lon",
      link_id: 3,
      link: "Mac 办公订阅",
      user_id: 2,
      user: "alice",
      gate_id: 2,
      node_id: 201,
      exit_id: "exit:2@2",
      via: "edge",
      country: "GB",
      country_name: "英国",
      city: "伦敦",
      lat: 51.51,
      lon: -0.13,
      asn: 2856,
      org: "BT",
      colo: "LHR",
      conns: 7,
      rate: 620_000,
      rate_split: "exact",
      bytes: 1_210_000_000,
      errors: 0,
      low_goodput: 1,
      last_seen_at: recent(16),
    },
    {
      id: "cp:4:CN-bj",
      link_id: 4,
      link: "美东 HTTP 专线",
      user_id: 2,
      user: "alice",
      gate_id: 2,
      node_id: 202,
      exit_id: "exit:15@2",
      via: "edge",
      country: "CN",
      country_name: "中国",
      province: "北京",
      city: "北京",
      lat: 39.9,
      lon: 116.41,
      asn: 4808,
      org: "CNCGROUP-BJ",
      carrier: "cu",
      colo: "SJC",
      conns: 11,
      rate: 412_000,
      rate_split: "exact",
      bytes: 2_150_000_000,
      errors: 0,
      low_goodput: 0,
      last_seen_at: recent(12),
    },
    {
      id: "cp:5:TW-tpe",
      link_id: 5,
      link: "客厅 AppleTV",
      user_id: 3,
      user: "bob",
      gate_id: 3,
      node_id: 301,
      exit_id: "exit:24@3",
      via: "direct",
      country: "TW",
      country_name: "中国台湾",
      city: "台北",
      lat: 25.03,
      lon: 121.56,
      asn: 3462,
      org: "HiNet",
      conns: 14,
      rate: 4_530_000,
      rate_split: "exact",
      bytes: 6_720_000_000,
      errors: 0,
      low_goodput: 0,
      last_seen_at: recent(6),
    },
    {
      id: "cp:5:SG-sin",
      link_id: 5,
      link: "客厅 AppleTV",
      user_id: 3,
      user: "bob",
      gate_id: 1,
      node_id: 101,
      exit_id: "exit:12@1",
      via: "edge",
      country: "SG",
      country_name: "新加坡",
      city: "新加坡",
      lat: 1.35,
      lon: 103.82,
      asn: 7473,
      org: "Singtel",
      colo: "SIN",
      conns: 6,
      rate: 1_280_000,
      rate_split: "exact",
      bytes: 980_000_000,
      errors: 0,
      low_goodput: 0,
      last_seen_at: recent(34),
    },
    {
      id: "cp:4:DE-fra",
      link_id: 4,
      link: "美东 HTTP 专线",
      user_id: 2,
      user: "alice",
      gate_id: 2,
      node_id: 202,
      exit_id: "exit:15@2",
      via: "direct",
      country: "DE",
      country_name: "德国",
      city: "法兰克福",
      lat: 50.11,
      lon: 8.68,
      asn: 3320,
      org: "Deutsche Telekom",
      conns: 5,
      rate: 780_000,
      rate_split: "exact",
      bytes: 640_000_000,
      errors: 0,
      low_goodput: 0,
      last_seen_at: recent(19),
    },
    // 重合点测试：同在东京的客户端与 东京主节点 + direct·东京 出口
    {
      id: "cp:3:JP-tyo-2",
      link_id: 3,
      link: "Mac 办公订阅",
      user_id: 2,
      user: "alice",
      gate_id: 1,
      node_id: 101,
      exit_id: "exit:1@1",
      via: "direct",
      country: "JP",
      country_name: "日本",
      city: "东京",
      lat: 35.68,
      lon: 139.69,
      asn: 2516,
      org: "KDDI",
      conns: 12,
      rate: 2_160_000,
      rate_split: "exact",
      bytes: 1_820_000_000,
      errors: 0,
      low_goodput: 0,
      last_seen_at: recent(4),
    },
    // 位置未知条目（不应落到默认坐标）
    {
      id: "cp:7:unknown-1",
      link_id: 7,
      link: "测试备用订阅",
      user_id: 2,
      user: "alice",
      gate_id: 1,
      node_id: 101,
      exit_id: "exit:1@1",
      via: "direct",
      country: "",
      country_name: "未知",
      conns: 2,
      rate: null,
      rate_split: "unsplit",
      bytes: 12_000_000,
      errors: 0,
      low_goodput: 0,
      last_seen_at: recent(55),
    },
    {
      id: "cp:8:unknown-2",
      link_id: 8,
      link: "移动热点订阅",
      user_id: 3,
      user: "bob",
      gate_id: 3,
      node_id: 301,
      exit_id: "exit:24@3",
      via: "edge",
      country: "",
      country_name: "未知",
      colo: "HKG",
      conns: null,
      rate: null,
      rate_split: "unsplit",
      bytes: null,
      errors: null,
      low_goodput: null,
      last_seen_at: recent(90),
    },
  ];
  const rates = new Map<string, number | null>([
    ["p:1:101:1", 1_842_000],
    ["p:1:102:2", 9_620_000],
    ["p:1:201:6", 940_000],
    ["p:2:201:3", 3_240_000],
    ["p:2:202:4", 412_000],
    ["p:3:301:5", 4_530_000],
    ["exit:1@1", 4_002_000],
    ["exit:2@2", 3_240_000],
    ["exit:11@1", 428_000],
    ["exit:12@1", 1_280_000],
    ["exit:12@2", 560_000],
    ["exit:15@2", 2_132_000],
    ["exit:19@1", 9_620_000],
    ["exit:24@3", 4_530_000],
    ["net:1", 15_330_000],
    ["net:2", 5_932_000],
    ["net:3", 4_530_000],
  ]);
  const map: LinkMap = {
    admin: true,
    version: "demo-normal",
    geo: { ready: true, manifest_ready: true },
    gates,
    exits,
    paths,
    rules,
    users: [
      { id: 1, name: "你", paths: ["p:1:101:1", "p:1:102:2", "p:1:201:6"] },
      { id: 2, name: "alice", paths: ["p:2:201:3", "p:2:202:4"] },
      { id: 3, name: "bob", paths: ["p:3:301:5"] },
    ],
    unused_exits: [
      { id: 99, label: "新加坡-备用订阅", kind: "source", remark: "闲置备份" },
      { id: 98, label: "旧金山-冷备", kind: "socks5", remark: "冷备线路" },
    ],
    client_places: clientPlaces.map((cp) => ({ ...cp, scope: "link" as const })),
    client_places_unknown: 2,
    geo_coverage: [
      { source: "xray", status: "supported" },
      { source: "edgefront", status: "supported" },
    ],
  };
  return { map, rates, staleGates: [] };
}

// 规模压力场景：600 个客户端 / 80 个城市 / 6 台 VPS / 15 个出口
function buildScale600(now: number): {
  map: LinkMap;
  rates: Map<string, number | null>;
  staleGates: number[];
} {
  const rng = makeRng(20261222);
  const verified = new Date(now - 180_000).toISOString();
  const gates: MapGate[] = [
    ...baseNormalGates(),
    {
      id: 4,
      name: "新加坡核心",
      online: true,
      entry: true,
      state: "applied",
      version: "v0.9.4",
      kernels: { xray: "25.4.30", "sing-box": "1.11.4" },
      place: { known: true, city: "新加坡", country: "SG", ip: "192.0.2.44", org: "Demo SG", lat: 1.35, lon: 103.82 },
      host: { cpu_percent: 41.2, load1: 0.94, mem_used: 1_120_000_000, mem_total: 4_096_000_000 },
      nodes: [{ id: 401, role: "client", name: "sg-vless", protocol: "vless", network: "tcp", security: "reality", port: 443, kernel: "xray", enabled: true }],
    },
    {
      id: 5,
      name: "法兰克福中枢",
      online: true,
      entry: true,
      state: "applied",
      version: "v0.9.4",
      kernels: { xray: "25.4.30", "sing-box": "1.11.4" },
      place: { known: true, city: "法兰克福", country: "DE", ip: "192.0.2.55", org: "Demo EU", lat: 50.11, lon: 8.68 },
      host: { cpu_percent: 33.6, load1: 0.71, mem_used: 980_000_000, mem_total: 4_096_000_000 },
      nodes: [{ id: 501, role: "client", name: "de-hy2", protocol: "hysteria2", network: "udp", security: "tls", port: 8443, kernel: "sing-box", enabled: true }],
    },
    {
      id: 6,
      name: "圣保罗边缘",
      online: true,
      entry: true,
      state: "applied",
      version: "v0.9.4",
      kernels: { "sing-box": "1.11.4" },
      place: { known: true, city: "圣保罗", country: "BR", ip: "192.0.2.66", org: "Demo SA", lat: -23.55, lon: -46.63 },
      host: { cpu_percent: 19.5, load1: 0.34, mem_used: 620_000_000, mem_total: 2_048_000_000 },
      nodes: [{ id: 601, role: "client", name: "br-vless", protocol: "vless", network: "ws", security: "tls", port: 2053, kernel: "sing-box", enabled: true }],
    },
  ];

  const base = buildNormal(now);
  const extraExits: MapExit[] = [
    { id: "exit:3@3", exit_ref: 3, kind: "direct", label: "direct · 圣何塞", sub: "美国三网 本机直连", from_gate: 3, owner: "admin", address: "203.0.113.33", place: { known: true, city: "圣何塞", country: "US", lat: 37.33, lon: -121.89 }, probe: { ok: true, mode: "proxy", udp: true, latency_ms: 15, at: verified }, bindings: [{ gate_id: 3, status: "applied", verified_at: verified }], link: "/proxies?exit=3" },
    { id: "exit:4@4", exit_ref: 4, kind: "direct", label: "direct · 新加坡", sub: "新加坡核心 本机直连", from_gate: 4, owner: "admin", address: "192.0.2.44", place: { known: true, city: "新加坡", country: "SG", lat: 1.35, lon: 103.82 }, probe: { ok: true, mode: "proxy", udp: true, latency_ms: 11, at: verified }, bindings: [{ gate_id: 4, status: "applied", verified_at: verified }], link: "/proxies?exit=4" },
    { id: "exit:5@5", exit_ref: 5, kind: "direct", label: "direct · 法兰克福", sub: "法兰克福中枢 本机直连", from_gate: 5, owner: "admin", address: "192.0.2.55", place: { known: true, city: "法兰克福", country: "DE", lat: 50.11, lon: 8.68 }, probe: { ok: true, mode: "proxy", udp: true, latency_ms: 16, at: verified }, bindings: [{ gate_id: 5, status: "applied", verified_at: verified }], link: "/proxies?exit=5" },
    { id: "exit:6@6", exit_ref: 6, kind: "direct", label: "direct · 圣保罗", sub: "圣保罗边缘 本机直连", from_gate: 6, owner: "admin", address: "192.0.2.66", place: { known: true, city: "圣保罗", country: "BR", lat: -23.55, lon: -46.63 }, probe: { ok: true, mode: "proxy", udp: true, latency_ms: 21, at: verified }, bindings: [{ gate_id: 6, status: "applied", verified_at: verified }], link: "/proxies?exit=6" },
    { id: "exit:21@4", exit_ref: 21, kind: "socks5", label: "家宽 · 伦敦", sub: "英国 · :10811", from_gate: 5, owner: "admin", address: "198.51.100.121", port: 10811, place: { known: true, city: "伦敦", country: "GB", lat: 51.51, lon: -0.13 }, probe: { ok: true, mode: "proxy", udp: true, latency_ms: 48, at: verified }, bindings: [{ gate_id: 5, status: "applied", verified_at: verified }], link: "/proxies?exit=21" },
    { id: "exit:22@4", exit_ref: 22, kind: "source", label: "亚太测速组", sub: "新加坡 · 6 节点", from_gate: 4, owner: "admin", place: { known: true, city: "悉尼", country: "AU", lat: -33.87, lon: 151.21 }, probe: { ok: true, mode: "proxy", udp: true, latency_ms: 82, at: verified }, bindings: [{ gate_id: 4, status: "applied", verified_at: verified }], group: true, members: ["SYD-01", "SG-01", "JP-01"], link: "/proxies?exit=22" },
    { id: "exit:25@5", exit_ref: 25, kind: "socks5", label: "住宅 · 巴黎", sub: "法国 · :10880", from_gate: 5, owner: "admin", place: { known: true, city: "巴黎", country: "FR", lat: 48.86, lon: 2.35 }, probe: { ok: true, mode: "proxy", udp: true, latency_ms: 29, at: verified }, bindings: [{ gate_id: 5, status: "applied", verified_at: verified }], link: "/proxies?exit=25" },
  ];
  const exits: MapExit[] = [...base.map.exits, ...extraExits];

  const userNames = ["你", "alice", "bob", "chen", "lin", "wei", "zhao", "sun", "zhou", "wu", "liu", "yang"];
  const devices = ["iPhone", "MacBook", "iPad", "AppleTV", "PC", "Router", "Android", "Linux"];
  const nodeOfGate: Record<number, { id: number; name: string; exits: string[] }> = {
    1: { id: 101, name: "inbound vless", exits: ["exit:1@1", "exit:11@1", "exit:12@1", "exit:19@1"] },
    2: { id: 201, name: "inbound vless", exits: ["exit:2@2", "exit:12@2", "exit:15@2"] },
    3: { id: 301, name: "us-vless", exits: ["exit:3@3", "exit:24@3"] },
    4: { id: 401, name: "sg-vless", exits: ["exit:4@4", "exit:22@4"] },
    5: { id: 501, name: "de-hy2", exits: ["exit:5@5", "exit:21@4", "exit:25@5"] },
    6: { id: 601, name: "br-vless", exits: ["exit:6@6"] },
  };

  const rates = new Map<string, number | null>(base.rates);
  const paths: MapPath[] = [];
  const pathSeen = new Set<string>();
  const clientPlaces: MapClientPlace[] = [];

  for (let i = 0; i < 600; i++) {
    const city = WORLD_CITIES[i % WORLD_CITIES.length];
    const uid = (i % userNames.length) + 1;
    const uname = userNames[uid - 1];
    const dev = devices[Math.floor(rng() * devices.length)];
    // 按地区就近分配入口 VPS，少量跨洲制造真实全球连线质感
    let gid = 1;
    if (rng() < 0.16) {
      gid = Math.floor(rng() * 6) + 1;
    } else if (city.lon > 100 && city.lat > 18) {
      gid = rng() < 0.72 ? 1 : 4;
    } else if (city.lon > 65 && city.lat <= 18) {
      gid = 4;
    } else if (city.lon >= -15 && city.lon <= 65) {
      gid = 5;
    } else if (city.lat < 5) {
      gid = 6;
    } else if (city.lon < -95) {
      gid = rng() < 0.55 ? 2 : 3;
    } else {
      gid = 2;
    }
    const gInfo = nodeOfGate[gid];
    const exitId = gInfo.exits[Math.floor(rng() * gInfo.exits.length)];
    const via: "direct" | "edge" = rng() < 0.42 ? "edge" : "direct";
    const asnPick = city.asns[Math.floor(rng() * city.asns.length)];
    const carrier = city.carriers ? city.carriers[Math.floor(rng() * city.carriers.length)] : undefined;
    const colo = via === "edge" ? city.colos[Math.floor(rng() * city.colos.length)] : undefined;
    const linkId = i + 1;
    const linkName = `${dev}-${String(linkId).padStart(3, "0")}`;
    const isIdle = rng() < 0.08;
    const isUnsplit = rng() < 0.05;
    const isDegraded = city.city === "马尼拉" || city.city === "开罗" || rng() < 0.06;
    const conns = isIdle ? 0 : 1 + Math.floor(rng() * 48);
    const rate = isUnsplit ? null : isIdle ? 0 : Math.round(90_000 + Math.pow(rng(), 2) * 8_500_000);
    const bytesVal = isIdle ? Math.round(rng() * 5_000_000) : Math.round(120_000_000 + rng() * 6_400_000_000);
    const errors = isDegraded ? 3 + Math.floor(rng() * 14) : rng() < 0.14 ? 1 : 0;
    const lowGoodput = isDegraded ? 2 + Math.floor(rng() * 10) : rng() < 0.1 ? 1 : 0;

    const pid = `p:${uid}:${gInfo.id}:${exitId}`;
    if (!pathSeen.has(pid)) {
      pathSeen.add(pid);
      paths.push({
        id: pid,
        user_id: uid,
        user: uname,
        link_id: linkId,
        link: linkName,
        node_id: gInfo.id,
        node: gInfo.name,
        gate_id: gid,
        route: gid === 1 && exitId === "exit:19@1" ? "nodechain" : "direct",
        exit_id: exitId,
        today_bytes: bytesVal,
      });
      rates.set(pid, (rates.get(pid) ?? 0) + (rate ?? 0));
    }

    clientPlaces.push({
      id: `cp:${linkId}:${city.country}-${city.city}`,
      scope: "link",
      link_id: linkId,
      link: linkName,
      user_id: uid,
      user: uname,
      gate_id: gid,
      node_id: gInfo.id,
      exit_id: exitId,
      via,
      country: city.country,
      country_name: city.country_name,
      province: city.province,
      city: city.city,
      lat: city.lat,
      lon: city.lon,
      asn: asnPick.asn,
      org: asnPick.org,
      carrier,
      colo,
      conns,
      rate,
      rate_split: isUnsplit ? "unsplit" : "exact",
      bytes: bytesVal,
      errors,
      low_goodput: lowGoodput,
      last_seen_at: new Date(now - Math.floor(rng() * 300) * 1000).toISOString(),
    });
  }

  for (const g of gates) {
    rates.set(`net:${g.id}`, 8_000_000 + Math.round(rng() * 48_000_000));
  }
  for (const x of exits) {
    rates.set(x.id, 1_200_000 + Math.round(rng() * 14_000_000));
  }

  return {
    map: {
      admin: true,
      version: "demo-scale-600",
      geo: { ready: true, manifest_ready: true },
      gates,
      exits,
      paths,
      rules: base.map.rules,
      users: userNames.map((name, idx) => ({
        id: idx + 1,
        name,
        paths: paths.filter((p) => p.user_id === idx + 1).map((p) => p.id),
      })),
      unused_exits: base.map.unused_exits,
      client_places: clientPlaces,
      client_places_unknown: 14,
    },
    rates,
    staleGates: [],
  };
}

// 普通用户脱敏投影：仅留 user_id === 1 的个人级设备与出口类型/地区，绝不带 ASN / org / carrier / province / colo / possible_links / IP / 未使用出口
function redactForUser(map: LinkMap): LinkMap {
  const selfUserId = 1;
  const selfPaths = map.paths.filter((p) => p.user_id === selfUserId);
  const selfNodeIds = new Set(selfPaths.map((p) => p.node_id));
  const selfPlaces = (map.client_places ?? [])
    .filter((cp) => cp.scope !== "node" && cp.user_id === selfUserId)
    .map((cp) => ({
      ...cp,
      asn: undefined,
      org: undefined,
      carrier: undefined,
      province: undefined,
      colo: undefined,
      possible_links: undefined,
    }));
  const selfCoverage = (map.geo_coverage ?? []).filter((c) => !c.node_id || selfNodeIds.has(c.node_id));
  const usedGateIds = new Set([...selfPaths.map((p) => p.gate_id), ...selfPlaces.map((c) => c.gate_id)]);
  const usedExitIds = new Set([...selfPaths.map((p) => p.exit_id), ...selfPlaces.map((c) => c.exit_id)]);
  const gates = map.gates
    .filter((g) => usedGateIds.has(g.id))
    .map((g) => ({
      ...g,
      place: {
        known: g.place.known,
        city: g.place.city,
        region: g.place.region,
        country: g.place.country,
        lat: g.place.lat,
        lon: g.place.lon,
      },
      host: undefined,
    }));
  const exits = map.exits
    .filter((x) => usedExitIds.has(x.id))
    .map((x) => ({
      ...x,
      address: undefined,
      port: undefined,
      label: x.owner === "self" ? x.label : `${x.kind === "direct" ? "直连出口" : x.kind === "node" ? "中转出口" : "代理出口"} · ${x.place.city || x.place.country || "未知地区"}`,
      sub: x.owner === "self" ? x.sub : x.place.city || x.place.country || "地区未知",
      place: {
        known: x.place.known,
        city: x.place.city,
        region: x.place.region,
        country: x.place.country,
        lat: x.place.lat,
        lon: x.place.lon,
      },
    }));
  // 额外保证「中转目标 VPS」仍在 gates 里，否则跨 VPS 线会缺终点
  for (const x of exits) {
    if (x.to_gate && !gates.some((g) => g.id === x.to_gate)) {
      const target = map.gates.find((g) => g.id === x.to_gate);
      if (target) {
        gates.push({
          ...target,
          place: {
            known: target.place.known,
            city: target.place.city,
            region: target.place.region,
            country: target.place.country,
            lat: target.place.lat,
            lon: target.place.lon,
          },
          host: undefined,
        });
      }
    }
  }
  return {
    admin: false,
    version: `${map.version}-me`,
    geo: map.geo,
    gates,
    exits,
    paths: selfPaths,
    users: [{ id: selfUserId, name: "你", paths: selfPaths.map((p) => p.id) }],
    hidden_rules: map.rules?.length ?? 0,
    client_places: selfPlaces,
    client_places_unknown: selfPlaces.filter((p) => p.lat == null || p.lon == null).length,
    geo_coverage: selfCoverage,
  };
}

export function buildLinkMapDemo(
  scenario: LinkMapDemoScenario,
  opts: { admin?: boolean } = {},
): { map: LinkMap; store: LiveStore } {
  const admin = opts.admin !== false;
  const now = Date.now();
  let built = scenario === "scale" ? buildScale600(now) : buildNormal(now);

  if (scenario === "empty") {
    built = {
      map: {
        ...built.map,
        version: "demo-empty",
        paths: [],
        rules: [],
        exits: [],
        client_places: [],
        client_places_unknown: 0,
        unused_exits: [
          { id: 1, label: "小黄鸡-jp-kagoya", kind: "socks5", remark: "备用住宅" },
          { id: 99, label: "新加坡-备用订阅", kind: "source", remark: "闲置备份" },
        ],
      },
      rates: new Map(),
      staleGates: [],
    };
  } else if (scenario === "stale") {
    built.staleGates = [2];
    built.map = {
      ...built.map,
      version: "demo-stale",
      paths: built.map.paths.map((p) => (p.gate_id === 2 ? { ...p, today_bytes: null } : p)),
      client_places: (built.map.client_places ?? []).map((cp) =>
        cp.gate_id === 2 ? { ...cp, rate: null, bytes: null, conns: null } : cp,
      ),
    };
  } else if (scenario === "exit_failed") {
    const failedAt = new Date(now - 90_000).toISOString();
    built.map = {
      ...built.map,
      version: "demo-exit-failed",
      exits: built.map.exits.map((x) =>
        x.exit_ref === 12
          ? {
              ...x,
              bindings: [
                { gate_id: 1, status: "applied", verified_at: failedAt },
                { gate_id: 2, status: "failed", verified_at: failedAt, reason: "SOCKS5 握手超时（5000ms），仍使用旧配置快照" },
              ],
            }
          : x,
      ),
    };
  } else if (scenario === "city_degraded") {
    built.map = {
      ...built.map,
      version: "demo-city-degraded",
      client_places: (built.map.client_places ?? []).map((cp) => {
        if (cp.city === "上海" || cp.city === "伦敦") {
          return {
            ...cp,
            errors: 18,
            low_goodput: 11,
            conns: Math.max(cp.conns ?? 20, 26),
            rate: Math.round((cp.rate ?? 500_000) * 0.25),
          };
        }
        if (cp.city === "北京") {
          return { ...cp, errors: 4, low_goodput: 3, conns: 14 };
        }
        return cp;
      }),
    };
  } else if (scenario === "unsplit") {
    built.map = {
      ...built.map,
      version: "demo-unsplit",
      client_places: (built.map.client_places ?? []).map((cp) => ({
        ...cp,
        rate: null,
        bytes: null,
        rate_split: "unsplit" as const,
      })),
    };
  } else if (scenario === "node_scoped") {
    const recentIso = new Date(now - 6_000).toISOString();
    const nodeSamples: MapClientPlace[] = [
      {
        id: "node:102:g:1:v:direct:JP:tokyo:AS2516",
        scope: "node",
        link_id: null,
        link: "",
        user_id: null,
        user: "",
        possible_links: [
          { id: 2, name: "桌面分流订阅", user_id: 1, user: "你" },
          { id: 5, name: "客厅 AppleTV", user_id: 3, user: "bob" },
        ],
        gate_id: 1,
        node_id: 102,
        exit_id: "exit:19@1",
        via: "direct",
        country: "JP",
        country_name: "日本",
        city: "东京",
        lat: 35.68,
        lon: 139.69,
        asn: 2516,
        org: "KDDI",
        conns: 6,
        rate: 2_480_000,
        rate_split: "exact",
        bytes: 1_940_000_000,
        errors: 0,
        low_goodput: 0,
        last_seen_at: recentIso,
      },
      {
        id: "node:102:g:1:v:edge:CN:shanghai:AS4134",
        scope: "node",
        link_id: null,
        link: "",
        user_id: null,
        user: "",
        possible_links: [
          { id: 2, name: "桌面分流订阅", user_id: 1, user: "你" },
          { id: 5, name: "客厅 AppleTV", user_id: 3, user: "bob" },
        ],
        gate_id: 1,
        node_id: 102,
        exit_id: "exit:19@1",
        via: "edge",
        country: "CN",
        country_name: "中国",
        province: "上海",
        city: "上海",
        lat: 31.23,
        lon: 121.47,
        asn: 4134,
        org: "Chinanet",
        carrier: "ct",
        colo: "HKG",
        conns: 4,
        rate: 1_120_000,
        rate_split: "exact",
        bytes: 820_000_000,
        errors: 0,
        low_goodput: 0,
        last_seen_at: recentIso,
      },
    ];
    built.map = {
      ...built.map,
      version: "demo-node-scoped",
      client_places: [...(built.map.client_places ?? []), ...nodeSamples],
      geo_coverage: [
        { source: "xray", status: "supported" },
        { source: "sing-box", node_id: 102, status: "unsupported_protocol", reason: "sing-box 节点暂不支持按个人拆分位置" },
      ],
    };
  } else if (scenario === "unsupported_kernel") {
    built.map = {
      ...built.map,
      version: "demo-unsupported-kernel",
      client_places: [],
      client_places_unknown: 0,
      geo_coverage: [
        { source: "xray", status: "unsupported_kernel_version", reason: "内核版本低于支持 statsUserOnline 的最小版本" },
        { source: "sing-box", node_id: 309, status: "unsupported_protocol", reason: "WireGuard 隧道内网源地址暂不支持定位" },
      ],
    };
  }

  const finalMap = admin ? built.map : redactForUser(built.map);

  const store = new LiveStore();
  store.connected = true;
  store.staleMs = 10_000;
  for (const g of finalMap.gates) {
    if (built.staleGates.includes(g.id)) {
      store.gateAt.set(g.id, now - 28_000);
      store.liveStates.set(g.id, { state: "error", reason: "超过 10 秒未收到上报（已中断 28 秒）" });
    } else {
      store.gateAt.set(g.id, now - 1000);
      store.liveStates.set(g.id, { state: "receiving", reason: "" });
    }
  }
  for (const [key, bps] of built.rates) {
    if (key.startsWith("net:")) {
      const gid = Number(key.slice(4));
      if (!built.staleGates.includes(gid) && finalMap.gates.some((g) => g.id === gid)) seedRate(store, "net", gid, bps, now);
    } else if (key.startsWith("exit:")) {
      const ex = finalMap.exits.find((e) => e.id === key);
      if (ex && !built.staleGates.includes(ex.from_gate)) seedRate(store, "exit", key, bps, now);
    } else {
      const p = finalMap.paths.find((item) => item.id === key);
      if (p && !built.staleGates.includes(p.gate_id)) seedRate(store, "path", key, bps, now);
    }
  }
  return { map: finalMap, store };
}
