package kernels

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/shusfun/weir/internal/fetch"
	"github.com/shusfun/weir/internal/ghrelease"
	"github.com/shusfun/weir/internal/netbudget"
)

const (
	maxDownload      = 200 << 20
	releaseListLimit = 20
)

// source 描述一个内核在 GitHub 上的发布方式。
// perPage / maxPages 按各仓库单条 release 的 JSON 体积限制单页大小，避免触发 Gate 的响应体上限。
type source struct {
	repo      string
	tagPrefix string
	perPage   int
	maxPages  int
	asset     func(version, arch string) string
	extract   func(archive []byte, version, arch string) ([]byte, error)
}

func xrayAsset(_, arch string) string {
	if arch == "arm64" {
		return "Xray-linux-arm64-v8a.zip"
	}
	return "Xray-linux-64.zip"
}

var sources = map[string]source{
	"xray": {repo: "XTLS/Xray-core", tagPrefix: "v", perPage: 20, maxPages: 3, asset: xrayAsset, extract: func(a []byte, _, _ string) ([]byte, error) { return fromZip(a, "xray") }},
	// mihomo 单条 Release 附带大量平台/变体资产，per_page=50 极易超过 Gate 的 8 MiB 上限；按 10 条分页保持单页有界。
	"mihomo": {repo: "MetaCubeX/mihomo", tagPrefix: "v", perPage: 10, maxPages: 5, asset: func(v, arch string) string { return "mihomo-linux-" + arch + "-v" + v + ".gz" }, extract: func(a []byte, _, _ string) ([]byte, error) { return fromGzip(a) }},
	// sing-box 与 Weir 程序发布在同一仓库，单条体积较小，按 25 条分页最多查 2 页（共 50 条）筛选 sing-box-v 前缀。
	"sing-box": {repo: "shusfun/weir", tagPrefix: "sing-box-v", perPage: 25, maxPages: 2, asset: func(v, arch string) string { return "sing-box-" + v + "-linux-" + arch + ".tar.gz" }, extract: func(a []byte, v, arch string) ([]byte, error) {
		return fromTarGz(a, "sing-box-"+v+"-linux-"+arch+"/sing-box")
	}},
}

// Release 是上游的一个正式版本。Downloads 是各架构下载包的下载量；sing-box 的下载量与发布时间取上游
// SagerNet/sing-box 同一标签（本项目 CI 重新编译的时间与下载量没有参考价值）。
type Release struct {
	Version     string           `json:"version"`
	PublishedAt time.Time        `json:"published_at"`
	Notes       string           `json:"notes"`
	Downloads   map[string]int64 `json:"downloads,omitempty"`
}

// statsRepo 是取下载量的仓库：sing-box 由本项目 CI 编译，自己仓库的下载量没有参考价值。
var statsRepo = map[string]struct{ repo, asset string }{
	"sing-box": {"SagerNet/sing-box", "sing-box-%s-linux-%s.tar.gz"},
}

// Fetcher 访问 GitHub API 列版本、下载并校验内核。Sources 是「GitHub 加速」的来源顺序（为空时按 Mirrors：
// 直连在前，再经各加速前缀）；摘要始终取自 GitHub API，镜像返回的内容与摘要不一致即丢弃。
// 下载经 internal/fetch：可续传、可取消、低速换源。
type Fetcher struct {
	Query        ghrelease.QueryFunc
	HTTP         *http.Client
	API          string // 默认 https://api.github.com
	DownloadHost string // 默认 github.com；只接受该主机的 https 下载地址
	Mirrors      []string
	Sources      []ghrelease.Source
	// Relay 把 Sources 里的 gate 来源（经某台 VPS 中转）变成下载来源，排在 HTTP 地址之后；为空时不走中转。
	// 参数是 GitHub 原地址、官方摘要、GitHub 给出的大小与上限。
	Relay func(raw, sha256 string, size, maxSize int64) []fetch.Source
	Cache Cache
	Pacer *netbudget.Pacer
	// Progress / Step / Log 接收下载进度、当前阶段与日志（可为空）。
	Progress func(fetch.Progress)
	Step     func(string)
	Log      func(string)
}

type pacerContextKey struct{}

// WithPacer 将共享带宽 Pacer 绑定到 context，供内核下载共享。
func WithPacer(ctx context.Context, p *netbudget.Pacer) context.Context {
	if p == nil || ctx == nil {
		return ctx
	}
	return context.WithValue(ctx, pacerContextKey{}, p)
}

