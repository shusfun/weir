package center

// Adapted interaction from JS 参考实现 4952c16 github-proxy-handler.js (MIT).
// Only catalog-owned repository metadata is fetched; never client URLs or tokens.
// 发布信息经 ghrelease 读取；浏览器下载安装包时按 /api/v1/github-sources 的顺序取用直连与镜像。
import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/ghrelease"
	"github.com/shusfun/weir/internal/store/ent/user"
)

var releaseAPIPath = regexp.MustCompile(`^/(?:repos/[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+|repositories/[0-9]{1,20})/releases/latest$`)

func releaseRedirect(req *http.Request, via []*http.Request) error {
	u := req.URL
	if len(via) >= 3 || u.Scheme != "https" || u.Host != "api.github.com" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || !releaseAPIPath.MatchString(u.EscapedPath()) {
		return http.ErrUseLastResponse
	}
	return nil
}

type clientRelease struct {
	Status      string         `json:"status"`
	Source      string         `json:"source"`
	ObservedAt  string         `json:"observed_at"`
	Version     string         `json:"version,omitempty"`
	URL         string         `json:"url,omitempty"`
	PublishedAt string         `json:"published_at,omitempty"`
	Assets      []releaseAsset `json:"assets,omitempty"`
}

// 安装包元数据：浏览器据此测速并在下载后校验 SHA-256；中心不代取安装包。
type releaseAsset struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256,omitempty"`
	URL    string `json:"url"`
}

var sha256Hex = regexp.MustCompile(`^[0-9a-f]{64}$`)

// v2：加入安装包列表，避免沿用无 assets 的旧缓存。
func releaseCacheKey(repo string) string { return "weir:client-release:v2:" + digest(repo) }

// 只接受同一仓库正式发布的 github.com 下载地址；摘要仅在 GitHub 给出 sha256 时保留。
func releaseAssets(raw []ghrelease.Asset, repo string) []releaseAsset {
	var out []releaseAsset
	for _, a := range raw {
		if len(out) >= 80 {
			break
		}
		u, e := url.Parse(a.URL)
		if e != nil || u.Scheme != "https" || u.Host != "github.com" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || !strings.HasPrefix(u.EscapedPath(), "/"+repo+"/releases/download/") {
			continue
		}
		if !catalogText(a.Name, 200, true) || a.Size <= 0 || a.Size > 2<<30 {
			continue
		}
		sum := ""
		if d := strings.ToLower(a.Digest); strings.HasPrefix(d, "sha256:") && sha256Hex.MatchString(d[7:]) {
			sum = d[7:]
		}
		out = append(out, releaseAsset{Name: a.Name, Size: a.Size, SHA256: sum, URL: u.String()})
	}
	return out
}

// fetchClientRelease 经 ghrelease 读取仓库的最新正式发布。client 的 CheckRedirect 决定允许哪些跳转（见 releaseRedirect）。
func fetchClientRelease(ctx context.Context, client *http.Client, repo string, now time.Time) clientRelease {
	return projectClientRelease(ctx, ghrelease.Client{HTTP: client, MaxBody: 512 * 1024}, repo, now)
}

