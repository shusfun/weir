// Package netbucket 提供基于 ip2region v3 xdb（Apache-2.0）的纯 Go 离线 IP 归属与层级桶上卷能力。
// 运行期仅常驻约 512 KiB 不可变 VectorIndex，通过有界通道池管理 Searcher 按需读取文件切片，
// 不将整库读入内存；对私网、未就绪或损坏的 xdb 一律严格返回 "unknown"。
package netbucket

import (
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/lionsoul2014/ip2region/binding/golang/xdb"
)

const (
	BucketUnknown = "unknown"
	BucketGlobal  = "global"

	CarrierCT    = "ct"
	CarrierCU    = "cu"
	CarrierCM    = "cm"
	CarrierOther = "other"

	vIndexSize = xdb.VectorIndexRows * xdb.VectorIndexCols * xdb.VectorIndexSize
)

var nonPublicPrefixes = func() []netip.Prefix {
	cidrs := []string{
		"0.0.0.0/8",
		"10.0.0.0/8",
		"100.64.0.0/10",
		"127.0.0.0/8",
		"169.254.0.0/16",
		"172.16.0.0/12",
		"192.0.0.0/24",
		"192.0.2.0/24",
		"192.88.99.0/24",
		"192.168.0.0/16",
		"198.18.0.0/15",
		"198.51.100.0/24",
		"203.0.113.0/24",
		"224.0.0.0/4",
		"240.0.0.0/4",
		"255.255.255.255/32",
		"::/128",
		"::1/128",
		"100::/64",
		"2001:db8::/32",
		"fc00::/7",
		"fe80::/10",
		"ff00::/8",
	}
	out := make([]netip.Prefix, 0, len(cidrs))
	for _, c := range cidrs {
		out = append(out, netip.MustParsePrefix(c))
	}
	return out
}()

func isPublicAddr(addr netip.Addr) bool {
	if !addr.IsValid() {
		return false
	}
	addr = addr.Unmap()
	if !addr.IsGlobalUnicast() || addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() || addr.IsMulticast() || addr.IsUnspecified() {
		return false
	}
	for _, p := range nonPublicPrefixes {
		if p.Contains(addr) {
			return false
		}
	}
	return true
}

type familyIndex struct {
	version *xdb.Version
	path    string
	vIndex  []byte
	pool    chan *xdb.Searcher

	mu     sync.Mutex
	closed bool
}

func searcherPoolSize() int {
	return max(4, runtime.GOMAXPROCS(0)*2)
}

func openFamilyIndex(path string, expected *xdb.Version) (*familyIndex, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("empty xdb path")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() < int64(xdb.HeaderInfoLength+vIndexSize) {
		return nil, fmt.Errorf("xdb file %s too small: %d", path, st.Size())
	}
	if err := xdb.Verify(f); err != nil {
		return nil, fmt.Errorf("verify xdb %s: %w", path, err)
	}
	hdr, err := xdb.LoadHeader(f)
	if err != nil {
		return nil, fmt.Errorf("load xdb header %s: %w", path, err)
	}
	ver, err := xdb.VersionFromHeader(hdr)
	if err != nil {
		return nil, fmt.Errorf("xdb version %s: %w", path, err)
	}
	if ver.Id != expected.Id {
		return nil, fmt.Errorf("xdb family mismatch for %s: got %s want %s", path, ver.Name, expected.Name)
	}
	if hdr.IndexPolicy != xdb.VectorIndexPolicy {
		return nil, fmt.Errorf("unsupported xdb index policy %v", hdr.IndexPolicy)
	}
	if int64(hdr.EndIndexPtr) > st.Size() || hdr.StartIndexPtr > hdr.EndIndexPtr {
		return nil, fmt.Errorf("corrupt xdb index bounds in %s", path)
	}
	if hdr.EndIndexPtr > 0 && int64(hdr.StartIndexPtr) < int64(xdb.HeaderInfoLength+vIndexSize) {
		return nil, fmt.Errorf("overlapping xdb vector index in %s", path)
	}
	vIndex, err := xdb.LoadVectorIndex(f)
	if err != nil {
		return nil, fmt.Errorf("load vector index %s: %w", path, err)
	}
	if len(vIndex) != vIndexSize {
		return nil, fmt.Errorf("unexpected vector index size %d", len(vIndex))
	}

	fi := &familyIndex{
		version: ver,
		path:    path,
		vIndex:  vIndex,
		pool:    make(chan *xdb.Searcher, searcherPoolSize()),
	}

	probe, err := xdb.NewWithVectorIndex(fi.version, fi.path, fi.vIndex)
	if err != nil {
		return nil, err
	}
	probeIP := "1.1.1.1"
	if expected.Id == xdb.IPv6VersionNo {
		probeIP = "2001:4860:4860::8888"
	}
	if _, err := probe.Search(probeIP); err != nil {
		probe.Close()
		return nil, fmt.Errorf("xdb probe search failed: %w", err)
	}
	fi.pool <- probe
	return fi, nil
}

