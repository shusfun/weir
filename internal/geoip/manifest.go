package geoip

import (
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/oschwald/maxminddb-golang/v2"
	"github.com/shusfun/weir/packages/contracts"
)

// 分发清单不可用原因统一口径（仅三档，页面直接展示）。
const (
	ManifestReasonLoading  = "正在加载"
	ManifestReasonMissing  = "缺分发文件"
	ManifestReasonMismatch = "校验不匹配"
)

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

func fileSHA256Size(path string, maxSize int64) (string, int64, bool, error) {
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", 0, false, nil
		}
		return "", 0, false, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		return "", 0, true, errors.New("not a regular file")
	}
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, maxSize+1))
	if err != nil {
		return "", 0, true, err
	}
	if n <= 0 || n > maxSize {
		return "", n, true, errors.New("size out of bounds")
	}
	return hex.EncodeToString(h.Sum(nil)), n, true, nil
}

func loadAssetMeta(dir string, spec assetFiles) (contracts.GeoIPAssetMeta, string) {
	raw, err := os.ReadFile(filepath.Join(dir, spec.metaName))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return contracts.GeoIPAssetMeta{}, ManifestReasonMissing
		}
		return contracts.GeoIPAssetMeta{}, ManifestReasonMismatch
	}
	var meta contracts.GeoIPAssetMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		return contracts.GeoIPAssetMeta{}, ManifestReasonMismatch
	}
	if meta.Kind != spec.kind || !validHexSHA256(meta.GZSHA256) || !validHexSHA256(meta.RawSHA256) ||
		meta.GZSize <= 0 || meta.GZSize > contracts.MaxGeoIPCompressedBytes ||
		meta.RawSize <= 0 || meta.RawSize > spec.maxRawSize {
		return contracts.GeoIPAssetMeta{}, ManifestReasonMismatch
	}
	gzHash, gzSize, gzExists, err := fileSHA256Size(filepath.Join(dir, spec.gzName), contracts.MaxGeoIPCompressedBytes)
	if !gzExists && err == nil {
		return contracts.GeoIPAssetMeta{}, ManifestReasonMissing
	}
	if err != nil || gzSize != meta.GZSize || gzHash != meta.GZSHA256 {
		return contracts.GeoIPAssetMeta{}, ManifestReasonMismatch
	}
	// 若本地存在原始 .mmdb，一并核对大小与摘要，防止仅篡改 meta.RawSHA256 时漏检。
	rawHash, rawSize, rawExists, err := fileSHA256Size(filepath.Join(dir, spec.rawName), spec.maxRawSize)
	if rawExists && (err != nil || rawSize != meta.RawSize || rawHash != meta.RawSHA256) {
		return contracts.GeoIPAssetMeta{}, ManifestReasonMismatch
	}
	return meta, ""
}

func (d *DB) loadAssetMetas() (map[string]contracts.GeoIPAssetMeta, bool, string) {
	out := make(map[string]contracts.GeoIPAssetMeta, len(geoAssetSpecs))
	var reasons []string
	for _, spec := range geoAssetSpecs {
		meta, reason := loadAssetMeta(d.Dir, spec)
		if reason != "" {
			reasons = append(reasons, spec.label+reason)
			continue
		}
		out[spec.kind] = meta
	}
	if len(reasons) > 0 {
		return out, false, strings.Join(reasons, "；")
	}
	return out, len(out) == len(geoAssetSpecs), ""
}

func validateMMDBFile(path string, spec assetFiles, validate func(*maxminddb.Reader) error) (time.Time, error) {
	r, err := maxminddb.Open(path)
	if err != nil {
		return time.Time{}, errors.New("下载的文件不是有效的 mmdb")
	}
	ok := strings.Contains(r.Metadata.DatabaseType, spec.dbType)
	builtAt := r.Metadata.BuildTime().UTC()
	if ok && validate != nil {
		err = validate(r)
	}
	_ = r.Close()
	if err != nil {
		return time.Time{}, err
	}
	if !ok {
		return time.Time{}, fmt.Errorf("库类型不对：需要 %s", spec.dbType)
	}
	return builtAt, nil
}

type maxBytesWriter struct {
	w   io.Writer
	max int64
	n   int64
}

func (l *maxBytesWriter) Write(p []byte) (int, error) {
	if l.n+int64(len(p)) > l.max {
		return 0, errors.New("gzip 文件超过上限")
	}
	n, err := l.w.Write(p)
	l.n += int64(n)
	return n, err
}