func projectClientRelease(ctx context.Context, gh ghrelease.Client, repo string, now time.Time) clientRelease {
	result := clientRelease{Status: "unknown", Source: "github-releases", ObservedAt: now.UTC().Format(time.RFC3339)}
	if !catalogRepo.MatchString(repo) {
		return result
	}
	rel, final, e := gh.Latest(ctx, repo)
	switch {
	case errors.Is(e, ghrelease.ErrNotFound):
		result.Status = "not_found"
		return result
	case errors.Is(e, ghrelease.ErrRateLimited):
		result.Status = "rate_limited"
		return result
	case e != nil:
		return result
	}
	if rel.Draft || rel.Prerelease || !catalogText(rel.Tag, 120, true) || rel.Published.IsZero() || rel.Published.After(now.Add(time.Minute)) {
		return result
	}
	u, e := url.Parse(rel.HTMLURL)
	if e != nil || u == nil {
		return result
	}
	// A canonical repository may differ after an official GitHub rename redirect.
	// Without that validated redirect, retain exact original repository ownership.
	canonicalRepo := repo
	if final != nil && final.String() != "https://api.github.com/repos/"+repo+"/releases/latest" {
		if final.Scheme != "https" || final.Host != "api.github.com" || final.User != nil || final.RawQuery != "" || final.Fragment != "" || !releaseAPIPath.MatchString(final.EscapedPath()) {
			return result
		}
		parts := strings.Split(u.EscapedPath(), "/")
		if len(parts) < 6 || !catalogRepo.MatchString(parts[1]+"/"+parts[2]) {
			return result
		}
		canonicalRepo = parts[1] + "/" + parts[2]
	}
	if u.Scheme != "https" || u.Host != "github.com" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || !strings.HasPrefix(u.EscapedPath(), "/"+canonicalRepo+"/releases/tag/") {
		return result
	}
	result.Status = "current"
	result.Version = rel.Tag
	result.URL = u.String()
	result.PublishedAt = rel.Published.UTC().Format(time.RFC3339)
	result.Assets = releaseAssets(rel.Assets, canonicalRepo)
	return result
}
func validCachedRelease(r clientRelease, now time.Time) bool {
	t, e := time.Parse(time.RFC3339, r.ObservedAt)
	return e == nil && !t.After(now.Add(time.Minute)) && now.Sub(t) < 24*time.Hour && r.Source == "github-releases" && catalogChoice(r.Status, "current", "unknown", "not_found", "rate_limited")
}
func (s *Server) getClientRelease(c *gin.Context) {
	d, e := s.readClientCatalog(c.Request.Context())
	if e != nil {
		failInternal(c, 503, "client_catalog_unavailable", e)
		return
	}
	var item *catalogClient
	for i := range d.Clients {
		v := &d.Clients[i]
		if v.ID == c.Param("id") && (v.Enabled || c.GetString("role") == string(user.RoleAdmin)) {
			item = v
			break
		}
	}
	if item == nil {
		failure(c, 404, "client_not_found")
		return
	}
	now := time.Now().UTC()
	if item.Repo == "" {
		c.JSON(200, clientRelease{Status: "not_configured", Source: "github-releases", ObservedAt: now.Format(time.RFC3339)})
		return
	}
	key := releaseCacheKey(item.Repo)
	ctx := c.Request.Context()
	// Cache failure does not trigger uncontrolled upstream requests.
	cached, found, e := s.Store.KV.Get(ctx, key)
	if e == nil && found {
		var result clientRelease
		if err := json.Unmarshal([]byte(cached), &result); err != nil { // json-err-tolerated: treat corrupt client release cache entry as cache miss and refetch
			slog.WarnContext(ctx, "decode cached client release failed", "repo", item.Repo, "err", sanitizeReasonError(err))
		} else if validCachedRelease(result, now) {
			c.JSON(200, result)
			return
		}
	}
	if e != nil {
		failInternal(c, 503, "client_release_unavailable", e)
		return
	}
	// Shared bounded lease prevents duplicate fetches across processes and users.
	locked, e := s.Store.KV.SetNX(ctx, key+":fetch", "1", 15*time.Second)
	if e != nil {
		failInternal(c, 503, "client_release_unavailable", e)
		return
	}
	if !locked {
		c.JSON(200, clientRelease{Status: "pending", Source: "github-releases", ObservedAt: now.Format(time.RFC3339)})
		return
	}
	// Keep the lease until TTL; no blind deletion can remove a later owner's lease.
	queryCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	result := projectClientRelease(queryCtx, s.weirGitHub(), item.Repo, now)
	ttl := 24 * time.Hour
	if result.Status != "current" {
		ttl = 5 * time.Minute
	}
	raw, err := json.Marshal(result)
	if err != nil {
		failInternal(c, 500, "encode_failed", err)
		return
	}
	if err := s.Store.KV.Set(ctx, key, string(raw), ttl); err != nil {
		failInternal(c, 503, "client_release_unavailable", err)
		return
	}
	c.JSON(200, result)
}
