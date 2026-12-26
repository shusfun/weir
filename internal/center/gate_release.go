package center

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/shusfun/weir/internal/buildinfo"
	"github.com/shusfun/weir/internal/fetch"
	"github.com/shusfun/weir/internal/ghrelease"
	"github.com/shusfun/weir/internal/releasefiles"
	"github.com/shusfun/weir/internal/selfupdate"
)

// weirRepo 是 Weir 程序的发布仓库；WEIR_GITHUB_REPO 只用于测试。
func weirRepo() string {
	if r := strings.TrimSpace(os.Getenv("WEIR_GITHUB_REPO")); r != "" {
		return r
	}
	return "shusfun/weir"
}

// weirGitHub 是读取 Weir 发布信息用的客户端（只访问 GitHub API；测试时用 Server.GitHub）。
// 下载用 downloadGitHub：按「GitHub 加速」的来源顺序。
func (s *Server) weirGitHub() ghrelease.Client {
	if s.GitHub != nil {
		return *s.GitHub
	}
	return ghrelease.Client{Query: s.queryReleases}
}

// releaseAssetName 是某版本某架构的发布包文件名。
func releaseAssetName(version, arch string) string {
	return fmt.Sprintf("weir-%s-linux-%s.tar.gz", version, arch)
}

var (
	errReleaseDownloading = errors.New("程序仍在下载，稍后重试")
)

func (s *Server) cachedGateProgram(arch string) (bin, sha string, size int64, ready bool, err error) {
	if arch != "amd64" && arch != "arm64" {
		return "", "", 0, false, errors.New("不支持的架构")
	}
	if runtime.GOOS == "linux" && runtime.GOARCH == arch {
		exe, sum, err := selfSHA256()
		if err != nil {
			return "", "", 0, false, err
		}
		st, err := os.Stat(exe)
		if err != nil {
			return "", "", 0, false, err
		}
		return exe, sum, st.Size(), true, nil
	}
	if !buildinfo.Release() {
		return "", "", 0, false, errors.New("开发构建只能提供与中心同架构的程序")
	}
	dir := filepath.Join(s.dataDir(), "releases", buildinfo.Version, arch)
	bin = filepath.Join(dir, "weir")
	if sumBytes, err := os.ReadFile(bin + ".sha256"); err == nil {
		want := strings.ToLower(strings.TrimSpace(string(sumBytes)))
		if validTraceHex(want, 64) {
			if got, err := fileSHA256(bin); err == nil && got == want {
				if st, err := os.Stat(bin); err == nil && st.Mode().IsRegular() {
					return bin, got, st.Size(), true, nil
				}
			}
		}
	}
	return bin, "", 0, false, nil
}

// ensurePreparedGateProgram 检查或异步准备给定架构与中心同版本的二进制程序，
// 未就绪时立即返回 errAssetPreparing（不阻塞 15s、不占分发槽）。
func (s *Server) ensurePreparedGateProgram(ctx context.Context, arch string) (string, string, int64, error) {
	bin, sum, size, ready, err := s.cachedGateProgram(arch)
	if err != nil {
		return "", "", 0, err
	}
	if ready {
		return bin, sum, size, nil
	}
	dir := filepath.Dir(bin)
	version := buildinfo.Version
	err = s.ensurePreparedAsset(ctx, "", bin, func(bgCtx context.Context, partPath string) error {
		return s.prepareReleaseBinary(bgCtx, version, arch, dir, partPath)
	})
	if err != nil {
		return "", "", 0, err
	}
	_, sum, size, ready, err = s.cachedGateProgram(arch)
	if err != nil {
		return "", "", 0, err
	}
	if !ready {
		return "", "", 0, errAssetPreparing
	}
	return bin, sum, size, nil
}

// gateProgram 返回给某架构 Gate 用的、与中心同版本的程序路径与摘要。
// 同架构直接用中心自己；异构未就绪时触发后台准备并立即返回 errReleaseDownloading。
func (s *Server) gateProgram(ctx context.Context, arch string) (string, string, error) {
	bin, sum, _, err := s.ensurePreparedGateProgram(ctx, arch)
	if errors.Is(err, errAssetPreparing) {
		return "", "", errReleaseDownloading
	}
	return bin, sum, err
}

