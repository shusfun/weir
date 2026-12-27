// Package geoip 按 IP 查地理位置与运营商，数据用 DB-IP 的免费 Lite 库（CC BY 4.0，页面上要注明来源）。
// 中心每月下载一次 City Lite 与 ASN Lite 的 mmdb，缓存在数据目录里；Gate 不下载。
// DB-IP 不提供摘要，下载后以「能按 mmdb 打开、库类型对得上」校验，校验不过不替换旧文件。
package geoip

import (
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/oschwald/maxminddb-golang/v2"
	"github.com/shusfun/weir/packages/contracts"
)

// Location 是一次查询的结果；数据库里没有的字段留空，页面显示「未知」。
type Location struct {
	IP      string  `json:"ip,omitempty"`
	Lat     float64 `json:"lat"`
	Lon     float64 `json:"lon"`
	City    string  `json:"city,omitempty"`
	Region  string  `json:"region,omitempty"`
	Country string  `json:"country,omitempty"` // ISO 3166 两位代码
	ASN     uint    `json:"asn,omitempty"`
	Org     string  `json:"org,omitempty"`
}

// Status 是数据库的状态：Ready 为假时 Error 写明原因。
type Status struct {
	Ready         bool      `json:"ready"`
	Built         time.Time `json:"built,omitempty"`
	Error         string    `json:"error,omitempty"`
	Fetched       time.Time `json:"fetched,omitempty"`
	PrefixBuildMS int64     `json:"-"`
}

const (
	cityFile     = "dbip-city-lite.mmdb"
	cityGZFile   = "dbip-city-lite.mmdb.gz"
	cityMetaFile = "dbip-city-lite.meta.json"
	asnFile      = "dbip-asn-lite.mmdb"
	asnGZFile    = "dbip-asn-lite.mmdb.gz"
	asnMetaFile  = "dbip-asn-lite.meta.json"
	maxAge       = 35 * 24 * time.Hour
	maxSize      = 512 << 20
)

// 连续失败时的渐进退避阶梯：首次失败 5 分钟后重试，第四次起封顶 6 小时。
var retryBackoff = []time.Duration{5 * time.Minute, 30 * time.Minute, 2 * time.Hour, 6 * time.Hour}

type assetFiles struct {
	kind          string
	dbType        string
	rawName       string
	gzName        string
	metaName      string
	maxRawSize    int64
	urlPrefixKind string
}

var geoAssetSpecs = []assetFiles{
	{
		kind:          "city",
		dbType:        "City",
		rawName:       cityFile,
		gzName:        cityGZFile,
		metaName:      cityMetaFile,
		maxRawSize:    contracts.MaxGeoIPUncompressedCity,
		urlPrefixKind: "city-lite",
	},
	{
		kind:          "asn",
		dbType:        "ASN",
		rawName:       asnFile,
		gzName:        asnGZFile,
		metaName:      asnMetaFile,
		maxRawSize:    contracts.MaxGeoIPUncompressedASN,
		urlPrefixKind: "asn-lite",
	},
}

func assetSpecByKind(kind string) (assetFiles, bool) {
	for _, spec := range geoAssetSpecs {
		if spec.kind == kind {
			return spec, true
		}
	}
	return assetFiles{}, false
}

// DB 是查询器；Dir 下放两个 mmdb。零值不可用，用 Open。
type DB struct {
	Dir  string
	HTTP *http.Client
	// BaseURL 默认 https://download.db-ip.com/free（测试中替换）。
	BaseURL string

	mu       sync.RWMutex
	city     *maxminddb.Reader
	prefixes []netip.Prefix
	asn      *maxminddb.Reader
	assets   map[string]contracts.GeoIPAssetMeta
	status   Status
	closed   bool
	tried    time.Time
	failures int
	fetchMu  sync.Mutex
	bgWG     sync.WaitGroup
}

// Open 打开已下载的数据库（没有也返回可用的 DB，Lookup 返回未就绪）。
func Open(dir string) *DB {
	return open(dir, false)
}

func OpenBackground(dir string) *DB {
	return open(dir, true)
}

