package contracts

import (
	"errors"
	"fmt"
	"math"
	"net/netip"
	"strings"
	"time"
)

// 客户端位置来源与覆盖状态常量。
const (
	ClientGeoSourceXray      = "xray"
	ClientGeoSourceSingBox   = "sing-box"
	ClientGeoSourceEdgeFront = "edgefront"

	ClientGeoViaDirect = "direct"
	ClientGeoViaEdge   = "edge"

	ClientGeoCoverageSupported           = "supported"
	ClientGeoCoverageUnsupportedKernel   = "unsupported_kernel_version"
	ClientGeoCoverageUnsupportedProtocol = "unsupported_protocol"
	ClientGeoCoverageDBUnready           = "db_unready"
	ClientGeoCoverageUnavailable         = "unavailable"

	// 采集、缓冲与传输硬上限（Gate 与中心共用同一真源）。
	MaxClientGeoAggEntries      = 4096      // Gate 聚合器与 pendingClientGeo 硬上限
	MaxClientGeoLiveSamples     = 512       // 单帧 LiveReport 最大位置条目数
	MaxClientGeoLiveBytes       = 256 << 10 // LiveReport 中 ClientGeo JSON 预算（256 KiB）
	MaxLiveReportTotalBudget    = 768 << 10 // LiveReport 整体编码软预算（严格低于 bind 1 MiB）
	MaxClientGeoBatchSamples    = 4096      // POST /agent/client-geo 单批条目上限
	MaxClientGeoBatchBytes      = 1 << 20   // 与 center/http.go bind() 一致
	MaxClientGeoCoverageEntries = 128       // 单批/单帧覆盖状态条目上限
	MaxClientGeoWindowMS        = 120_000   // 单条上报窗口最大跨度（2 分钟）
	MaxGeoIPUncompressedCity    = 384 << 20 // City MMDB 解压上限（防 zip bomb）
	MaxGeoIPUncompressedASN     = 64 << 20  // ASN MMDB 解压上限（防 zip bomb）
	MaxGeoIPCompressedBytes     = 128 << 20 // .mmdb.gz 下载上限
	ClientGeoLiveWindowMS       = 2_000     // 实时帧标称窗口（毫秒）
	ClientGeoBatchWindowMS      = 30_000    // 历史批次标称窗口（毫秒）

	MaxClientGeoSubdivisionLen = 48
	MaxClientGeoCityLen        = 64
	MaxClientGeoCityNameLen    = 96
	MaxClientGeoOrgLen         = 128
	MaxClientGeoProvinceLen    = 32
	MaxClientGeoStatsKeyLen    = 200
	MaxClientGeoLinkTagLen     = 64
	MaxClientGeoColoLen        = 16
	MaxClientGeoReasonLen      = 96
)

// ClientGeoKey 描述城市级脱敏位置键；严禁包含任何 IP / 网段 / 原始地址字段。
// Lat/Lon 仅在 Gate 查得城市中心点时填写，必须经 Round2CoarseCoord 四舍五入至小数点后 2 位（≈1.1 km）。
type ClientGeoKey struct {
	Country     string   `json:"cc"`                // ISO 3166-1 alpha-2 大写；未知 ""
	Subdivision string   `json:"sub,omitempty"`     // 一级行政区规范化 slug（消歧同名城市），≤48 字节
	City        string   `json:"city,omitempty"`    // 英文城市名规范化 slug，≤64 字节
	CityName    string   `json:"name,omitempty"`    // 显示用城市名（优先 zh-CN，其次 en），≤96 字节
	Lat         *float64 `json:"lat,omitempty"`     // 城市中心点粗化纬度（2 位小数），未知 nil
	Lon         *float64 `json:"lon,omitempty"`     // 城市中心点粗化经度（2 位小数），未知 nil
	ASN         uint32   `json:"asn,omitempty"`     // 自治系统号，未知 0
	Org         string   `json:"org,omitempty"`     // AS 组织名，≤128 字节，仅管理员可见
	Province    string   `json:"prov,omitempty"`    // 仅 CN，沿用 netbucket 省份 slug，≤32 字节
	Carrier     string   `json:"carrier,omitempty"` // 仅 CN：ct / cu / cm / other
}

