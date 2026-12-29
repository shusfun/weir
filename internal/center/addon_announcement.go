package center

// Adapted interaction/data contract from the original JS AnnouncementSettings.vue.
// Plain text only; public distribution always requires explicit audience opt-in.
import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/internal/store/ent/setting"
)

const maxAnnouncementReadRevisions = 50

type globalAnnouncement struct {
	ContentFormat string `json:"content_format,omitempty"`
	Enabled       bool   `json:"enabled"`
	Authenticated bool   `json:"authenticated"`
	Public        bool   `json:"public"`
	Title         string `json:"title"`
	Content       string `json:"content"`
	Type          string `json:"type"`
	Dismissible   bool   `json:"dismissible"`
}
type announcementDocument struct {
	Announcement globalAnnouncement `json:"announcement"`
	Revision     string             `json:"revision"`
}

func defaultAnnouncement() globalAnnouncement {
	return globalAnnouncement{Type: "info", Dismissible: true}
}

var errEncodeFailed = errors.New("encode_failed")

func announcementRevision(a globalAnnouncement) (string, error) {
	return announcementRevisionWith(a, json.Marshal)
}

func announcementRevisionWith(a globalAnnouncement, marshal func(any) ([]byte, error)) (string, error) {
	b, err := marshal(a)
	if err != nil {
		return "", fmt.Errorf("%w: 编码公告版本失败: %w", errEncodeFailed, err)
	}
	return digest(string(b)), nil
}
func decodeAnnouncement(raw []byte) (globalAnnouncement, error) {
	var a globalAnnouncement
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if len(raw) > 24<<10 {
		return a, errors.New("invalid_announcement")
	}
	if err := d.Decode(&a); err != nil {
		slog.Warn("decode announcement failed", "err", sanitizeReasonError(err))
		return a, wrapErrCause("invalid_announcement", err)
	}
	if d.Decode(new(any)) != io.EOF || !utf8.ValidString(a.Title+a.Content) || !catalogText(a.Title, 200, false) || len(a.Content) > 8192 || !catalogChoice(a.Type, "info", "success", "warning", "error") || a.Enabled && (strings.TrimSpace(a.Content) == "" || !a.Authenticated && !a.Public) {
		return a, errors.New("invalid_announcement")
	}
	for _, r := range a.Content {
		if r < 32 && r != '\n' && r != '\r' && r != '\t' || r == 127 {
			return a, errors.New("invalid_announcement")
		}
	}
	if _, e := parseNoticeContent(a.Content, a.ContentFormat); e != nil {
		return a, e
	}
	return a, nil
}
func (s *Server) readAnnouncement(ctx context.Context) (globalAnnouncement, error) {
	r, e := s.Store.Ent.Resource.Query().Where(resource.KindEQ("settings"), resource.KeyEQ("global-announcement")).Only(ctx)
	if ent.IsNotFound(e) {
		return defaultAnnouncement(), nil
	}
	if e != nil {
		return globalAnnouncement{}, e
	}
	b, e := json.Marshal(r.Data)
	if e != nil {
		return globalAnnouncement{}, e
	}
	return decodeAnnouncement(b)
}
func (s *Server) getAnnouncement(c *gin.Context) {
	a, e := s.readAnnouncement(c.Request.Context())
	if e != nil {
		failInternal(c, 503, "announcement_unavailable", e)
		return
	}
	if err := s.checkFault("announcementRevision"); err != nil {
		failInternal(c, 500, "encode_failed", fmt.Errorf("%w: %w", errEncodeFailed, err))
		return
	}
	rev, revErr := announcementRevision(a)
	if revErr != nil {
		failInternal(c, 500, "encode_failed", revErr)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(200, announcementDocument{a, rev})
}
func (s *Server) announcementReadRoutes(auth *gin.RouterGroup) {
	auth.POST("/announcements/read", s.markAnnouncementRead)
}

func announcementReadKey(uid int) string { return "announcement-read:" + itoa(uid) }

func sortedRevisionKeys(records map[string]int64) []string {
	type item struct {
		rev string
		ts  int64
	}
	list := make([]item, 0, len(records))
	for rev, ts := range records {
		list = append(list, item{rev: rev, ts: ts})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].ts != list[j].ts {
			return list[i].ts > list[j].ts
		}
		return list[i].rev < list[j].rev
	})
	out := make([]string, 0, len(list))
	for _, it := range list {
		out = append(out, it.rev)
	}
	return out
}

func (s *Server) readAnnouncementHistory(ctx context.Context, uid int) ([]string, map[string]int64, error) {
	row, err := s.Store.Ent.Setting.Query().Where(setting.KeyEQ(announcementReadKey(uid))).Only(ctx)
	if ent.IsNotFound(err) {
		return []string{}, map[string]int64{}, nil
	}
	if err != nil {
		return nil, nil, err
	}
	records := parseDismissedTimestamps(row.Value)
	return sortedRevisionKeys(records), records, nil
}

func (s *Server) markAnnouncementRead(c *gin.Context) {
	var req struct {
		Revision string `json:"revision"`
	}
	if !bind(c, &req) {
		return
	}
	rev := strings.TrimSpace(req.Revision)
	if rev == "" || len(rev) > 128 || strings.IndexFunc(rev, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) >= 0 {
		failure(c, 400, "invalid_revision")
		return
	}
	ctx := c.Request.Context()
	uid := c.GetInt("user_id")
	var revs []string
	err := s.Store.Lock.Do(ctx, announcementReadKey(uid), func(ctx context.Context) error {
		_, records, err := s.readAnnouncementHistory(ctx, uid)
		if err != nil {
			return err
		}
		records[rev] = time.Now().UTC().UnixMilli()
		evictOldestTimestampEntries(records, maxAnnouncementReadRevisions, rev)
		value := make(map[string]any, len(records))
		for k, ts := range records {
			value[k] = ts
		}
		if err := s.Store.Ent.Setting.Create().SetKey(announcementReadKey(uid)).SetValue(value).
			OnConflictColumns(setting.FieldKey).UpdateNewValues().Exec(ctx); err != nil {
			return err
		}
		revs = sortedRevisionKeys(records)
		return nil
	})
	if err != nil {
		failInternal(c, 500, "save_failed", err)
		return
	}
	s.audit(c, "announcement.read", "revision:"+rev, "ok")
	c.JSON(200, gin.H{"ok": true, "revision": rev, "dismissed": true, "read_revisions": revs})
}

