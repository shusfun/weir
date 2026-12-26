package geoip

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// mmdbEncodeString / Map / Uint 编写最小合法 MaxMind DB 二进制段，避免测试依赖外部夹具或网络。
func mmdbControl(typeNum int, length int, buf *bytes.Buffer) {
	if typeNum < 8 {
		if length < 29 {
			buf.WriteByte(byte((typeNum << 5) | length))
			return
		}
		if length < 285 {
			buf.WriteByte(byte((typeNum << 5) | 29))
			buf.WriteByte(byte(length - 29))
			return
		}
		buf.WriteByte(byte((typeNum << 5) | 30))
		l := uint16(length - 285)
		buf.WriteByte(byte(l >> 8))
		buf.WriteByte(byte(l))
		return
	}
	ext := typeNum - 7
	if length < 29 {
		buf.WriteByte(byte(length))
	} else {
		buf.WriteByte(29)
		buf.WriteByte(byte(length - 29))
	}
	buf.WriteByte(byte(ext))
}

func mmdbStr(buf *bytes.Buffer, s string) {
	mmdbControl(2, len(s), buf)
	buf.WriteString(s)
}

func mmdbUint16(buf *bytes.Buffer, v uint16) {
	if v == 0 {
		mmdbControl(5, 0, buf)
		return
	}
	if v <= 0xff {
		mmdbControl(5, 1, buf)
		buf.WriteByte(byte(v))
		return
	}
	mmdbControl(5, 2, buf)
	buf.WriteByte(byte(v >> 8))
	buf.WriteByte(byte(v))
}

func mmdbUint32(buf *bytes.Buffer, v uint32) {
	var raw [4]byte
	binary.BigEndian.PutUint32(raw[:], v)
	i := 0
	for i < 4 && raw[i] == 0 {
		i++
	}
	mmdbControl(6, 4-i, buf)
	buf.Write(raw[i:])
}

func mmdbUint64(buf *bytes.Buffer, v uint64) {
	var raw [8]byte
	binary.BigEndian.PutUint64(raw[:], v)
	i := 0
	for i < 8 && raw[i] == 0 {
		i++
	}
	mmdbControl(9, 8-i, buf)
	buf.Write(raw[i:])
}

func buildMinimalMMDB(dbType string, recordPayload []byte) []byte {
	// node_count=1, record_size=24 -> 1 node = 6 bytes, 两个记录均指向 dataOffset 0（即 node_count+16）。
	var out bytes.Buffer
	var node [6]byte
	// 左/右记录值为 node_count + 16 = 17，使所有 IPv4 均命中同一数据记录。
	node[0], node[1], node[2] = 0, 0, 17
	node[3], node[4], node[5] = 0, 0, 17
	out.Write(node[:])
	// 16 字节 data section separator
	out.Write(make([]byte, 16))
	// 数据段（至少包含 recordPayload）
	out.Write(recordPayload)
	// 元数据分隔标记
	out.WriteString("\xab\xcd\xefMaxMind.com")

	var meta bytes.Buffer
	mmdbControl(7, 8, &meta)
	mmdbStr(&meta, "binary_format_major_version")
	mmdbUint16(&meta, 2)
	mmdbStr(&meta, "binary_format_minor_version")
	mmdbUint16(&meta, 0)
	mmdbStr(&meta, "build_epoch")
	mmdbUint64(&meta, uint64(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC).Unix()))
	mmdbStr(&meta, "database_type")
	mmdbStr(&meta, dbType)
	mmdbStr(&meta, "description")
	mmdbControl(7, 1, &meta)
	mmdbStr(&meta, "en")
	mmdbStr(&meta, dbType)
	mmdbStr(&meta, "ip_version")
	mmdbUint16(&meta, 4)
	mmdbStr(&meta, "node_count")
	mmdbUint32(&meta, 1)
	mmdbStr(&meta, "record_size")
	mmdbUint16(&meta, 24)
	out.Write(meta.Bytes())
	return out.Bytes()
}