// Key 返回稳定聚合键（不含显示名与坐标），格式示例：
// "CN:shanghai:shanghai:ct:AS4134"、"US:ca:san-jose:AS13335"、"unk"。
func (k ClientGeoKey) Key() string {
	var parts []string
	if k.Country != "" {
		parts = append(parts, k.Country)
	}
	if k.Subdivision != "" {
		parts = append(parts, k.Subdivision)
	}
	if k.Country == "CN" && k.Province != "" && k.Province != k.Subdivision {
		parts = append(parts, k.Province)
	}
	if k.City != "" {
		parts = append(parts, k.City)
	}
	if k.Country == "CN" && k.Carrier != "" {
		parts = append(parts, k.Carrier)
	}
	if k.ASN > 0 {
		parts = append(parts, fmt.Sprintf("AS%d", k.ASN))
	}
	if len(parts) == 0 {
		return "unk"
	}
	return strings.Join(parts, ":")
}

// ClientGeoSample 表示一个时间窗口内的位置聚合增量。
// 约定：
//   - Up / Down 为本 WindowMS 内的增量字节数（非单调累计值）；中心实时算速率直接除以 WindowMS/1000，绝不做相邻帧相减。
//   - Clients 为本窗口内去重客户端数（Gate 进程内用 ephemeralKey + hmac64 计算，集合不出进程）；
//     跨窗口入分钟表时按 MAX(clients) 合并，绝不 SUM。
//   - Errors / LowGoodput 为本窗口内增量计数。
type ClientGeoSample struct {
	Source     string       `json:"source"`              // xray | sing-box | edgefront
	Via        string       `json:"via"`                 // direct | edge
	NodeID     int64        `json:"node_id"`             // 所属节点 ID，必须 >0
	StatsKey   string       `json:"stats_key,omitempty"` // xray 必填且归属该 Gate+Node；sing-box 未打补丁时允许 ""；edgefront 必填 ""（由 LinkTag 解析）
	LinkTag    string       `json:"link_tag,omitempty"`  // 仅 source=="edgefront" 可填；由中心查 links.edge_link_tag 解析归属，≤64 字节
	Geo        ClientGeoKey `json:"geo"`
	Clients    int64        `json:"clients"`               // 窗口内去重客户端数，>=0
	BytesKnown bool         `json:"bytes_known"`           // false 时 Up/Down 必须为 0，中心输出 rate=null, rate_split="unsplit"
	Up         int64        `json:"up,omitempty"`          // 窗口上行字节增量，>=0
	Down       int64        `json:"down,omitempty"`        // 窗口下行字节增量，>=0
	Errors     int64        `json:"errs,omitempty"`        // 窗口失败连接增量，>=0
	LowGoodput int64        `json:"low_goodput,omitempty"` // 窗口低吞吐连接增量，>=0（仅 edgefront）
	Colo       string       `json:"colo,omitempty"`        // 仅 edgefront（CF 机房三字母码），≤16 字节
	LastSeen   time.Time    `json:"last_seen"`             // 窗口内最后活跃时间（UTC）
}

// ClientGeoCoverage 报告某一内核或节点的采集覆盖与不支持原因。
type ClientGeoCoverage struct {
	Source string `json:"source"`            // xray | sing-box | edgefront
	NodeID int64  `json:"node_id,omitempty"` // 0 表示该引擎全局状态；>0 表示单节点（如 wireguard）
	Status string `json:"status"`            // supported | unsupported_kernel_version | unsupported_protocol | db_unready | unavailable
	Reason string `json:"reason,omitempty"`  // 人类可读原因，≤96 字节，禁含 IP
}

// ClientGeoBatch 是 POST /api/v1/agent/client-geo 的批量上报载荷。
type ClientGeoBatch struct {
	GateID    int64               `json:"gate_id"`
	SentAt    time.Time           `json:"sent_at"`
	WindowMS  int64               `json:"window_ms"`           // 1..MaxClientGeoWindowMS
	Samples   []ClientGeoSample   `json:"samples,omitempty"`   // <= MaxClientGeoBatchSamples
	Dropped   int64               `json:"dropped,omitempty"`   // 本窗口因上限或 pending 淘汰丢弃的条目数
	Truncated bool                `json:"truncated,omitempty"` // 发生过折叠或截断
	Coverage  []ClientGeoCoverage `json:"coverage,omitempty"`  // <= MaxClientGeoCoverageEntries
}

