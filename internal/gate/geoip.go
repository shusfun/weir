package gate

import (
	"compress/gzip"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/oschwald/maxminddb-golang/v2"

	"github.com/shusfun/weir/internal/netbucket"
	"github.com/shusfun/weir/packages/contracts"
)

const (
	gateGeoCityFile     = "dbip-city-lite.mmdb"
	gateGeoCityGZFile   = "dbip-city-lite.mmdb.gz"
	gateGeoCityMetaFile = "dbip-city-lite.meta.json"
	gateGeoASNFile      = "dbip-asn-lite.mmdb"
	gateGeoASNGZFile    = "dbip-asn-lite.mmdb.gz"
	gateGeoASNMetaFile  = "dbip-asn-lite.meta.json"

	geoIPSyncInterval = 24 * time.Hour
	geoIPRetryMin     = 30 * time.Second
	geoIPRetryMax     = time.Hour
)

type gateGeoAssetSpec struct {
	kind     string
	mmdbName string
	gzName   string
	metaName string
	maxRaw   int64
	dbSubstr string
}

var gateGeoAssetSpecs = []gateGeoAssetSpec{
	{
		kind:     "city",
		mmdbName: gateGeoCityFile,
		gzName:   gateGeoCityGZFile,
		metaName: gateGeoCityMetaFile,
		maxRaw:   contracts.MaxGeoIPUncompressedCity,
		dbSubstr: "city",
	},
	{
		kind:     "asn",
		mmdbName: gateGeoASNFile,
		gzName:   gateGeoASNGZFile,
		metaName: gateGeoASNMetaFile,
		maxRaw:   contracts.MaxGeoIPUncompressedASN,
		dbSubstr: "asn",
	},
}

func gateGeoSpec(kind string) (gateGeoAssetSpec, bool) {
	for _, sp := range gateGeoAssetSpecs {
		if sp.kind == kind {
			return sp, true
		}
	}
	return gateGeoAssetSpec{}, false
}

type gateCityRecord struct {
	City struct {
		Names map[string]string `maxminddb:"names"`
	} `maxminddb:"city"`
	Country struct {
		ISOCode string `maxminddb:"iso_code"`
	} `maxminddb:"country"`
	Subdivisions []struct {
		ISOCode string            `maxminddb:"iso_code"`
		Names   map[string]string `maxminddb:"names"`
	} `maxminddb:"subdivisions"`
	Location struct {
		Latitude  float64 `maxminddb:"latitude"`
		Longitude float64 `maxminddb:"longitude"`
	} `maxminddb:"location"`
}

type gateASNRecord struct {
	Number uint32 `maxminddb:"autonomous_system_number"`
	Org    string `maxminddb:"autonomous_system_organization"`
}

// gateGeoDB 在 Gate / Helper 进程本地查询 DB-IP City/ASN MMDB 与 CN netbucket，
// 并以进程内临时密钥计算 HMAC-SHA256 64 位客户端去重摘要。
// 读写统一经 sync.RWMutex 保护，避免 Linux mmap 延迟 munmap 引发 SIGSEGV。
type gateGeoDB struct {
	mu              sync.RWMutex
	dir             string
	city            *maxminddb.Reader
	asn             *maxminddb.Reader
	meta            map[string]contracts.GeoIPAssetMeta
	netbucket       *netbucket.VIndexCache
	netbucketLookup func(netip.Addr) (province, carrier string)
	ephemeralKey    [32]byte
}

func newGateGeoDB(dir string) *gateGeoDB {
	var key [32]byte
	if _, err := rand.Read(key[:]); err != nil {
		// 系统熵源不可用时退化为固定零键仍会违背隐私隔离目标，直接 panic fail-closed。
		panic("geoip: crypto/rand unavailable")
	}
	return newGateGeoDBWithKey(dir, key)
}

func newGateGeoDBWithKey(dir string, key [32]byte) *gateGeoDB {
	return &gateGeoDB{
		dir:          dir,
		meta:         map[string]contracts.GeoIPAssetMeta{},
		ephemeralKey: key,
	}
}

func (g *gateGeoDB) Close() {
	if g == nil {
		return
	}
	g.mu.Lock()
	city, asn := g.city, g.asn
	g.city, g.asn = nil, nil
	g.mu.Unlock()
	if city != nil {
		_ = city.Close()
	}
	if asn != nil {
		_ = asn.Close()
	}
}