func compressMMDBToGZ(rawPath, gzTmp string, spec assetFiles) (gzHex string, gzSize int64, rawHex string, rawSize int64, err error) {
	rawIn, err := os.Open(rawPath)
	if err != nil {
		return "", 0, "", 0, err
	}
	defer rawIn.Close()
	gzOut, err := os.Create(gzTmp)
	if err != nil {
		return "", 0, "", 0, err
	}
	gzHash := sha256.New()
	limited := &maxBytesWriter{w: io.MultiWriter(gzOut, gzHash), max: contracts.MaxGeoIPCompressedBytes}
	gw := gzip.NewWriter(limited)
	rawHash := sha256.New()
	rawSize, copyErr := io.Copy(io.MultiWriter(gw, rawHash), io.LimitReader(rawIn, spec.maxRawSize+1))
	gerr := gw.Close()
	cerr := gzOut.Close()
	if copyErr != nil {
		_ = os.Remove(gzTmp)
		return "", 0, "", 0, copyErr
	}
	if gerr != nil {
		_ = os.Remove(gzTmp)
		return "", 0, "", 0, gerr
	}
	if cerr != nil {
		_ = os.Remove(gzTmp)
		return "", 0, "", 0, cerr
	}
	if rawSize <= 0 || rawSize > spec.maxRawSize {
		_ = os.Remove(gzTmp)
		return "", 0, "", 0, errors.New("mmdb 解压后超过上限")
	}
	if limited.n <= 0 || limited.n > contracts.MaxGeoIPCompressedBytes {
		_ = os.Remove(gzTmp)
		return "", 0, "", 0, errors.New("gzip 文件超过上限")
	}
	return hex.EncodeToString(gzHash.Sum(nil)), limited.n, hex.EncodeToString(rawHash.Sum(nil)), rawSize, nil
}

// writeAssetNext 为下载与本地补建共用的写入入口：写 .meta.json.next 并原子移入 .gz.next（及可选 .mmdb.next）。
func writeAssetNext(spec assetFiles, rawTmp, rawNext, gzTmp, gzNext, metaNext string, gzHex string, gzSize int64, rawHex string, rawSize int64, builtAt, now time.Time) error {
	cleanup := func() {
		if rawTmp != "" {
			_ = os.Remove(rawTmp)
		}
		_ = os.Remove(gzTmp)
	}
	meta := contracts.GeoIPAssetMeta{
		Kind:      spec.kind,
		GZSHA256:  gzHex,
		GZSize:    gzSize,
		RawSHA256: rawHex,
		RawSize:   rawSize,
		BuiltAt:   builtAt,
		UpdatedAt: now.UTC(),
	}
	metaBytes, err := json.Marshal(meta)
	if err != nil {
		cleanup()
		return err
	}
	if err := os.WriteFile(metaNext, metaBytes, 0o644); err != nil {
		cleanup()
		return err
	}
	if rawTmp != "" {
		if err := os.Rename(rawTmp, rawNext); err != nil {
			cleanup()
			_ = os.Remove(metaNext)
			return err
		}
	}
	if err := os.Rename(gzTmp, gzNext); err != nil {
		if rawTmp != "" {
			_ = os.Remove(rawNext)
		}
		_ = os.Remove(gzTmp)
		_ = os.Remove(metaNext)
		return err
	}
	return nil
}

func renameSpecNext(dir string, spec assetFiles, withRaw bool) error {
	if withRaw {
		rawPath := filepath.Join(dir, spec.rawName)
		if err := os.Rename(rawPath+".next", rawPath); err != nil {
			return err
		}
	}
	gzPath := filepath.Join(dir, spec.gzName)
	if err := os.Rename(gzPath+".next", gzPath); err != nil {
		return err
	}
	metaPath := filepath.Join(dir, spec.metaName)
	return os.Rename(metaPath+".next", metaPath)
}

// rebuildManifestLocked 在本地 .mmdb 合法且未过期时补建缺失或校验不符的分发文件。
func (d *DB) rebuildManifestLocked(now time.Time, validateCity func(*maxminddb.Reader) error) (bool, error) {
	var need []assetFiles
	for _, spec := range geoAssetSpecs {
		if _, reason := loadAssetMeta(d.Dir, spec); reason != "" {
			need = append(need, spec)
		}
	}
	if len(need) == 0 {
		return false, nil
	}
	for _, spec := range need {
		gzNext := filepath.Join(d.Dir, spec.gzName+".next")
		metaNext := filepath.Join(d.Dir, spec.metaName+".next")
		defer os.Remove(gzNext)
		defer os.Remove(metaNext)
		defer os.Remove(gzNext + ".part")
	}
	for _, spec := range need {
		rawPath := filepath.Join(d.Dir, spec.rawName)
		fi, err := os.Stat(rawPath)
		if err != nil || !fi.Mode().IsRegular() || now.Sub(fi.ModTime()) >= maxAge {
			return false, errors.New("本地定位库缺失或已过期")
		}
		var validate func(*maxminddb.Reader) error
		if spec.kind == "city" {
			validate = validateCity
		}
		builtAt, err := validateMMDBFile(rawPath, spec, validate)
		if err != nil {
			return false, err
		}
		gzNext := filepath.Join(d.Dir, spec.gzName+".next")
		metaNext := filepath.Join(d.Dir, spec.metaName+".next")
		gzTmp := gzNext + ".part"
		gzHex, gzSize, rawHex, rawSize, err := compressMMDBToGZ(rawPath, gzTmp, spec)
		if err != nil {
			return false, err
		}
		if err := writeAssetNext(spec, "", "", gzTmp, gzNext, metaNext, gzHex, gzSize, rawHex, rawSize, builtAt, now); err != nil {
			return false, err
		}
	}
	// 先替换 asn 再替换 city，与下载替换顺序保持一致。
	for i := len(need) - 1; i >= 0; i-- {
		if err := renameSpecNext(d.Dir, need[i], false); err != nil {
			return false, err
		}
	}
	return true, nil
}