// GeoIPAssetMeta 描述单份静态 .mmdb.gz 分发资产的双摘要元数据。
type GeoIPAssetMeta struct {
	Kind      string    `json:"kind"`       // "city" | "asn"
	GZSHA256  string    `json:"gz_sha256"`  // 传输文件（.mmdb.gz）小写 64 位 hex SHA-256
	GZSize    int64     `json:"gz_size"`    // 传输文件字节数，>0 && <= MaxGeoIPCompressedBytes
	RawSHA256 string    `json:"raw_sha256"` // 解压后 .mmdb 小写 64 位 hex SHA-256
	RawSize   int64     `json:"raw_size"`   // 解压后字节数，>0 && <= 对应 MaxGeoIPUncompressed*
	BuiltAt   time.Time `json:"built_at"`   // MMDB metadata.BuildEpoch
	UpdatedAt time.Time `json:"updated_at"` // 中心完成校验落盘时间
}

// GeoIPManifest 是 GET /api/v1/agent/geoip/manifest 的响应结构体。
type GeoIPManifest struct {
	Ready  bool             `json:"ready"`
	Assets []GeoIPAssetMeta `json:"assets,omitempty"` // 最多 2 项：kind="city"、"asn"
}

// EdgeFrontClientGeoReply 是 Helper GET /edgefront/client-geo/live 与
// POST /edgefront/client-geo/drain 的统一响应。
type EdgeFrontClientGeoReply struct {
	WindowMS  int64             `json:"window_ms"`
	Samples   []ClientGeoSample `json:"samples,omitempty"`
	Dropped   int64             `json:"dropped,omitempty"`
	Truncated bool              `json:"truncated,omitempty"`
	DBReady   bool              `json:"db_ready"`
}

func validClientGeoSource(s string) bool {
	switch s {
	case ClientGeoSourceXray, ClientGeoSourceSingBox, ClientGeoSourceEdgeFront:
		return true
	default:
		return false
	}
}

func validClientGeoVia(v string) bool {
	return v == ClientGeoViaDirect || v == ClientGeoViaEdge
}

func validClientGeoCoverageStatus(s string) bool {
	switch s {
	case ClientGeoCoverageSupported,
		ClientGeoCoverageUnsupportedKernel,
		ClientGeoCoverageUnsupportedProtocol,
		ClientGeoCoverageDBUnready,
		ClientGeoCoverageUnavailable:
		return true
	default:
		return false
	}
}

func hasControlChar(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

// IsIPLiteral 判断字符串（含可选方括号包裹的 IPv6）是否可被解析为 IP 地址。
func IsIPLiteral(raw string) bool {
	s := strings.TrimSpace(raw)
	if s == "" {
		return false
	}
	if _, err := netip.ParseAddr(s); err == nil {
		return true
	}
	if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
		if _, err := netip.ParseAddr(s[1 : len(s)-1]); err == nil {
			return true
		}
	}
	return false
}

func validateClientGeoField(s string, maxLen int) error {
	if len(s) > maxLen || hasControlChar(s) || IsIPLiteral(s) {
		return errors.New("invalid_client_geo_key")
	}
	return nil
}

