package kernels

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/shusfun/weir/internal/fetch"
)

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		sign int
	}{{"26.3.27", "26.10.17", -1}, {"v1.14.3", "1.14.3", 0}, {"1.14.3-weir.1", "1.14.3", 0}, {"1.12.0", "1.9.9", 1}}
	for _, c := range cases {
		got, err := CompareVersionsStrict(c.a, c.b)
		if err != nil {
			t.Fatalf("CompareVersionsStrict(%s,%s) unexpected error: %v", c.a, c.b, err)
		}
		if got < 0 && c.sign >= 0 || got > 0 && c.sign <= 0 || got == 0 && c.sign != 0 {
			t.Fatalf("Compare(%s,%s) = %d", c.a, c.b, got)
		}
	}
}

func TestDriverSelectionOverrideAndDisable(t *testing.T) {
	d := Drivers{}
	pick := func(kernel, version string) string {
		drv, _, err := d.Select(kernel, version)
		if err != nil {
			return "error: " + err.Error()
		}
		return drv.Name
	}
	for version, want := range map[string]string{"25.1.30": "xray-1.8", "26.3.27": "xray-26.3", "26.10.17": "xray-26.10", "26.12.22": "xray-26.12", "27.0.0": "xray-26.12"} {
		if got := pick("xray", version); got != want {
			t.Fatalf("xray %s → %s, want %s", version, got, want)
		}
	}
	if got := pick("sing-box", "1.10.0"); !strings.HasPrefix(got, "error") {
		t.Fatalf("version below every driver accepted: %s", got)
	}
	// 继承：xray-26.10 只写了版本区间与 compat，模板与方案都来自 xray-1.8。
	drv, full, err := d.Resolve("xray-26.10")
	if err != nil || len(drv.Presets) == 0 || drv.Templates["root"] == nil || len(drv.Strip) != 1 || !strings.Contains(full, "MLKEM") {
		t.Fatalf("resolve xray-26.10: %v presets=%d strip=%v", err, len(drv.Presets), drv.Strip)
	}
	if why := drv.Incompatible("sing-box", "1.14.3", "vless", "reality"); why == "" {
		t.Fatal("compat must flag sing-box 1.14.3 with REALITY")
	}
	// 停用：这个版本区间没有驱动了（如实报错，不换成区间不覆盖它的驱动）；被继承的驱动停用后照样能被继承。
	d.Saved = map[string]Saved{"xray-26.10": {Name: "xray-26.10", Disabled: true}}
	if got := pick("xray", "26.10.17"); !strings.HasPrefix(got, "error") {
		t.Fatalf("disabled driver still selected: %s", got)
	}
	d.Saved = map[string]Saved{"xray-26.3": {Name: "xray-26.3", Disabled: true}}
	if got := pick("xray", "26.10.17"); got != "xray-26.10" {
		t.Fatalf("child of a disabled driver must still resolve: %s", got)
	}
	// 自定义驱动覆盖内置：改了父驱动的模板，子驱动跟着变。
	base := Builtin()["xray-1.8"]
	d.Saved = map[string]Saved{"xray-1.8": {Name: "xray-1.8", Text: strings.Replace(base, "loglevel: warning", "loglevel: error", 1)}}
	if _, full, _ := d.Resolve("xray-26.3"); !strings.Contains(full, "loglevel: error") {
		t.Fatal("child must inherit the modified parent")
	}
	// 坏掉的同内核驱动：报错，不悄悄换成别的。
	d.Saved = map[string]Saved{"xray-26.3": {Name: "xray-26.3", Text: "kernel: xray\nname: xray-26.3\nmin_version: 26.3.27\nunknown: 1\n"}}
	if got := pick("xray", "26.3.27"); !strings.HasPrefix(got, "error") {
		t.Fatalf("broken driver must surface: %s", got)
	}
	list := (Drivers{}).List()
	if len(list) < 4 {
		t.Fatalf("list = %d", len(list))
	}
	for _, e := range list {
		if e.Error != "" || e.Source != "builtin" {
			t.Fatalf("builtin %s: %+v", e.Name, e)
		}
	}
}