func (g *gateGeoDB) Ready() bool {
	if g == nil {
		return false
	}
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.city != nil
}

func (g *gateGeoDB) SetNetbucket(nb *netbucket.VIndexCache) {
	if g == nil {
		return
	}
	g.mu.Lock()
	g.netbucket = nb
	g.mu.Unlock()
}

func (g *gateGeoDB) SetNetbucketLookup(fn func(netip.Addr) (string, string)) {
	if g == nil {
		return
	}
	g.mu.Lock()
	g.netbucketLookup = fn
	g.mu.Unlock()
}

func (g *gateGeoDB) Reload() error {
	if g == nil || strings.TrimSpace(g.dir) == "" {
		return nil
	}
	var nextCity, nextASN *maxminddb.Reader
	var err error
	cityPath := filepath.Join(g.dir, gateGeoCityFile)
	if fi, statErr := os.Stat(cityPath); statErr == nil && fi.Mode().IsRegular() {
		nextCity, err = maxminddb.Open(cityPath)
		if err != nil {
			return errors.New("geoip_city_open_failed")
		}
		if !strings.Contains(strings.ToLower(nextCity.Metadata.DatabaseType), "city") {
			_ = nextCity.Close()
			return errors.New("geoip_city_type_invalid")
		}
	}
	asnPath := filepath.Join(g.dir, gateGeoASNFile)
	if fi, statErr := os.Stat(asnPath); statErr == nil && fi.Mode().IsRegular() {
		nextASN, err = maxminddb.Open(asnPath)
		if err != nil {
			if nextCity != nil {
				_ = nextCity.Close()
			}
			return errors.New("geoip_asn_open_failed")
		}
		if !strings.Contains(strings.ToLower(nextASN.Metadata.DatabaseType), "asn") {
			if nextCity != nil {
				_ = nextCity.Close()
			}
			_ = nextASN.Close()
			return errors.New("geoip_asn_type_invalid")
		}
	}
	meta := loadGateGeoMetas(g.dir)
	g.mu.Lock()
	oldCity, oldASN := g.city, g.asn
	g.city, g.asn = nextCity, nextASN
	g.meta = meta
	g.mu.Unlock()
	if oldCity != nil {
		_ = oldCity.Close()
	}
	if oldASN != nil {
		_ = oldASN.Close()
	}
	return nil
}

func (g *gateGeoDB) hmac64(addr netip.Addr) uint64 {
	raw := addr.Unmap().As16()
	mac := hmac.New(sha256.New, g.ephemeralKey[:])
	_, _ = mac.Write(raw[:])
	sum := mac.Sum(nil)
	return binary.BigEndian.Uint64(sum[:8])
}