// ValidateClientGeoKey 对 Key 的全部字符串与坐标字段做严格格式检查：
//   - 任意字符串字段不得通过 netip.ParseAddr 解析（防 IP 走私）；
//   - Country 仅 "" 或 2 位大写 ASCII 字母；
//   - Carrier 仅 "" / "ct" / "cu" / "cm" / "other"；
//   - Lat ∈ [-90, 90]、Lon ∈ [-180, 180]（有限值，非 NaN/Inf）；
//   - 长度不超过对应字节上限，不含控制字符。
func ValidateClientGeoKey(k ClientGeoKey) error {
	if k.Country != "" {
		if len(k.Country) != 2 || k.Country[0] < 'A' || k.Country[0] > 'Z' || k.Country[1] < 'A' || k.Country[1] > 'Z' {
			return errors.New("invalid_client_geo_key")
		}
	}
	switch k.Carrier {
	case "", "ct", "cu", "cm", "other":
	default:
		return errors.New("invalid_client_geo_key")
	}
	if err := validateClientGeoField(k.Subdivision, MaxClientGeoSubdivisionLen); err != nil {
		return err
	}
	if err := validateClientGeoField(k.City, MaxClientGeoCityLen); err != nil {
		return err
	}
	if err := validateClientGeoField(k.CityName, MaxClientGeoCityNameLen); err != nil {
		return err
	}
	if err := validateClientGeoField(k.Org, MaxClientGeoOrgLen); err != nil {
		return err
	}
	if err := validateClientGeoField(k.Province, MaxClientGeoProvinceLen); err != nil {
		return err
	}
	if k.Lat != nil {
		v := *k.Lat
		if math.IsNaN(v) || math.IsInf(v, 0) || v < -90 || v > 90 {
			return errors.New("invalid_client_geo_key")
		}
	}
	if k.Lon != nil {
		v := *k.Lon
		if math.IsNaN(v) || math.IsInf(v, 0) || v < -180 || v > 180 {
			return errors.New("invalid_client_geo_key")
		}
	}
	return nil
}

// Round2CoarseCoord 把经纬度四舍五入至小数点后 2 位（≈1.1 km 城市级粒度）。
func Round2CoarseCoord(v float64) float64 {
	r := math.Round(v*100) / 100
	if r == 0 {
		return 0
	}
	return r
}

func (s ClientGeoSample) Validate() error {
	if !validClientGeoSource(s.Source) || !validClientGeoVia(s.Via) || s.NodeID <= 0 {
		return errors.New("invalid_client_geo_sample")
	}
	if s.Clients < 0 || s.Up < 0 || s.Down < 0 || s.Errors < 0 || s.LowGoodput < 0 {
		return errors.New("invalid_client_geo_sample")
	}
	if !s.BytesKnown && (s.Up != 0 || s.Down != 0) {
		return errors.New("invalid_client_geo_sample")
	}
	if s.LastSeen.IsZero() {
		return errors.New("invalid_client_geo_sample")
	}
	if err := validateClientGeoField(s.StatsKey, MaxClientGeoStatsKeyLen); err != nil {
		return err
	}
	if err := validateClientGeoField(s.LinkTag, MaxClientGeoLinkTagLen); err != nil {
		return err
	}
	if err := validateClientGeoField(s.Colo, MaxClientGeoColoLen); err != nil {
		return err
	}
	if err := ValidateClientGeoKey(s.Geo); err != nil {
		return err
	}
	return nil
}

func (c ClientGeoCoverage) Validate() error {
	if !validClientGeoSource(c.Source) || c.NodeID < 0 || !validClientGeoCoverageStatus(c.Status) {
		return errors.New("invalid_client_geo_coverage")
	}
	if err := validateClientGeoField(c.Reason, MaxClientGeoReasonLen); err != nil {
		return err
	}
	return nil
}

func (b ClientGeoBatch) Validate() error {
	if b.GateID <= 0 || b.SentAt.IsZero() || b.WindowMS < 1 || b.WindowMS > MaxClientGeoWindowMS || b.Dropped < 0 {
		return errors.New("invalid_client_geo_batch")
	}
	if len(b.Samples) > MaxClientGeoBatchSamples || len(b.Coverage) > MaxClientGeoCoverageEntries {
		return errors.New("invalid_client_geo_batch")
	}
	for _, s := range b.Samples {
		if err := s.Validate(); err != nil {
			return err
		}
		if s.Source == ClientGeoSourceXray && s.StatsKey == "" {
			return errors.New("invalid_client_geo_sample")
		}
		if s.Source == ClientGeoSourceEdgeFront && s.StatsKey != "" {
			return errors.New("invalid_client_geo_sample")
		}
		if s.Source != ClientGeoSourceEdgeFront && (s.LinkTag != "" || s.Colo != "" || s.LowGoodput != 0) {
			return errors.New("invalid_client_geo_sample")
		}
	}
	for _, c := range b.Coverage {
		if err := c.Validate(); err != nil {
			return err
		}
	}
	return nil
}
