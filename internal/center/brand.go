package center

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/shusfun/weir/internal/store/ent/setting"
	"github.com/shusfun/weir/packages/contracts"
)

const (
	siteBrandKey     = "site-brand"
	defaultBrandName = "Weir"
)

type siteBrand struct {
	Name        string `json:"name"`
	SupportURL  string `json:"support_url"`
	HasLogo     bool   `json:"has_logo"`
	LogoVersion string `json:"logo_version"`
}

func (s *Server) readBrand(ctx context.Context) (siteBrand, error) {
	b := siteBrand{Name: defaultBrandName}
	if s.Store == nil || !s.Config.Installed {
		return b, nil
	}
	rows, err := s.Store.Ent.Setting.Query().Where(setting.KeyIn(siteBrandKey, logoKey)).All(ctx)
	for _, row := range rows {
		switch row.Key {
		case siteBrandKey:
			b.Name = firstNonEmpty(nodeSetting(row.Value, "name"), b.Name)
			b.SupportURL = nodeSetting(row.Value, "support_url")
		case logoKey:
			_, data, ok := strings.Cut(nodeSetting(row.Value, "data"), ",")
			if raw, decodeErr := base64.StdEncoding.Strict().DecodeString(data); ok && decodeErr == nil && len(raw) > 0 {
				b.HasLogo = true
				b.LogoVersion = fmt.Sprintf("%x", sha256.Sum256(raw))
			}
		}
	}
	return b, err
}

func (s *Server) brandName(ctx context.Context) string {
	b, err := s.readBrand(ctx)
	if err != nil {
		return defaultBrandName
	}
	return firstNonEmpty(b.Name, defaultBrandName)
}

func (s *Server) getBrand(c *gin.Context) {
	b, err := s.readBrand(c.Request.Context())
	if err != nil {
		failInternal(c, 503, "settings_unavailable", err)
		return
	}
	c.Header("Cache-Control", "no-cache")
	c.JSON(200, b)
}

func (s *Server) putBrand(c *gin.Context) {
	var req struct {
		Name       string `json:"name"`
		SupportURL string `json:"support_url"`
	}
	if !bindAdminSettings(c, &req) {
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || utf8.RuneCountInString(name) > 60 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		failure(c, 422, "invalid_brand_name")
		return
	}
	support := strings.TrimSpace(req.SupportURL)
	if support != "" {
		u, err := url.Parse(support)
		if err != nil || len(support) > 2048 || u.Hostname() == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") {
			failure(c, 422, "invalid_support_url")
			return
		}
	}
	value := map[string]any{"name": name, "support_url": support}
	if err := s.Store.Ent.Setting.Create().SetKey(siteBrandKey).SetValue(value).OnConflictColumns(setting.FieldKey).UpdateNewValues().Exec(c.Request.Context()); err != nil {
		failInternal(c, 503, "settings_save_failed", err)
		return
	}
	s.audit(c, "settings.brand", siteBrandKey, "ok")
	s.getBrand(c)
}

func bindAdminSettings(c *gin.Context, out any) bool {
	const limit = 32 << 10
	raw, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, limit))
	if err != nil || contracts.DecodeStrict(raw, out, limit) != nil {
		failure(c, 400, "invalid_request")
		return false
	}
	return true
}

type subscriptionBrand struct {
	BrandName   string `json:"brand_name"`
	ImportName  string `json:"import_name"`
	SupportURL  string `json:"support_url"`
	LogoVersion string `json:"logo_version"`
}

func (b siteBrand) forSubscription(name string) subscriptionBrand {
	label := b.Name
	if name = strings.TrimSpace(name); name != "" {
		label += " · " + name
	}
	return subscriptionBrand{b.Name, label, b.SupportURL, b.LogoVersion}
}

func (b subscriptionBrand) headers(c *gin.Context, page string) {
	c.Header("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": b.ImportName}))
	c.Header("Profile-Title", "base64:"+base64.StdEncoding.EncodeToString([]byte(b.ImportName)))
	c.Header("Profile-Web-Page-Url", page)
	if b.SupportURL != "" {
		c.Header("Support-Url", b.SupportURL)
	}
}

func (b subscriptionBrand) fields(out gin.H) gin.H {
	out["brand_name"], out["import_name"], out["support_url"], out["logo_version"] = b.BrandName, b.ImportName, b.SupportURL, b.LogoVersion
	return out
}