func (s *Server) publishedAnnouncement(c *gin.Context) {
	role := c.GetString("role")
	isAuthed := role != ""
	if !isAuthed && !s.rate(c, "announcement-public", 120) {
		return
	}
	ctx := c.Request.Context()
	a, e := s.readAnnouncement(ctx)
	if e != nil {
		failInternal(c, 503, "announcement_unavailable", e)
		return
	}
	var readRevisions []string
	if isAuthed {
		revs, _, err := s.readAnnouncementHistory(ctx, c.GetInt("user_id"))
		if err != nil {
			failInternal(c, 503, "announcement_unavailable", err)
			return
		}
		readRevisions = revs
	}
	c.Header("Cache-Control", "no-store")
	visible := a.Enabled && ((isAuthed && a.Authenticated) || (!isAuthed && a.Public))
	if !visible {
		if isAuthed {
			c.JSON(200, gin.H{"announcement": nil, "dismissed": false, "read_revisions": readRevisions})
			return
		}
		c.JSON(200, gin.H{"announcement": nil})
		return
	}
	// Revision follows visible content, not audience/settings changes.
	r := digest(a.Content + "\x00" + a.Title + "\x00" + a.Type + stringBool(a.Dismissible) + "\x00" + a.ContentFormat)
	projection := gin.H{"notice": a.Content, "notice_title": a.Title, "notice_type": a.Type, "notice_dismissible": a.Dismissible, "notice_revision": r}
	if a.ContentFormat == "html" {
		nodes, e := parseNoticeContent(a.Content, a.ContentFormat)
		if e != nil {
			failInternal(c, 503, "announcement_unavailable", e)
			return
		}
		projection["notice_nodes"] = nodes
	}
	if isAuthed {
		c.JSON(200, gin.H{
			"announcement":   projection,
			"dismissed":      slices.Contains(readRevisions, r),
			"read_revisions": readRevisions,
		})
		return
	}
	c.JSON(200, gin.H{"announcement": projection})
}
func stringBool(v bool) string {
	if v {
		return "true"
	}
	return "false"
}
func (s *Server) putAnnouncement(c *gin.Context) {
	var req struct {
		Announcement json.RawMessage `json:"announcement"`
		Revision     string          `json:"revision"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32<<10)
	d := json.NewDecoder(c.Request.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(&req); err != nil {
		slog.WarnContext(c.Request.Context(), "decode put announcement request failed", "err", sanitizeReasonError(err))
		failure(c, 400, "invalid_announcement")
		return
	}
	if d.Decode(new(any)) != io.EOF || len(req.Announcement) == 0 {
		failure(c, 400, "invalid_announcement")
		return
	}
	a, e := decodeAnnouncement(req.Announcement)
	if e != nil {
		failure(c, 400, "invalid_announcement")
		return
	}
	ctx := c.Request.Context()
	e = s.updateResource(ctx, "settings", "global-announcement", func(cur map[string]any) (map[string]any, error) {
		old := defaultAnnouncement()
		if cur != nil {
			raw, err := json.Marshal(cur)
			if err != nil {
				return nil, err
			}
			if old, err = decodeAnnouncement(raw); err != nil {
				return nil, err
			}
		}
		if err := s.checkFault("announcementRevision"); err != nil {
			return nil, fmt.Errorf("%w: %w", errEncodeFailed, err)
		}
		oldRev, revErr := announcementRevision(old)
		if revErr != nil {
			return nil, revErr
		}
		if req.Revision != oldRev {
			return nil, errResourceConflict
		}
		raw, err := json.Marshal(a)
		if err != nil {
			return nil, err
		}
		var next map[string]any
		return next, json.Unmarshal(raw, &next)
	})
	if errors.Is(e, errResourceConflict) {
		failure(c, 409, "announcement_changed")
		return
	}
	if errors.Is(e, errEncodeFailed) {
		failInternal(c, 500, "encode_failed", e)
		return
	}
	if e != nil {
		failInternal(c, 503, "announcement_save_failed", e)
		return
	}
	rev, revErr := announcementRevision(a)
	if revErr != nil {
		failInternal(c, 500, "encode_failed", revErr)
		return
	}
	s.audit(c, "settings.announcement", "global-announcement", "ok")
	c.JSON(200, announcementDocument{a, rev})
}

func (s *Server) previewNotice(c *gin.Context) {
	var req struct {
		Content string `json:"content"`
		Format  string `json:"format"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
	d := json.NewDecoder(c.Request.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(&req); err != nil {
		slog.WarnContext(c.Request.Context(), "decode preview notice request failed", "err", sanitizeReasonError(err))
		failure(c, 400, "invalid_notice_markup")
		return
	}
	if d.Decode(new(any)) != io.EOF || len(req.Content) > 8192 {
		failure(c, 400, "invalid_notice_markup")
		return
	}
	nodes, e := parseNoticeContent(req.Content, req.Format)
	if e != nil {
		failure(c, 400, "invalid_notice_markup")
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(200, gin.H{"nodes": nodes})
}