// LookupAndHash 在栈内解析源 IP、查询本地 MMDB（及 CN netbucket）并计算进程内临时 HMAC 去重摘要。
// 约定：
//   - rawIP 非法或为私网/回环/非全球单播地址时，返回 clientHash=0, ok=false（调用方应跳过）；
//   - rawIP 合法且为公网地址但 City 库未就绪时，仍返回非零 clientHash 与 ok=false（调用方记为位置未知）；
//   - 绝不将 rawIP 或 ParseAddr 错误拼入任何返回值或日志。
func (g *gateGeoDB) LookupAndHash(rawIP string) (contracts.ClientGeoKey, uint64, bool) {
	if g == nil {
		return contracts.ClientGeoKey{}, 0, false
	}
	trimmed := strings.Trim(strings.TrimSpace(rawIP), "[]")
	addr, err := netip.ParseAddr(trimmed)
	if err != nil {
		return contracts.ClientGeoKey{}, 0, false
	}
	addr = addr.Unmap()
	if !addr.IsGlobalUnicast() || addr.IsPrivate() || addr.IsLoopback() {
		return contracts.ClientGeoKey{}, 0, false
	}
	hash := g.hmac64(addr)

	g.mu.RLock()
	defer g.mu.RUnlock()
	if g.city == nil {
		return contracts.ClientGeoKey{}, hash, false
	}

	var key contracts.ClientGeoKey
	var rec gateCityRecord
	res := g.city.Lookup(addr)
	if !res.Found() || res.Decode(&rec) != nil {
		return contracts.ClientGeoKey{}, hash, false
	}
	cc := strings.ToUpper(strings.TrimSpace(rec.Country.ISOCode))
	if len(cc) == 2 && cc[0] >= 'A' && cc[0] <= 'Z' && cc[1] >= 'A' && cc[1] <= 'Z' {
		key.Country = cc
	}
	if len(rec.Subdivisions) > 0 {
		subRaw := rec.Subdivisions[0].Names["en"]
		if subRaw == "" {
			subRaw = rec.Subdivisions[0].ISOCode
		}
		key.Subdivision = normalizeGeoSlug(subRaw, contracts.MaxClientGeoSubdivisionLen)
	}
	cityEN := rec.City.Names["en"]
	cityZH := rec.City.Names["zh-CN"]
	key.City = normalizeGeoSlug(cityEN, contracts.MaxClientGeoCityLen)
	display := cityZH
	if display == "" {
		display = cityEN
	}
	key.CityName = sanitizeGeoDisplay(display, contracts.MaxClientGeoCityNameLen)
	if rec.Location.Latitude != 0 || rec.Location.Longitude != 0 {
		lat := contracts.Round2CoarseCoord(rec.Location.Latitude)
		lon := contracts.Round2CoarseCoord(rec.Location.Longitude)
		if lat >= -90 && lat <= 90 && lon >= -180 && lon <= 180 {
			key.Lat = &lat
			key.Lon = &lon
		}
	}
	if g.asn != nil {
		var a gateASNRecord
		if ar := g.asn.Lookup(addr); ar.Found() && ar.Decode(&a) == nil {
			key.ASN = a.Number
			key.Org = sanitizeGeoDisplay(a.Org, contracts.MaxClientGeoOrgLen)
		}
	}
	if key.Country == "CN" {
		if g.netbucketLookup != nil {
			prov, carrier := g.netbucketLookup(addr)
			key.Province = normalizeGeoSlug(prov, contracts.MaxClientGeoProvinceLen)
			key.Carrier = normalizeCNCarrier(carrier)
		} else if g.netbucket != nil {
			prov, carrier := parseCNNetbucket(g.netbucket.LookupAddr(addr))
			key.Province = prov
			key.Carrier = carrier
		}
	}
	if contracts.ValidateClientGeoKey(key) != nil {
		return contracts.ClientGeoKey{}, hash, false
	}
	return key, hash, true
}

func normalizeCNCarrier(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "ct", "cu", "cm", "other":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return ""
	}
}

func parseCNNetbucket(bucket string) (province, carrier string) {
	if !strings.HasPrefix(bucket, "cn:") {
		return "", ""
	}
	parts := strings.Split(strings.TrimPrefix(bucket, "cn:"), ":")
	if len(parts) >= 1 {
		carrier = normalizeCNCarrier(parts[0])
	}
	if len(parts) >= 2 {
		province = normalizeGeoSlug(parts[1], contracts.MaxClientGeoProvinceLen)
	}
	return province, carrier
}

func normalizeGeoSlug(raw string, maxLen int) string {
	raw = strings.ToLower(strings.TrimSpace(raw))
	if raw == "" || contracts.IsIPLiteral(raw) {
		return ""
	}
	var b strings.Builder
	b.Grow(len(raw))
	lastDash := false
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		switch {
		case (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9'):
			b.WriteByte(c)
			lastDash = false
		case c == ' ' || c == '-' || c == '_' || c == '.':
			if !lastDash && b.Len() > 0 {
				b.WriteByte('-')
				lastDash = true
			}
		}
		if b.Len() >= maxLen {
			break
		}
	}
	out := strings.Trim(b.String(), "-")
	if contracts.IsIPLiteral(out) {
		return ""
	}
	return out
}

func sanitizeGeoDisplay(raw string, maxLen int) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || contracts.IsIPLiteral(raw) {
		return ""
	}
	var b strings.Builder
	for _, r := range raw {
		if r < 0x20 || r == 0x7f {
			continue
		}
		if b.Len()+len(string(r)) > maxLen {
			break
		}
		b.WriteRune(r)
	}
	out := strings.TrimSpace(b.String())
	if contracts.IsIPLiteral(out) {
		return ""
	}
	return out
}