func open(dir string, background bool) *DB {
	d := &DB{Dir: dir, BaseURL: "https://download.db-ip.com/free", HTTP: &http.Client{Timeout: 10 * time.Minute}}
	if background {
		d.fetchMu.Lock()
		d.bgWG.Add(1)
		go func() {
			defer d.bgWG.Done()
			defer d.fetchMu.Unlock()
			_ = d.reload()
		}()
	} else {
		_ = d.reload()
	}
	return d
}

// Close 等待后台初始化加载结束并释放已打开的 mmdb 句柄，可重复调用。
func (d *DB) Close() error {
	if d == nil {
		return nil
	}
	d.mu.Lock()
	d.closed = true
	d.mu.Unlock()
	d.bgWG.Wait()
	d.mu.Lock()
	defer d.mu.Unlock()
	var err error
	if d.city != nil {
		err = errors.Join(err, d.city.Close())
		d.city = nil
	}
	if d.asn != nil {
		err = errors.Join(err, d.asn.Close())
		d.asn = nil
	}
	d.prefixes = nil
	d.status.Ready = false
	return err
}

func (d *DB) reload() error {
	return d.reloadSnapshot(nil, 0)
}

func (d *DB) reloadSnapshot(prefixes []netip.Prefix, buildMS int64) error {
	city, err := maxminddb.Open(filepath.Join(d.Dir, cityFile))
	if err != nil {
		d.mu.Lock()
		d.status.Error = "IP 定位数据还没有下载"
		d.mu.Unlock()
		return err
	}
	if prefixes == nil {
		started := time.Now()
		prefixes, err = countryPrefixes(city)
		if err != nil {
			_ = city.Close()
			d.mu.Lock()
			d.status.Error = err.Error()
			d.mu.Unlock()
			return err
		}
		buildMS = time.Since(started).Milliseconds()
	}
	asn, _ := maxminddb.Open(filepath.Join(d.Dir, asnFile))
	assets := d.loadAssetMetas()
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		_ = city.Close()
		if asn != nil {
			_ = asn.Close()
		}
		return errors.New("geoip database closed")
	}
	if d.city != nil {
		_ = d.city.Close()
	}
	if d.asn != nil {
		_ = d.asn.Close()
	}
	d.city, d.asn = city, asn
	d.prefixes = prefixes
	d.assets = assets
	// 是否过期看本机下载的时间（文件修改时间）：DB-IP 当月的文件可能是上个月构建的。
	fetched := d.status.Fetched
	if fi, err := os.Stat(filepath.Join(d.Dir, cityFile)); err == nil {
		fetched = fi.ModTime()
	}
	d.status = Status{Ready: true, Built: city.Metadata.BuildTime(), Fetched: fetched, PrefixBuildMS: buildMS}
	d.mu.Unlock()
	return nil
}