func (f *familyIndex) acquire() (*xdb.Searcher, error) {
	select {
	case s := <-f.pool:
		if s != nil {
			return s, nil
		}
	default:
	}
	f.mu.Lock()
	closed := f.closed
	f.mu.Unlock()
	if closed {
		return nil, errors.New("searcher closed")
	}
	return xdb.NewWithVectorIndex(f.version, f.path, f.vIndex)
}

func (f *familyIndex) release(s *xdb.Searcher) {
	if s == nil {
		return
	}
	f.mu.Lock()
	if f.closed {
		f.mu.Unlock()
		s.Close()
		return
	}
	select {
	case f.pool <- s:
		f.mu.Unlock()
	default:
		f.mu.Unlock()
		s.Close()
	}
}

func (f *familyIndex) search(ipBytes []byte) (region string, err error) {
	if f == nil {
		return "", errors.New("not ready")
	}
	defer func() {
		if r := recover(); r != nil {
			region = ""
			err = fmt.Errorf("xdb panic: %v", r)
		}
	}()
	s, err := f.acquire()
	if err != nil || s == nil {
		if err == nil {
			err = errors.New("searcher unavailable")
		}
		return "", err
	}
	defer f.release(s)
	return s.Search(ipBytes)
}

func (f *familyIndex) close() {
	if f == nil {
		return
	}
	f.mu.Lock()
	if f.closed {
		f.mu.Unlock()
		return
	}
	f.closed = true
	f.mu.Unlock()
	for {
		select {
		case s := <-f.pool:
			if s != nil {
				s.Close()
			}
		default:
			return
		}
	}
}

// VIndexCache 使用 ip2region VectorIndex（~512 KiB/家族）与并发安全 Searcher 池执行离线归属查询。
type VIndexCache struct {
	mu sync.RWMutex
	v4 *familyIndex
	v6 *familyIndex
}

// Open 加载指定的 v4/v6 xdb 文件；路径为空时跳过对应家族。若提供路径的文件不存在或损坏则返回错误。
func Open(v4Path, v6Path string) (*VIndexCache, error) {
	c := &VIndexCache{}
	if err := c.Reload(v4Path, v6Path); err != nil {
		_ = c.Close()
		return nil, err
	}
	return c, nil
}

// OpenDir 从目录加载标准命名的 ip2region_v4.xdb 与 ip2region_v6.xdb，缺文件或损坏的家族保持未就绪而非失败。
func OpenDir(dir string) *VIndexCache {
	c := &VIndexCache{}
	if v4, err := openFamilyIndex(filepath.Join(dir, "ip2region_v4.xdb"), xdb.IPv4); err == nil {
		c.v4 = v4
	}
	if v6, err := openFamilyIndex(filepath.Join(dir, "ip2region_v6.xdb"), xdb.IPv6); err == nil {
		c.v6 = v6
	}
	return c
}

// Reload 重新加载并原子替换内部 VectorIndex 快照，关闭旧句柄。
func (c *VIndexCache) Reload(v4Path, v6Path string) error {
	var nextV4, nextV6 *familyIndex
	var err error
	if v4Path != "" {
		nextV4, err = openFamilyIndex(v4Path, xdb.IPv4)
		if err != nil {
			return err
		}
	}
	if v6Path != "" {
		nextV6, err = openFamilyIndex(v6Path, xdb.IPv6)
		if err != nil {
			if nextV4 != nil {
				nextV4.close()
			}
			return err
		}
	}
	c.mu.Lock()
	oldV4, oldV6 := c.v4, c.v6
	c.v4, c.v6 = nextV4, nextV6
	c.mu.Unlock()
	if oldV4 != nil {
		oldV4.close()
	}
	if oldV6 != nil {
		oldV6.close()
	}
	return nil
}