func buildTestCityRecord() []byte {
	var buf bytes.Buffer
	mmdbControl(7, 1, &buf)
	mmdbStr(&buf, "country")
	mmdbControl(7, 1, &buf)
	mmdbStr(&buf, "iso_code")
	mmdbStr(&buf, "CN")
	return buf.Bytes()
}

func buildTestASNRecord() []byte {
	var buf bytes.Buffer
	mmdbControl(7, 2, &buf)
	mmdbStr(&buf, "autonomous_system_number")
	mmdbUint32(&buf, 4134)
	mmdbStr(&buf, "autonomous_system_organization")
	mmdbStr(&buf, "Chinanet")
	return buf.Bytes()
}

func gzipBytes(t *testing.T, raw []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	if _, err := gw.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func sha256Hex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func TestGeoIPManifestAndCompressed(t *testing.T) {
	cityRaw := buildMinimalMMDB("DBIP-City-Lite", buildTestCityRecord())
	cityGZ := gzipBytes(t, cityRaw)
	asnRaw := buildMinimalMMDB("DBIP-ASN-Lite", buildTestASNRecord())
	asnGZ := gzipBytes(t, asnRaw)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "city-lite"):
			_, _ = w.Write(cityGZ)
		case strings.Contains(r.URL.Path, "asn-lite"):
			_, _ = w.Write(asnGZ)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	dir := t.TempDir()
	db := Open(dir)
	t.Cleanup(func() {
		db.mu.Lock()
		if db.city != nil {
			_ = db.city.Close()
		}
		if db.asn != nil {
			_ = db.asn.Close()
		}
		db.mu.Unlock()
	})
	db.BaseURL, db.HTTP = srv.URL, srv.Client()

	if m := db.Manifest(); m.Ready || len(m.Assets) != 0 {
		t.Fatalf("empty db manifest must not be ready: %+v", m)
	}
	now := time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)
	if err := db.Refresh(context.Background(), now); err != nil {
		t.Fatalf("refresh failed: %v", err)
	}
	m := db.Manifest()
	if !m.Ready || len(m.Assets) != 2 {
		t.Fatalf("manifest = %+v", m)
	}
	want := map[string]struct {
		raw, gz []byte
	}{
		"city": {raw: cityRaw, gz: cityGZ},
		"asn":  {raw: asnRaw, gz: asnGZ},
	}
	for _, a := range m.Assets {
		w := want[a.Kind]
		if a.GZSHA256 != sha256Hex(w.gz) || a.GZSize != int64(len(w.gz)) ||
			a.RawSHA256 != sha256Hex(w.raw) || a.RawSize != int64(len(w.raw)) {
			t.Fatalf("asset %s digest mismatch: %+v", a.Kind, a)
		}
		f, meta, err := db.OpenCompressed(a.Kind)
		if err != nil {
			t.Fatalf("OpenCompressed(%s): %v", a.Kind, err)
		}
		got, rerr := io.ReadAll(f)
		_ = f.Close()
		if rerr != nil || !bytes.Equal(got, w.gz) || meta.GZSHA256 != a.GZSHA256 {
			t.Fatalf("OpenCompressed(%s) content mismatch: err=%v len=%d", a.Kind, rerr, len(got))
		}
	}
	if _, _, err := db.OpenCompressed("../etc/passwd"); err == nil {
		t.Fatal("invalid kind must be rejected")
	}
	// 损坏 .mmdb.gz 文件后重新打开，Manifest 不应暴露损坏资产。
	if err := os.WriteFile(filepath.Join(dir, cityGZFile), []byte("corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	db2 := Open(dir)
	t.Cleanup(func() {
		db2.mu.Lock()
		if db2.city != nil {
			_ = db2.city.Close()
		}
		if db2.asn != nil {
			_ = db2.asn.Close()
		}
		db2.mu.Unlock()
	})
	m2 := db2.Manifest()
	if len(m2.Assets) != 1 || m2.Assets[0].Kind != "asn" {
		t.Fatalf("corrupted city gz must be excluded from manifest: %+v", m2)
	}
}