// prepareReleaseBinary 下载并校验一个 Weir 发布包，写 install.sh、weir.sha256，并把 weir 写入 partPath。
func (s *Server) prepareReleaseBinary(ctx context.Context, version, arch, dir, partPath string) error {
	s.releaseFilesMu.Lock()
	defer s.releaseFilesMu.Unlock()
	s.pruneReleaseCache(ctx, nil)
	name := releaseAssetName(version, arch)
	archive := filepath.Join(s.dataDir(), "releases", ".downloads", name)
	if err := releasefiles.DownloadDir(filepath.Dir(archive), name); err != nil {
		return err
	}
	if err := s.fetchWeirPackage(ctx, JobRun{}, version, arch, archive); err != nil {
		return err
	}
	data, err := os.ReadFile(archive)
	if err != nil {
		return err
	}
	files, err := verifiedPackage(data)
	if err != nil {
		return err
	}
	root, err := releasefiles.Ensure(dir, 0o755)
	if err != nil {
		return err
	}
	defer root.Close()
	if err = writeCachedFile(root, "install.sh", files["install.sh"], 0o755); err != nil {
		return err
	}
	sum := sha256.Sum256(files["weir"])
	if err = writeCachedFile(root, "weir.sha256", []byte(hex.EncodeToString(sum[:])), 0o644); err != nil {
		return err
	}
	if err = os.WriteFile(partPath, files["weir"], 0o755); err != nil {
		return err
	}
	if err = os.Remove(archive); err != nil {
		log.Printf("WARN release download cleanup: %v", err)
	}
	s.pruneReleaseCache(ctx, nil)
	return nil
}

func writeCachedFile(root *os.Root, name string, data []byte, mode os.FileMode) error {
	if err := root.Remove(name + ".new"); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	f, err := root.OpenFile(name+".new", os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	err = errors.Join(err, f.Close())
	if err != nil {
		return err
	}
	return root.Rename(name+".new", name)
}

func (s *Server) pruneReleaseCache(ctx context.Context, run *JobRun) {
	keep := map[string]bool{buildinfo.Version: true}
	if previous := selfupdate.Previous(); previous != "" {
		keep[previous] = true
	}
	dir := filepath.Join(s.dataDir(), "releases")
	stats, err := releasefiles.PruneVersionDirs(dir, keep, nil)
	archives := map[string]bool{}
	for version := range keep {
		for _, arch := range []string{"amd64", "arm64"} {
			name := releaseAssetName(version, arch)
			archives[name], archives[name+".part"] = true, true
		}
	}
	downloads, downloadErr := releasefiles.Prune(filepath.Join(dir, ".downloads"), archives, func(name string) bool {
		return strings.HasPrefix(name, "weir-") && (strings.HasSuffix(name, ".tar.gz") || strings.HasSuffix(name, ".tar.gz.part"))
	}, nil)
	stats.Removed += downloads.Removed
	stats.Bytes += downloads.Bytes
	err = errors.Join(err, downloadErr)
	trace := ""
	if t, ok := ctx.Value(httpTraceKey{}).(httpTrace); ok {
		trace = t.ID
	}
	if trace == "" && run != nil && run.e != nil {
		run.m.mu.Lock()
		trace = run.e.job.Trace
		run.m.mu.Unlock()
	}
	if trace == "" {
		trace = requestID()
	}
	message := fmt.Sprintf("release cache cleanup trace=%s version=%s %s", trace, buildinfo.Version, stats)
	if err != nil {
		message = fmt.Sprintf("WARN %s error=%q", message, err)
	}
	log.Print(message)
	if run != nil {
		run.Log(message)
	}
}

// fetchWeirPackage 按「GitHub 加速」的来源顺序（含经 VPS 中转）下载 Weir 某版本某架构的发布包到 dest，
// 按 GitHub 的官方摘要校验。Gate 安装包（其他架构）与中心自更新的预下载共用。
func (s *Server) fetchWeirPackage(ctx context.Context, run JobRun, version, arch, dest string) error {
	gh, sources, err := s.downloadGitHub(ctx)
	if err != nil {
		return err
	}
	run.Stage("读取 GitHub 发布 v" + version)
	rel, err := gh.Tag(ctx, weirRepo(), "v"+version)
	if err != nil {
		return err
	}
	name := releaseAssetName(version, arch)
	asset, ok := rel.Asset(name)
	if !ok {
		return fmt.Errorf("v%s 没有 %s 的发布包", version, arch)
	}
	want := asset.SHA256()
	if want == "" {
		return fmt.Errorf("v%s 的发布包没有官方摘要，拒绝下载", version)
	}
	urls, err := gh.URLs(asset.URL)
	if err != nil {
		return err
	}
	const max = 256 << 20
	relay := s.relaySources(gh, sources, asset.URL, want, asset.Size, max)
	req := fetch.Request{URLs: urls, Sources: relay, Dest: dest, SHA256: want, MaxSize: max, HTTP: s.githubClientHTTP()}
	if run.m != nil {
		return run.Download(ctx, req)
	}
	client, err := s.pacedHTTPClient(ctx, s.githubClientHTTP())
	if err != nil {
		return err
	}
	defer client.CloseIdleConnections()
	req.HTTP = client
	return fetch.Download(ctx, req)
}

// verifiedPackage 见 ghrelease.VerifiedPackage。
func verifiedPackage(data []byte) (map[string][]byte, error) { return ghrelease.VerifiedPackage(data) }

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