// PacerFromContext 读取绑定到 context 的共享带宽 Pacer。
func PacerFromContext(ctx context.Context) *netbudget.Pacer {
	if ctx == nil {
		return nil
	}
	p, _ := ctx.Value(pacerContextKey{}).(*netbudget.Pacer)
	return p
}

func (f Fetcher) downloadHTTPClient(ctx context.Context) *http.Client {
	base := f.HTTP
	if base == nil {
		base = &http.Client{}
	}
	p := f.Pacer
	if p == nil {
		p = PacerFromContext(ctx)
	}
	if p != nil {
		return p.Client(base)
	}
	return base
}

func (f Fetcher) step(s string) {
	if f.Step != nil {
		f.Step(s)
	}
}

func (f Fetcher) gh() ghrelease.Client {
	return ghrelease.Client{Query: f.Query, HTTP: f.HTTP, API: f.API, Host: f.DownloadHost, Mirrors: f.Mirrors, Sources: f.Sources}
}

func (f Fetcher) listReleases(ctx context.Context, repo string, perPage, maxPages, want int, keep func(ghrelease.Release) bool) ([]ghrelease.Release, error) {
	if perPage <= 0 {
		perPage = 10
	}
	if maxPages <= 0 {
		maxPages = 1
	}
	var out []ghrelease.Release
	for page := 1; page <= maxPages; page++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		batch, err := f.gh().ListPage(ctx, repo, perPage, page)
		if err != nil {
			return nil, err
		}
		for _, r := range batch {
			if keep != nil && !keep(r) {
				continue
			}
			out = append(out, r)
			if want > 0 && len(out) >= want {
				return out, nil
			}
		}
		if len(batch) < perPage {
			break
		}
	}
	return out, nil
}

func (f Fetcher) releases(ctx context.Context, kernel string) ([]ghrelease.Release, error) {
	src, ok := sources[kernel]
	if !ok {
		return nil, fmt.Errorf("unknown kernel %q", kernel)
	}
	return f.listReleases(ctx, src.repo, src.perPage, src.maxPages, releaseListLimit, func(r ghrelease.Release) bool {
		// sing-box 与 Weir 程序发布在同一仓库，只认 sing-box-v 前缀；其余仓库只认正式版。
		return !r.Draft && strings.HasPrefix(r.Tag, src.tagPrefix) && !(src.tagPrefix == "v" && r.Prerelease)
	})
}

// Releases 列出上游正式版本（新到旧，最多 20 个），附各架构下载量。
func (f Fetcher) Releases(ctx context.Context, kernel string) ([]Release, error) {
	rs, err := f.releases(ctx, kernel)
	if err != nil {
		return nil, err
	}
	src := sources[kernel]
	var stats map[string]ghrelease.Release
	if sr, ok := statsRepo[kernel]; ok && len(rs) > 0 {
		stats = map[string]ghrelease.Release{}
		needed := make(map[string]bool, len(rs))
		for _, r := range rs {
			needed[strings.TrimPrefix(r.Tag, src.tagPrefix)] = true
		}
		for page := 1; page <= 3 && len(needed) > 0; page++ {
			list, err := f.gh().ListPage(ctx, sr.repo, 20, page)
			if err != nil {
				break
			}
			for _, r := range list {
				v := strings.TrimPrefix(r.Tag, "v")
				stats[v] = r
				delete(needed, v)
			}
			if len(list) < 20 {
				break
			}
		}
	}
	out := make([]Release, 0, len(rs))
	for _, r := range rs {
		v := strings.TrimPrefix(r.Tag, src.tagPrefix)
		rel := Release{Version: v, PublishedAt: r.Published, Notes: r.Body, Downloads: map[string]int64{}}
		if s, ok := stats[v]; ok && !s.Published.IsZero() {
			rel.PublishedAt = s.Published
		}
		for _, arch := range []string{"amd64", "arm64"} {
			if stats != nil {
				if s, ok := stats[v]; ok {
					if a, ok := s.Asset(fmt.Sprintf(statsRepo[kernel].asset, v, arch)); ok {
						rel.Downloads[arch] = a.Downloads
					}
				}
				continue
			}
			if a, ok := r.Asset(src.asset(v, arch)); ok {
				rel.Downloads[arch] = a.Downloads
			}
		}
		out = append(out, rel)
	}
	return out, nil
}