func TestCacheRejectsTamperAndBadNames(t *testing.T) {
	c := Cache{Dir: t.TempDir()}
	sum, err := c.Put("xray", "26.3.27", "amd64", []byte("binary"))
	if err != nil {
		t.Fatal(err)
	}
	path, got, err := c.Get("xray", "26.3.27", "amd64")
	if err != nil || got != sum {
		t.Fatalf("get = %s %v", got, err)
	}
	if err = os.WriteFile(path, []byte("tampered"), 0755); err != nil {
		t.Fatal(err)
	}
	if _, _, err = c.Get("xray", "26.3.27", "amd64"); err == nil {
		t.Fatal("tampered binary returned")
	}
	for _, bad := range [][3]string{{"curl", "1", "amd64"}, {"xray", "../../etc", "amd64"}, {"xray", "1", "mips"}} {
		if _, err = c.Put(bad[0], bad[1], bad[2], []byte("x")); err == nil {
			t.Fatalf("%v accepted", bad)
		}
	}
}

func zipWith(name string, data []byte) []byte {
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	f, _ := w.Create(name)
	f.Write(data)
	w.Close()
	return buf.Bytes()
}

func tarGzWith(name string, data []byte) []byte {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	tw.WriteHeader(&tar.Header{Name: name, Mode: 0755, Size: int64(len(data)), Typeflag: tar.TypeReg})
	tw.Write(data)
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func gzWith(data []byte) []byte {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	gz.Write(data)
	gz.Close()
	return buf.Bytes()
}

func digestOf(b []byte) string { s := sha256.Sum256(b); return "sha256:" + hex.EncodeToString(s[:]) }

// fakeGitHub 同时扮演 API 与下载主机；tamper 为真时下载内容与 API 摘要不一致。
func fakeGitHub(t *testing.T, tamper bool) (*httptest.Server, *Fetcher) {
	t.Helper()
	xrayBin := append(artifactELF(62), []byte("xray-bin")...)
	sbBin := append(artifactELF(62), []byte("sb-bin")...)
	mihomoBin := append(artifactELF(62), []byte("mihomo-bin")...)
	assets := map[string][]byte{
		"/XTLS/Xray-core/releases/download/v26.3.27/Xray-linux-64.zip":                        zipWith("xray", xrayBin),
		"/shusfun/weir/releases/download/sing-box-v1.14.3/sing-box-1.14.3-linux-amd64.tar.gz": tarGzWith("sing-box-1.14.3-linux-amd64/sing-box", sbBin),
		"/MetaCubeX/mihomo/releases/download/v1.19.33/mihomo-linux-amd64-v1.19.33.gz":         gzWith(mihomoBin),
	}
	var srv *httptest.Server
	srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		base := srv.URL
		releases := map[string][]map[string]any{
			"/repos/XTLS/Xray-core/releases":   {{"tag_name": "v26.3.27", "assets": []map[string]any{{"name": "Xray-linux-64.zip", "browser_download_url": base + "/XTLS/Xray-core/releases/download/v26.3.27/Xray-linux-64.zip", "digest": digestOf(assets["/XTLS/Xray-core/releases/download/v26.3.27/Xray-linux-64.zip"])}}}, {"tag_name": "v27.0.0-pre", "prerelease": true}},
			"/repos/shusfun/weir/releases":     {{"tag_name": "v0.1.10"}, {"tag_name": "sing-box-v1.14.3", "assets": []map[string]any{{"name": "sing-box-1.14.3-linux-amd64.tar.gz", "browser_download_url": base + "/shusfun/weir/releases/download/sing-box-v1.14.3/sing-box-1.14.3-linux-amd64.tar.gz", "digest": digestOf(assets["/shusfun/weir/releases/download/sing-box-v1.14.3/sing-box-1.14.3-linux-amd64.tar.gz"])}}}},
			"/repos/MetaCubeX/mihomo/releases": {{"tag_name": "v1.19.33", "assets": []map[string]any{{"name": "mihomo-linux-amd64-v1.19.33.gz", "browser_download_url": base + "/MetaCubeX/mihomo/releases/download/v1.19.33/mihomo-linux-amd64-v1.19.33.gz", "digest": digestOf(assets["/MetaCubeX/mihomo/releases/download/v1.19.33/mihomo-linux-amd64-v1.19.33.gz"])}}}},
		}
		if list, ok := releases[r.URL.Path]; ok {
			json.NewEncoder(w).Encode(list)
			return
		}
		if data, ok := assets[r.URL.Path]; ok {
			if tamper {
				data = append([]byte("x"), data...)
			}
			w.Write(data)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	return srv, &Fetcher{HTTP: srv.Client(), API: srv.URL, DownloadHost: u.Host, Cache: Cache{Dir: t.TempDir()}}
}

func TestFetchAllKernelsAndListReleases(t *testing.T) {
	_, f := fakeGitHub(t, false)
	ctx := context.Background()
	for kernel, version := range map[string]string{"xray": "26.3.27", "sing-box": "1.14.3", "mihomo": "1.19.33"} {
		if _, err := f.Fetch(ctx, kernel, version, "amd64"); err != nil {
			t.Fatalf("%s: %v", kernel, err)
		}
		path, _, err := f.Cache.Get(kernel, version, "amd64")
		if err != nil {
			t.Fatal(err)
		}
		if b, _ := os.ReadFile(path); !strings.HasSuffix(string(b), "-bin") {
			t.Fatalf("%s extracted %q", kernel, b)
		}
	}
	rels, err := f.Releases(ctx, "xray")
	if err != nil || len(rels) != 1 || rels[0].Version != "26.3.27" {
		t.Fatalf("xray releases (pre-release must be skipped) = %+v %v", rels, err)
	}
	if rels, _ = f.Releases(ctx, "sing-box"); len(rels) != 1 || rels[0].Version != "1.14.3" {
		t.Fatalf("sing-box releases must only use sing-box-v tags: %+v", rels)
	}
}

func TestFetchRejectsDigestMismatch(t *testing.T) {
	_, f := fakeGitHub(t, true)
	if _, err := f.Fetch(context.Background(), "xray", "26.3.27", "amd64"); !errors.Is(err, fetch.ErrDigest) {
		t.Fatalf("err = %v", err)
	}
	if _, _, err := f.Cache.Get("xray", "26.3.27", "amd64"); err == nil {
		t.Fatal("tampered download cached")
	}
}

func TestDriverBuiltinIsolationAndNewDriversCache(t *testing.T) {
	b1 := Builtin()
	base, ok := b1["xray-1.8"]
	if !ok || base == "" {
		t.Fatal("missing xray-1.8 builtin")
	}
	// 修改 Builtin() 返回值不得污染后续调用与内置解析缓存。
	b1["xray-1.8"] = "broken"
	delete(b1, "xray-26.3")

	b2 := Builtin()
	if b2["xray-1.8"] != base || b2["xray-26.3"] == "" {
		t.Fatal("mutating Builtin() output affected subsequent calls")
	}

	// 新建带父驱动文本覆盖的 NewDrivers：子驱动应继承覆盖后的文本，未覆盖实例保持原内置文本。
	saved := map[string]Saved{
		"xray-1.8": {Name: "xray-1.8", Text: strings.Replace(base, "loglevel: warning", "loglevel: error", 1)},
	}
	overridden := NewDrivers(saved)
	// 调用后立即改传入的 saved，不应影响 overridden 实例内的隔离快照与缓存。
	saved["xray-1.8"] = Saved{Name: "xray-1.8", Text: "broken"}

	if _, full, err := overridden.Resolve("xray-26.3"); err != nil || !strings.Contains(full, "loglevel: error") {
		t.Fatalf("overridden NewDrivers child resolve: err=%v", err)
	}
	plain := NewDrivers(nil)
	if _, full, err := plain.Resolve("xray-26.3"); err != nil || !strings.Contains(full, "loglevel: warning") {
		t.Fatalf("plain NewDrivers leaked override: err=%v", err)
	}

	// Disabled + Text=="" 仍跳过选用但允许子驱动继承。
	withDisabled := NewDrivers(map[string]Saved{
		"xray-26.3": {Name: "xray-26.3", Disabled: true},
	})
	if drv, _, err := withDisabled.Select("xray", "26.3.27"); err == nil || !strings.Contains(err.Error(), "没有适用于") {
		t.Fatalf("disabled driver should not be selected: drv=%+v err=%v", drv, err)
	}
	if drv, _, err := withDisabled.Select("xray", "26.10.17"); err != nil || drv.Name != "xray-26.10" {
		t.Fatalf("child of disabled builtin should still select: drv=%+v err=%v", drv, err)
	}
	if drv, ok := withDisabled.Newest("xray"); !ok || drv.Name != "xray-26.12" {
		t.Fatalf("Newest should skip disabled and keep xray-26.12: ok=%v drv=%+v", ok, drv)
	}

	// 并发调用 NewDrivers 与 plain Resolve / Select 不得触发数据竞争；同时验证返回 Driver 已深拷贝隔离，且原地改 d.Saved 不会命中陈旧缓存。
	drv1, _, err := plain.Resolve("xray-26.3")
	if err != nil || len(drv1.Protocols) == 0 || len(drv1.Presets) == 0 {
		t.Fatalf("resolve xray-26.3 for clone check: %v", err)
	}
	origProto := drv1.Protocols[0]
	drv1.Protocols[0] = "tampered-proto"
	if root, ok := drv1.Templates["root"].(map[string]any); ok {
		root["tampered"] = true
	}
	drv1.Presets[0].Settings["tampered"] = "yes"
	for i := range drv1.Presets {
		if len(drv1.Presets[i].Fields) > 0 {
			drv1.Presets[i].Fields[0].Label = "tampered-label"
			break
		}
	}

	drv2, _, err := plain.Resolve("xray-26.3")
	if err != nil {
		t.Fatalf("re-resolve xray-26.3: %v", err)
	}
	if drv2.Protocols[0] != origProto {
		t.Fatalf("mutating returned Protocols polluted cache: got=%s want=%s", drv2.Protocols[0], origProto)
	}
	if root, ok := drv2.Templates["root"].(map[string]any); ok && root["tampered"] != nil {
		t.Fatalf("mutating returned Templates polluted cache: %+v", root["tampered"])
	}
	if drv2.Presets[0].Settings["tampered"] != nil {
		t.Fatal("mutating returned Presets.Settings polluted cache")
	}
	for _, p := range drv2.Presets {
		for _, f := range p.Fields {
			if f.Label == "tampered-label" {
				t.Fatal("mutating returned Presets.Fields polluted cache")
			}
		}
	}

	// 验证在 NewDrivers 实例上原地修改 Saved 后缓存自动失效并反映最新内容。
	overridden.Saved["xray-1.8"] = Saved{Name: "xray-1.8", Text: strings.Replace(base, "loglevel: warning", "loglevel: debug", 1)}
	if _, full, err := overridden.Resolve("xray-26.3"); err != nil || !strings.Contains(full, "loglevel: debug") {
		t.Fatalf("in-place mutation of Drivers.Saved served stale cache: err=%v", err)
	}

	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 10 {
				if drv, _, err := plain.Select("sing-box", "1.14.4"); err != nil || drv.Kernel != "sing-box" {
					t.Errorf("concurrent plain Select: %v", err)
				}
				if _, full, err := overridden.Resolve("xray-26.10"); err != nil || !strings.Contains(full, "loglevel: debug") {
					t.Errorf("concurrent overridden Resolve: %v", err)
				}
			}
		}()
	}
	wg.Wait()
}