func validHexSHA256(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < 64; i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func (d *DB) loadAssetMetas() map[string]contracts.GeoIPAssetMeta {
	out := make(map[string]contracts.GeoIPAssetMeta, len(geoAssetSpecs))
	for _, spec := range geoAssetSpecs {
		raw, err := os.ReadFile(filepath.Join(d.Dir, spec.metaName))
		if err != nil {
			continue
		}
		var meta contracts.GeoIPAssetMeta
		if err := json.Unmarshal(raw, &meta); err != nil {
			continue
		}
		if meta.Kind != spec.kind || !validHexSHA256(meta.GZSHA256) || !validHexSHA256(meta.RawSHA256) ||
			meta.GZSize <= 0 || meta.GZSize > contracts.MaxGeoIPCompressedBytes ||
			meta.RawSize <= 0 || meta.RawSize > spec.maxRawSize {
			continue
		}
		fi, err := os.Stat(filepath.Join(d.Dir, spec.gzName))
		if err != nil || !fi.Mode().IsRegular() || fi.Size() != meta.GZSize {
			continue
		}
		out[spec.kind] = meta
	}
	return out
}

// Manifest 返回中心已校验就绪的静态 .mmdb.gz 分发资产清单。
func (d *DB) Manifest() contracts.GeoIPManifest {
	if d == nil {
		return contracts.GeoIPManifest{}
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	var assets []contracts.GeoIPAssetMeta
	for _, spec := range geoAssetSpecs {
		if meta, ok := d.assets[spec.kind]; ok {
			assets = append(assets, meta)
		}
	}
	return contracts.GeoIPManifest{Ready: len(assets) > 0, Assets: assets}
}

// OpenCompressed 打开已校验的静态 .mmdb.gz 文件并返回其双摘要元数据。
func (d *DB) OpenCompressed(kind string) (*os.File, contracts.GeoIPAssetMeta, error) {
	if d == nil {
		return nil, contracts.GeoIPAssetMeta{}, errors.New("geoip_unavailable")
	}
	spec, ok := assetSpecByKind(kind)
	if !ok {
		return nil, contracts.GeoIPAssetMeta{}, errors.New("geoip_asset_not_found")
	}
	d.mu.RLock()
	meta, exists := d.assets[kind]
	d.mu.RUnlock()
	if !exists {
		return nil, contracts.GeoIPAssetMeta{}, errors.New("geoip_asset_not_ready")
	}
	f, err := os.Open(filepath.Join(d.Dir, spec.gzName))
	if err != nil {
		return nil, contracts.GeoIPAssetMeta{}, err
	}
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() || fi.Size() != meta.GZSize {
		_ = f.Close()
		return nil, contracts.GeoIPAssetMeta{}, errors.New("geoip_asset_corrupted")
	}
	return f, meta, nil
}

// Status 返回数据库状态。
func (d *DB) Status() Status {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.status
}

// CountryNetworks exports public country prefixes; connection classification
// stays on the Gate and never sends destination addresses to the center.
func (d *DB) CountryNetworks(country string) ([]netip.Prefix, Status, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.city == nil {
		return nil, d.status, errors.New("IP 定位数据还没有下载")
	}
	if country != "CN" {
		return nil, d.status, errors.New("unsupported country prefix snapshot")
	}
	return append([]netip.Prefix(nil), d.prefixes...), d.status, nil
}

func countryPrefixes(city *maxminddb.Reader) ([]netip.Prefix, error) {
	var prefixes []netip.Prefix
	for result := range city.Networks() {
		var rec struct {
			Country struct {
				ISOCode string `maxminddb:"iso_code"`
			} `maxminddb:"country"`
		}
		if err := result.Decode(&rec); err != nil {
			return nil, err
		}
		if rec.Country.ISOCode == "CN" {
			prefix := result.Prefix()
			prefixes = append(prefixes, prefix)
		}
	}
	if len(prefixes) == 0 {
		return nil, errors.New("中国网段为空")
	}
	return prefixes, nil
}

type cityRecord struct {
	City struct {
		Names map[string]string `maxminddb:"names"`
	} `maxminddb:"city"`
	Country struct {
		ISOCode string            `maxminddb:"iso_code"`
		Names   map[string]string `maxminddb:"names"`
	} `maxminddb:"country"`
	Subdivisions []struct {
		Names map[string]string `maxminddb:"names"`
	} `maxminddb:"subdivisions"`
	Location struct {
		Latitude  float64 `maxminddb:"latitude"`
		Longitude float64 `maxminddb:"longitude"`
	} `maxminddb:"location"`
}

type asnRecord struct {
	Number uint   `maxminddb:"autonomous_system_number"`
	Org    string `maxminddb:"autonomous_system_organization"`
}

func name(m map[string]string) string {
	for _, k := range []string{"zh-CN", "en"} {
		if v := m[k]; v != "" {
			return v
		}
	}
	for _, v := range m {
		return v
	}
	return ""
}

// Lookup 查询一个 IP；数据库未就绪或查不到时 ok 为假。
func (d *DB) Lookup(ip string) (Location, bool) {
	addr, err := netip.ParseAddr(strings.Trim(ip, "[]"))
	if err != nil {
		return Location{}, false
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.city == nil {
		return Location{}, false
	}
	var rec cityRecord
	res := d.city.Lookup(addr.Unmap())
	if !res.Found() || res.Decode(&rec) != nil || rec.Location.Latitude == 0 && rec.Location.Longitude == 0 {
		return Location{}, false
	}
	loc := Location{IP: addr.Unmap().String(), Lat: rec.Location.Latitude, Lon: rec.Location.Longitude, City: name(rec.City.Names), Country: rec.Country.ISOCode}
	if len(rec.Subdivisions) > 0 {
		loc.Region = name(rec.Subdivisions[0].Names)
	}
	if d.asn != nil {
		var a asnRecord
		if r := d.asn.Lookup(addr.Unmap()); r.Found() && r.Decode(&a) == nil {
			loc.ASN, loc.Org = a.Number, a.Org
		}
	}
	return loc, true
}

func (d *DB) retryDelay() time.Duration {
	if d.failures <= 0 {
		return 0
	}
	return retryBackoff[min(d.failures-1, len(retryBackoff)-1)]
}

// Refresh 在数据缺失或超过 35 天时下载（连续失败按 5m→30m→2h→6h 渐进退避）；成功后立即生效。
func (d *DB) Refresh(ctx context.Context, now time.Time) error {
	if !d.fetchMu.TryLock() {
		return nil
	}
	defer d.fetchMu.Unlock()
	d.mu.RLock()
	closed := d.closed
	d.mu.RUnlock()
	if closed {
		return nil
	}
	st := d.Status()
	if st.Ready && now.Sub(st.Fetched) < maxAge || d.failures > 0 && now.Sub(d.tried) < d.retryDelay() {
		return nil
	}
	return d.refreshLocked(ctx, now)
}

// ForceRefresh 跳过 maxAge 与失败退避立即执行下载与重载；若已有刷新在跑则直接返回 inProgress=true。
func (d *DB) ForceRefresh(ctx context.Context, now time.Time) (Status, bool, error) {
	if !d.fetchMu.TryLock() {
		return d.Status(), true, nil
	}
	defer d.fetchMu.Unlock()
	d.mu.RLock()
	closed := d.closed
	d.mu.RUnlock()
	if closed {
		return d.Status(), false, nil
	}
	err := d.refreshLocked(ctx, now)
	return d.Status(), false, err
}

func (d *DB) refreshLocked(ctx context.Context, now time.Time) error {
	d.tried = now
	var prefixes []netip.Prefix
	var buildMS int64
	err := d.download(ctx, now, func(city *maxminddb.Reader) error {
		started := time.Now()
		var err error
		prefixes, err = countryPrefixes(city)
		buildMS = time.Since(started).Milliseconds()
		return err
	})
	if err == nil {
		err = d.reloadSnapshot(prefixes, buildMS)
	}
	if err == nil {
		d.failures = 0
		return nil
	}
	d.failures++
	d.mu.Lock()
	d.status.Error = "IP 定位数据下载失败：" + err.Error()
	d.mu.Unlock()
	return err
}

// download 依次试本月与上月的文件（月初新文件可能还没发布）。
func (d *DB) download(ctx context.Context, now time.Time, validateCity func(*maxminddb.Reader) error) error {
	if err := os.MkdirAll(d.Dir, 0o755); err != nil {
		return err
	}
	for _, spec := range geoAssetSpecs {
		rawPath := filepath.Join(d.Dir, spec.rawName)
		gzPath := filepath.Join(d.Dir, spec.gzName)
		metaPath := filepath.Join(d.Dir, spec.metaName)
		defer os.Remove(rawPath + ".next")
		defer os.Remove(gzPath + ".next")
		defer os.Remove(metaPath + ".next")
	}
	for _, spec := range geoAssetSpecs {
		var validate func(*maxminddb.Reader) error
		if spec.kind == "city" {
			validate = validateCity
		}
		var last error
		for _, month := range []time.Time{now, now.AddDate(0, -1, 0)} {
			u := fmt.Sprintf("%s/dbip-%s-%s.mmdb.gz", strings.TrimRight(d.BaseURL, "/"), spec.urlPrefixKind, month.Format("2006-01"))
			if last = d.fetch(ctx, u, spec, now, validate); last == nil {
				break
			}
		}
		if last != nil {
			return last
		}
	}
	// 先替换 asn 再替换 city，最后替换 sidecar 元数据，保证 reload 始终看到一致资产。
	for _, spec := range []assetFiles{geoAssetSpecs[1], geoAssetSpecs[0]} {
		rawPath := filepath.Join(d.Dir, spec.rawName)
		gzPath := filepath.Join(d.Dir, spec.gzName)
		metaPath := filepath.Join(d.Dir, spec.metaName)
		if err := os.Rename(rawPath+".next", rawPath); err != nil {
			return err
		}
		if err := os.Rename(gzPath+".next", gzPath); err != nil {
			return err
		}
		if err := os.Rename(metaPath+".next", metaPath); err != nil {
			return err
		}
	}
	return nil
}

func (d *DB) fetch(ctx context.Context, u string, spec assetFiles, now time.Time, validate func(*maxminddb.Reader) error) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	resp, err := d.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s 返回 %d", u, resp.StatusCode)
	}
	rawNext := filepath.Join(d.Dir, spec.rawName+".next")
	gzNext := filepath.Join(d.Dir, spec.gzName+".next")
	metaNext := filepath.Join(d.Dir, spec.metaName+".next")

	gzTmp := gzNext + ".part"
	gzOut, err := os.Create(gzTmp)
	if err != nil {
		return err
	}
	gzHash := sha256.New()
	gzSize, err := io.Copy(io.MultiWriter(gzOut, gzHash), io.LimitReader(resp.Body, contracts.MaxGeoIPCompressedBytes+1))
	if cerr := gzOut.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(gzTmp)
		return err
	}
	if gzSize <= 0 || gzSize > contracts.MaxGeoIPCompressedBytes {
		_ = os.Remove(gzTmp)
		return errors.New("gzip 文件超过上限")
	}

	gzIn, err := os.Open(gzTmp)
	if err != nil {
		_ = os.Remove(gzTmp)
		return err
	}
	gz, err := gzip.NewReader(gzIn)
	if err != nil {
		_ = gzIn.Close()
		_ = os.Remove(gzTmp)
		return errors.New("不是 gzip 文件")
	}
	rawTmp := rawNext + ".part"
	rawOut, err := os.Create(rawTmp)
	if err != nil {
		_ = gz.Close()
		_ = gzIn.Close()
		_ = os.Remove(gzTmp)
		return err
	}
	rawHash := sha256.New()
	rawSize, err := io.Copy(io.MultiWriter(rawOut, rawHash), io.LimitReader(gz, spec.maxRawSize+1))
	if cerr := rawOut.Close(); err == nil {
		err = cerr
	}
	if gerr := gz.Close(); err == nil {
		err = gerr
	}
	_ = gzIn.Close()
	if err != nil {
		_ = os.Remove(rawTmp)
		_ = os.Remove(gzTmp)
		return err
	}
	if rawSize <= 0 || rawSize > spec.maxRawSize {
		_ = os.Remove(rawTmp)
		_ = os.Remove(gzTmp)
		return errors.New("mmdb 解压后超过上限")
	}

	r, err := maxminddb.Open(rawTmp)
	if err != nil {
		_ = os.Remove(rawTmp)
		_ = os.Remove(gzTmp)
		return errors.New("下载的文件不是有效的 mmdb")
	}
	ok := strings.Contains(r.Metadata.DatabaseType, spec.dbType)
	builtAt := r.Metadata.BuildTime().UTC()
	if ok && validate != nil {
		err = validate(r)
	}
	_ = r.Close()
	if err != nil {
		_ = os.Remove(rawTmp)
		_ = os.Remove(gzTmp)
		return err
	}
	if !ok {
		_ = os.Remove(rawTmp)
		_ = os.Remove(gzTmp)
		return fmt.Errorf("库类型不对：需要 %s", spec.dbType)
	}

	meta := contracts.GeoIPAssetMeta{
		Kind:      spec.kind,
		GZSHA256:  hex.EncodeToString(gzHash.Sum(nil)),
		GZSize:    gzSize,
		RawSHA256: hex.EncodeToString(rawHash.Sum(nil)),
		RawSize:   rawSize,
		BuiltAt:   builtAt,
		UpdatedAt: now.UTC(),
	}
	metaBytes, err := json.Marshal(meta)
	if err != nil {
		_ = os.Remove(rawTmp)
		_ = os.Remove(gzTmp)
		return err
	}
	if err := os.WriteFile(metaNext, metaBytes, 0o644); err != nil {
		_ = os.Remove(rawTmp)
		_ = os.Remove(gzTmp)
		return err
	}
	if err := os.Rename(rawTmp, rawNext); err != nil {
		_ = os.Remove(rawTmp)
		_ = os.Remove(gzTmp)
		_ = os.Remove(metaNext)
		return err
	}
	if err := os.Rename(gzTmp, gzNext); err != nil {
		_ = os.Remove(rawNext)
		_ = os.Remove(gzTmp)
		_ = os.Remove(metaNext)
		return err
	}
	return nil
}