func loadGateGeoMetas(dir string) map[string]contracts.GeoIPAssetMeta {
	out := make(map[string]contracts.GeoIPAssetMeta, len(gateGeoAssetSpecs))
	for _, sp := range gateGeoAssetSpecs {
		raw, err := os.ReadFile(filepath.Join(dir, sp.metaName))
		if err != nil {
			continue
		}
		var meta contracts.GeoIPAssetMeta
		if json.Unmarshal(raw, &meta) != nil {
			continue
		}
		if meta.Kind != sp.kind || !isLowerHex64(meta.GZSHA256) || !isLowerHex64(meta.RawSHA256) ||
			meta.GZSize <= 0 || meta.GZSize > contracts.MaxGeoIPCompressedBytes ||
			meta.RawSize <= 0 || meta.RawSize > sp.maxRaw {
			continue
		}
		out[sp.kind] = meta
	}
	return out
}

func cleanupGeoIPTempFiles(dir string) {
	if strings.TrimSpace(dir) == "" {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if strings.HasSuffix(name, ".part") || strings.HasSuffix(name, ".gz") {
			_ = os.Remove(filepath.Join(dir, name))
		}
	}
}

// extractAndVerifyGeoIPGZ 校验 .mmdb.gz 的压缩摘要与大小后，以 io.LimitReader 有界流式解压到 .mmdb.part，
// 同时计算 raw_sha256 并探测是否超出解压上限（防 zip bomb 静默截断），校验 MMDB 类型后原子替换并清理 .gz。
func extractAndVerifyGeoIPGZ(gzPath, mmdbPath, metaPath string, meta contracts.GeoIPAssetMeta) error {
	spec, ok := gateGeoSpec(meta.Kind)
	if !ok {
		return errors.New("geoip_kind_invalid")
	}
	if !isLowerHex64(meta.GZSHA256) || !isLowerHex64(meta.RawSHA256) ||
		meta.GZSize <= 0 || meta.GZSize > contracts.MaxGeoIPCompressedBytes ||
		meta.RawSize <= 0 || meta.RawSize > spec.maxRaw {
		return errors.New("geoip_meta_invalid")
	}
	if !fileMatchesSHA256Size(gzPath, meta.GZSHA256, meta.GZSize) {
		return errors.New("geoip_gz_digest_mismatch")
	}
	gzFile, err := os.Open(gzPath)
	if err != nil {
		return errors.New("geoip_gz_open_failed")
	}
	defer gzFile.Close()
	gzr, err := gzip.NewReader(gzFile)
	if err != nil {
		return errors.New("geoip_gzip_invalid")
	}
	defer gzr.Close()

	partPath := mmdbPath + ".part"
	_ = os.Remove(partPath)
	out, err := os.OpenFile(partPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0640)
	if err != nil {
		return errors.New("geoip_part_create_failed")
	}
	hasher := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(out, hasher), io.LimitReader(gzr, spec.maxRaw+1))
	closeErr := out.Close()
	if copyErr != nil || closeErr != nil {
		_ = os.Remove(partPath)
		return errors.New("geoip_decompress_failed")
	}
	if written > spec.maxRaw {
		_ = os.Remove(partPath)
		return errors.New("geoip_decompress_limit")
	}
	if written != meta.RawSize || !strings.EqualFold(hex.EncodeToString(hasher.Sum(nil)), meta.RawSHA256) {
		_ = os.Remove(partPath)
		return errors.New("geoip_raw_digest_mismatch")
	}
	reader, err := maxminddb.Open(partPath)
	if err != nil {
		_ = os.Remove(partPath)
		return errors.New("geoip_mmdb_invalid")
	}
	dbTypeOK := strings.Contains(strings.ToLower(reader.Metadata.DatabaseType), spec.dbSubstr)
	_ = reader.Close()
	if !dbTypeOK {
		_ = os.Remove(partPath)
		return errors.New("geoip_mmdb_type_mismatch")
	}
	if err := os.Rename(partPath, mmdbPath); err != nil {
		_ = os.Remove(partPath)
		return errors.New("geoip_mmdb_rename_failed")
	}
	metaBytes, err := json.Marshal(meta)
	if err != nil {
		return errors.New("geoip_meta_encode_failed")
	}
	if err := writeAtomic(metaPath, metaBytes); err != nil {
		return errors.New("geoip_meta_write_failed")
	}
	_ = os.Remove(gzPath)
	return nil
}

func (a *Agent) geoipDir() string {
	if strings.TrimSpace(a.P.Data) == "" {
		return ""
	}
	return filepath.Join(a.P.Data, "geoip")
}