// ReloadFamilies 按家族独立热重载 VectorIndex 快照；单家族加载失败或未传入路径时不破坏已就绪家族。
func (c *VIndexCache) ReloadFamilies(v4Path, v6Path string) (v4Err, v6Err error) {
	if c == nil {
		return errors.New("nil cache"), errors.New("nil cache")
	}
	var nextV4, nextV6 *familyIndex
	if strings.TrimSpace(v4Path) != "" {
		nextV4, v4Err = openFamilyIndex(v4Path, xdb.IPv4)
	}
	if strings.TrimSpace(v6Path) != "" {
		nextV6, v6Err = openFamilyIndex(v6Path, xdb.IPv6)
	}
	if nextV4 == nil && nextV6 == nil {
		return v4Err, v6Err
	}
	var oldV4, oldV6 *familyIndex
	c.mu.Lock()
	if nextV4 != nil {
		oldV4 = c.v4
		c.v4 = nextV4
	}
	if nextV6 != nil {
		oldV6 = c.v6
		c.v6 = nextV6
	}
	c.mu.Unlock()
	if oldV4 != nil {
		oldV4.close()
	}
	if oldV6 != nil {
		oldV6.close()
	}
	return v4Err, v6Err
}

// Ready 返回 IPv4 与 IPv6 索引的就绪状态。
func (c *VIndexCache) Ready() (v4Ready, v6Ready bool) {
	if c == nil {
		return false, false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.v4 != nil, c.v6 != nil
}

// Close 关闭并释放所有 Searcher 文件句柄。
func (c *VIndexCache) Close() error {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	oldV4, oldV6 := c.v4, c.v6
	c.v4, c.v6 = nil, nil
	c.mu.Unlock()
	if oldV4 != nil {
		oldV4.close()
	}
	if oldV6 != nil {
		oldV6.close()
	}
	return nil
}

// Lookup 查询字符串 IP 的网络桶 ID；私网、非法、未就绪或损坏均严返 "unknown"。
func (c *VIndexCache) Lookup(ip string) string {
	addr, err := netip.ParseAddr(strings.Trim(strings.TrimSpace(ip), "[]"))
	if err != nil {
		return BucketUnknown
	}
	return c.LookupAddr(addr)
}

// LookupAddr 查询 netip.Addr 的网络桶 ID；私网、非法、未就绪或损坏均严返 "unknown"。
func (c *VIndexCache) LookupAddr(addr netip.Addr) string {
	if c == nil || !isPublicAddr(addr) {
		return BucketUnknown
	}
	addr = addr.Unmap()

	c.mu.RLock()
	defer c.mu.RUnlock()

	var idx *familyIndex
	var rawBytes []byte
	if addr.Is4() {
		idx = c.v4
		a4 := addr.As4()
		rawBytes = a4[:]
	} else if addr.Is6() {
		idx = c.v6
		a16 := addr.As16()
		rawBytes = a16[:]
	}
	if idx == nil {
		return BucketUnknown
	}
	region, err := idx.search(rawBytes)
	if err != nil || region == "" {
		return BucketUnknown
	}
	return MapRegion(region)
}

// ParentBucket 返回网络桶的上一级归属桶：
//
//	cn:<carrier>:<province> -> cn:<carrier> -> cn -> global
//	intl:<iso> -> global
func ParentBucket(bucket string) string {
	if bucket == "" || bucket == BucketUnknown || bucket == BucketGlobal {
		return ""
	}
	if bucket == "cn" {
		return BucketGlobal
	}
	if strings.HasPrefix(bucket, "intl:") {
		if len(bucket) > len("intl:") {
			return BucketGlobal
		}
		return ""
	}
	if strings.HasPrefix(bucket, "cn:") {
		rest := strings.TrimPrefix(bucket, "cn:")
		if i := strings.IndexByte(rest, ':'); i > 0 {
			return "cn:" + rest[:i]
		}
		if rest != "" {
			return "cn"
		}
	}
	return ""
}

// BucketChain 返回从最细粒度到 global 的层级桶列表；unknown 或无效输入返回 nil。
func BucketChain(bucket string) []string {
	if bucket == "" || bucket == BucketUnknown {
		return nil
	}
	var chain []string
	cur := bucket
	for cur != "" {
		chain = append(chain, cur)
		cur = ParentBucket(cur)
	}
	return chain
}

// MapRegion 将 ip2region 原始地域字符串映射为规范桶标识。
func MapRegion(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return BucketUnknown
	}
	parts := strings.Split(raw, "|")
	for len(parts) < 5 {
		parts = append(parts, "")
	}
	country := cleanField(parts[0])
	province := cleanField(parts[1])
	city := cleanField(parts[2])
	isp := cleanField(parts[3])
	iso := strings.ToUpper(cleanField(parts[4]))

	if country == "" || strings.EqualFold(country, "Reserved") || strings.Contains(country, "内网") || strings.Contains(isp, "内网") {
		return BucketUnknown
	}

	if hkMoTw := mapSAROrTW(country, province, iso); hkMoTw != "" {
		return hkMoTw
	}

	if country == "中国" || iso == "CN" {
		carrier := mapCarrier(isp)
		prov := mapProvinceSlug(province)
		if prov == "" {
			prov = mapProvinceSlug(city)
		}
		if prov != "" {
			return "cn:" + carrier + ":" + prov
		}
		return "cn:" + carrier
	}

	if isISO2(iso) {
		return "intl:" + strings.ToLower(iso)
	}
	return BucketUnknown
}