// Fetch 下载指定版本、按 GitHub 摘要校验、解出程序并存入缓存，返回程序摘要。
// 下载到一半的文件放在缓存目录的 .downloads 下，再次调用时续传。
func (f Fetcher) Fetch(ctx context.Context, kernel, version, arch string) (string, error) {
	src, ok := sources[kernel]
	if !ok {
		return "", fmt.Errorf("unknown kernel %q", kernel)
	}
	if !validVersion(version) || !safeArch.MatchString(arch) {
		return "", fmt.Errorf("invalid kernel reference %s %s %s", kernel, version, arch)
	}
	f.step("读取发布信息")
	rs, err := f.releases(ctx, kernel)
	if err != nil {
		return "", err
	}
	name := src.asset(version, arch)
	var asset *ghrelease.Asset
	for _, r := range rs {
		if r.Tag == src.tagPrefix+version {
			if a, ok := r.Asset(name); ok {
				asset = &a
			}
		}
	}
	if asset == nil {
		return "", fmt.Errorf("%s %s 没有 %s", kernel, version, name)
	}
	want := asset.SHA256()
	if want == "" {
		return "", fmt.Errorf("%s %s 的发布没有提供摘要，拒绝下载", kernel, version)
	}
	urls, err := f.gh().URLs(asset.URL)
	if err != nil {
		return "", err
	}
	var relay []fetch.Source
	if f.Relay != nil {
		relay = f.Relay(asset.URL, want, asset.Size, maxDownload)
	}
	dest := filepath.Join(f.Cache.Dir, ".downloads", name)
	return doSingleflightKernel(ctx, f.Cache.Dir, want, func(runCtx context.Context) (string, error) {
		if err := fetch.Download(runCtx, fetch.Request{URLs: urls, Sources: relay, Dest: dest, SHA256: want, MaxSize: maxDownload, HTTP: f.downloadHTTPClient(runCtx), OnProgress: f.Progress, OnStep: f.Step, Log: f.Log}); err != nil {
			return "", err
		}
		f.step("解压并写入缓存")
		archive, err := os.ReadFile(dest)
		if err != nil {
			return "", err
		}
		binary, err := src.extract(archive, version, arch)
		if err != nil {
			return "", err
		}
		if err := ValidateLinuxBinary(binary, arch); err != nil {
			return "", err
		}
		sum, err := f.Cache.Put(kernel, version, arch, binary)
		if err == nil {
			_ = os.Remove(dest)
		}
		return sum, err
	})
}

func fromZip(archive []byte, name string) ([]byte, error) {
	r, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return nil, err
	}
	var member *zip.File
	for _, f := range r.File {
		if strings.TrimPrefix(f.Name, "./") == name {
			if member != nil || !f.Mode().IsRegular() || f.UncompressedSize64 > maxDownload {
				return nil, errors.New("invalid kernel archive member")
			}
			member = f
		}
	}
	if f := member; f != nil {
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		defer rc.Close()
		return readKernelMember(rc)
	}
	return nil, fmt.Errorf("%s not found in archive", name)
}

func fromGzip(archive []byte) ([]byte, error) {
	r, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return readKernelMember(r)
}

func fromTarGz(archive []byte, member string) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, err
	}
	defer gz.Close()
	limited := &io.LimitedReader{R: gz, N: maxDownload + 1}
	tr := tar.NewReader(limited)
	var binary []byte
	for {
		h, err := tr.Next()
		if err == io.EOF {
			if _, err := io.Copy(io.Discard, limited); err != nil {
				return nil, err
			}
			if limited.N == 0 {
				return nil, errors.New("kernel archive expansion exceeds limit")
			}
			if binary != nil {
				return binary, nil
			}
			return nil, fmt.Errorf("%s not found in archive", member)
		}
		if err != nil {
			return nil, err
		}
		if strings.TrimPrefix(h.Name, "./") == member {
			if binary != nil || h.Typeflag != tar.TypeReg || h.Size < 1 || h.Size > maxDownload {
				return nil, errors.New("invalid kernel archive member")
			}
			binary, err = readKernelMember(tr)
			if err != nil {
				return nil, err
			}
		}
	}
}

func readKernelMember(r io.Reader) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(r, maxDownload+1))
	if err != nil {
		return nil, err
	}
	if len(body) == 0 || len(body) > maxDownload {
		return nil, errors.New("kernel member size out of bounds")
	}
	return body, nil
}