func (a *Agent) ensureGeoDB() *gateGeoDB {
	a.clientGeoMu.Lock()
	g := a.geoDB
	created := false
	if g == nil {
		g = newGateGeoDB(a.geoipDir())
		a.geoDB = g
		created = true
	}
	a.clientGeoMu.Unlock()
	if created {
		if dir := a.geoipDir(); dir != "" {
			_ = g.Reload()
		}
		a.netbucketMu.Lock()
		nb := a.netbucket
		a.netbucketMu.Unlock()
		if nb != nil {
			g.SetNetbucket(nb)
		}
	}
	return g
}

func (a *Agent) closeGeoDB() {
	a.clientGeoMu.Lock()
	g := a.geoDB
	a.geoDB = nil
	a.clientGeoMu.Unlock()
	if g != nil {
		g.Close()
	}
}

func (a *Agent) geoipSyncLoop(ctx context.Context) {
	if a.isScout() {
		return
	}
	wait := geoIPRetryMin
	for ctx.Err() == nil {
		if err := a.syncGeoIPOnce(ctx); err == nil {
			wait = geoIPRetryMin
			sleep(ctx, geoIPSyncInterval)
			continue
		} else if ctx.Err() == nil {
			log.Printf("operation=geoip.sync stage=sync outcome=failed error_code=%s", fixedGeoErrCode(err))
		}
		sleep(ctx, wait)
		if wait < geoIPRetryMax {
			wait *= 2
			if wait > geoIPRetryMax {
				wait = geoIPRetryMax
			}
		}
	}
}

func fixedGeoErrCode(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	for i := 0; i < len(msg); i++ {
		c := msg[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_') {
			return "sync_failed"
		}
	}
	if len(msg) == 0 || len(msg) > 64 {
		return "sync_failed"
	}
	return msg
}

func (a *Agent) syncGeoIPOnce(ctx context.Context) error {
	if a.isScout() || a.center == nil {
		return nil
	}
	dir := a.geoipDir()
	if dir == "" {
		return nil
	}
	if err := os.MkdirAll(dir, 0750); err != nil {
		return errors.New("geoip_dir_failed")
	}
	var manifest contracts.GeoIPManifest
	if _, err := a.center.call(ctx, "GET", "/agent/geoip/manifest", nil, &manifest); err != nil {
		return errors.New("geoip_manifest_unavailable")
	}
	if !manifest.Ready || len(manifest.Assets) == 0 {
		return errors.New("geoip_manifest_unready")
	}
	localMetas := loadGateGeoMetas(dir)
	updated := false
	for _, meta := range manifest.Assets {
		sp, ok := gateGeoSpec(meta.Kind)
		if !ok {
			continue
		}
		mmdbPath := filepath.Join(dir, sp.mmdbName)
		metaPath := filepath.Join(dir, sp.metaName)
		if cur, exists := localMetas[meta.Kind]; exists &&
			cur.GZSHA256 == meta.GZSHA256 && cur.RawSHA256 == meta.RawSHA256 {
			if fi, err := os.Stat(mmdbPath); err == nil && fi.Mode().IsRegular() && fi.Size() == meta.RawSize {
				continue
			}
		}
		gzPath := filepath.Join(dir, sp.gzName)
		if err := a.center.downloadFile(ctx, "/agent/geoip/"+meta.Kind, meta.GZSHA256, meta.GZSize, gzPath); err != nil {
			_ = os.Remove(gzPath)
			return errors.New("geoip_download_failed")
		}
		if err := extractAndVerifyGeoIPGZ(gzPath, mmdbPath, metaPath, meta); err != nil {
			_ = os.Remove(gzPath)
			return err
		}
		updated = true
		prefix := meta.GZSHA256
		if len(prefix) > 12 {
			prefix = prefix[:12]
		}
		log.Printf("operation=geoip.sync kind=%s gz_sha256_prefix=%s action=download outcome=succeeded", meta.Kind, prefix)
	}
	if updated {
		if err := a.ensureGeoDB().Reload(); err != nil {
			return err
		}
		if a.helper != nil {
			if err := a.helper.call(ctx, "POST", "/edgefront/geoip/reload", nil, nil); err != nil {
				return errors.New("geoip_helper_reload_failed")
			}
		}
		log.Printf("operation=geoip.sync action=reload outcome=succeeded")
	}
	return nil
}
