// 国家质心与 ISO 3166-1 numeric ↔ alpha-2 纯数据映射模块。
// 优先使用 world-atlas/countries-110m.json + d3-geo geoCentroid 计算各国质心；
// 对 110m 简化边界未收录的常见小国家/地区（如 HK / SG / MO / BH 等）补充固定经纬度。
import { geoCentroid } from "d3-geo";
import { feature } from "topojson-client";
import type { GeometryCollection, Topology } from "topojson-specification";
import worldAtlas from "world-atlas/countries-110m.json";
import { isValidLatLon, type LatLon } from "./projection.ts";

/** ISO 3166-1 numeric (3-digit string) → alpha-2 */
export const ISO_NUMERIC_TO_ALPHA2: Readonly<Record<string, string>> = {
  "004": "AF", "008": "AL", "012": "DZ", "016": "AS", "020": "AD", "024": "AO",
  "028": "AG", "031": "AZ", "032": "AR", "036": "AU", "040": "AT", "044": "BS",
  "048": "BH", "050": "BD", "051": "AM", "052": "BB", "056": "BE", "060": "BM",
  "064": "BT", "068": "BO", "070": "BA", "072": "BW", "076": "BR", "084": "BZ",
  "090": "SB", "096": "BN", "100": "BG", "104": "MM", "108": "BI", "112": "BY",
  "116": "KH", "120": "CM", "124": "CA", "132": "CV", "140": "CF", "144": "LK",
  "148": "TD", "152": "CL", "156": "CN", "158": "TW", "170": "CO", "174": "KM",
  "178": "CG", "180": "CD", "188": "CR", "191": "HR", "192": "CU", "196": "CY",
  "203": "CZ", "204": "BJ", "208": "DK", "212": "DM", "214": "DO", "218": "EC",
  "222": "SV", "226": "GQ", "231": "ET", "232": "ER", "233": "EE", "238": "FK",
  "242": "FJ", "246": "FI", "250": "FR", "260": "TF", "262": "DJ", "266": "GA",
  "268": "GE", "270": "GM", "275": "PS", "276": "DE", "288": "GH", "292": "GI",
  "300": "GR", "304": "GL", "308": "GD", "320": "GT", "324": "GN", "328": "GY",
  "332": "HT", "340": "HN", "344": "HK", "348": "HU", "352": "IS", "356": "IN",
  "360": "ID", "364": "IR", "368": "IQ", "372": "IE", "376": "IL", "380": "IT",
  "384": "CI", "388": "JM", "392": "JP", "398": "KZ", "400": "JO", "404": "KE",
  "408": "KP", "410": "KR", "414": "KW", "417": "KG", "418": "LA", "422": "LB",
  "426": "LS", "428": "LV", "430": "LR", "434": "LY", "438": "LI", "440": "LT",
  "442": "LU", "446": "MO", "450": "MG", "454": "MW", "458": "MY", "462": "MV",
  "466": "ML", "470": "MT", "478": "MR", "480": "MU", "484": "MX", "492": "MC",
  "496": "MN", "498": "MD", "499": "ME", "504": "MA", "508": "MZ", "512": "OM",
  "516": "NA", "520": "NR", "524": "NP", "528": "NL", "540": "NC", "548": "VU",
  "554": "NZ", "558": "NI", "562": "NE", "566": "NG", "578": "NO", "586": "PK",
  "591": "PA", "598": "PG", "600": "PY", "604": "PE", "608": "PH", "616": "PL",
  "620": "PT", "624": "GW", "626": "TL", "630": "PR", "634": "QA", "642": "RO",
  "643": "RU", "646": "RW", "659": "KN", "662": "LC", "670": "VC", "674": "SM",
  "678": "ST", "682": "SA", "686": "SN", "688": "RS", "690": "SC", "694": "SL",
  "702": "SG", "703": "SK", "704": "VN", "705": "SI", "706": "SO", "710": "ZA",
  "716": "ZW", "724": "ES", "728": "SS", "729": "SD", "732": "EH", "740": "SR",
  "748": "SZ", "752": "SE", "756": "CH", "760": "SY", "762": "TJ", "764": "TH",
  "768": "TG", "776": "TO", "780": "TT", "784": "AE", "788": "TN", "792": "TR",
  "795": "TM", "800": "UG", "804": "UA", "807": "MK", "818": "EG", "826": "GB",
  "834": "TZ", "840": "US", "854": "BF", "858": "UY", "860": "UZ", "862": "VE",
  "882": "WS", "887": "YE", "894": "ZM",
};

/** 110m 简化拓扑未覆盖的常见小地区坐标补充 */
const SMALL_REGION_CENTROIDS: Readonly<Record<string, LatLon>> = {
  HK: { lat: 22.32, lon: 114.17 },
  MO: { lat: 22.2, lon: 113.55 },
  SG: { lat: 1.35, lon: 103.82 },
  BH: { lat: 26.07, lon: 50.56 },
  MT: { lat: 35.94, lon: 14.38 },
  MC: { lat: 43.74, lon: 7.42 },
  AD: { lat: 42.55, lon: 1.6 },
  LI: { lat: 47.17, lon: 9.56 },
  SM: { lat: 43.94, lon: 12.46 },
  GI: { lat: 36.14, lon: -5.35 },
  MU: { lat: -20.35, lon: 57.55 },
  MV: { lat: 3.2, lon: 73.22 },
  SC: { lat: -4.68, lon: 55.49 },
  CV: { lat: 16.0, lon: -24.01 },
  BB: { lat: 13.19, lon: -59.54 },
  BM: { lat: 32.31, lon: -64.75 },
};

/** alpha-2 → 3-digit ISO numeric */
export const ISO_ALPHA2_TO_NUMERIC: Readonly<Record<string, string>> = Object.fromEntries(
  Object.entries(ISO_NUMERIC_TO_ALPHA2).map(([num, a2]) => [a2, num]),
);

let cachedCentroids: Map<string, LatLon> | null = null;

export function getCountryCentroids(): ReadonlyMap<string, LatLon> {
  if (cachedCentroids) return cachedCentroids;
  const map = new Map<string, LatLon>();
  const topo = worldAtlas as unknown as Topology<{ countries: GeometryCollection }>;
  const fc = feature(topo, topo.objects.countries);

  for (const feat of fc.features) {
    const rawId = feat.id == null ? "" : String(feat.id).padStart(3, "0");
    const cc = ISO_NUMERIC_TO_ALPHA2[rawId];
    if (!cc) continue;
    const [lon, lat] = geoCentroid(feat);
    if (isValidLatLon(lat, lon)) {
      map.set(cc, { lat, lon });
    }
  }

  for (const [cc, pos] of Object.entries(SMALL_REGION_CENTROIDS)) {
    if (!map.has(cc)) map.set(cc, pos);
  }

  cachedCentroids = map;
  return cachedCentroids;
}

export function getCountryCentroid(cc: string | null | undefined): LatLon | null {
  if (!cc || typeof cc !== "string") return null;
  const code = cc.trim().toUpperCase();
  if (code.length !== 2) return null;
  return getCountryCentroids().get(code) ?? null;
}

export function numericIdToAlpha2(rawId: string | number | null | undefined): string | null {
  if (rawId === null || rawId === undefined) return null;
  const padded = String(rawId).trim().padStart(3, "0");
  return ISO_NUMERIC_TO_ALPHA2[padded] ?? null;
}