func cleanField(s string) string {
	s = strings.TrimSpace(s)
	if s == "0" {
		return ""
	}
	return s
}

func isISO2(s string) bool {
	return len(s) == 2 && s[0] >= 'A' && s[0] <= 'Z' && s[1] >= 'A' && s[1] <= 'Z'
}

func mapSAROrTW(country, province, iso string) string {
	switch {
	case iso == "HK" || strings.Contains(province, "香港") || strings.Contains(country, "香港"):
		return "intl:hk"
	case iso == "MO" || strings.Contains(province, "澳门") || strings.Contains(country, "澳门"):
		return "intl:mo"
	case iso == "TW" || strings.Contains(province, "台湾") || strings.Contains(country, "台湾"):
		return "intl:tw"
	default:
		return ""
	}
}

func mapCarrier(isp string) string {
	lower := strings.ToLower(isp)
	switch {
	case strings.Contains(isp, "电信") || strings.Contains(lower, "chinanet") || strings.Contains(lower, "china telecom") || strings.Contains(lower, "chinatelecom"):
		return CarrierCT
	case strings.Contains(isp, "联通") || strings.Contains(isp, "网通") || strings.Contains(lower, "china unicom") || strings.Contains(lower, "chinaunicom") || strings.Contains(lower, "cnc"):
		return CarrierCU
	case strings.Contains(isp, "移动") || strings.Contains(isp, "铁通") || strings.Contains(lower, "china mobile") || strings.Contains(lower, "chinamobile") || strings.Contains(lower, "cmcc"):
		return CarrierCM
	default:
		return CarrierOther
	}
}

var cnProvinceSlugs = map[string]string{
	"北京":  "beijing",
	"天津":  "tianjin",
	"上海":  "shanghai",
	"重庆":  "chongqing",
	"河北":  "hebei",
	"山西":  "shanxi",
	"辽宁":  "liaoning",
	"吉林":  "jilin",
	"黑龙江": "heilongjiang",
	"江苏":  "jiangsu",
	"浙江":  "zhejiang",
	"安徽":  "anhui",
	"福建":  "fujian",
	"江西":  "jiangxi",
	"山东":  "shandong",
	"河南":  "henan",
	"湖北":  "hubei",
	"湖南":  "hunan",
	"广东":  "guangdong",
	"海南":  "hainan",
	"四川":  "sichuan",
	"贵州":  "guizhou",
	"云南":  "yunnan",
	"陕西":  "shaanxi",
	"甘肃":  "gansu",
	"青海":  "qinghai",
	"内蒙古": "neimenggu",
	"广西":  "guangxi",
	"西藏":  "xizang",
	"宁夏":  "ningxia",
	"新疆":  "xinjiang",
	"广州":  "guangdong", // ip2region v3.19.0 ipv6_source.txt 中极少数段省份列记为地级市
	"武汉":  "hubei",
}

func mapProvinceSlug(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || s == "0" {
		return ""
	}
	if slug, ok := cnProvinceSlugs[s]; ok {
		return slug
	}
	for _, suffix := range []string{"维吾尔自治区", "壮族自治区", "回族自治区", "自治区", "特别行政区", "省", "市"} {
		s = strings.TrimSuffix(s, suffix)
	}
	if slug, ok := cnProvinceSlugs[s]; ok {
		return slug
	}
	return ""
}
