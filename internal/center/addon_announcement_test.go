package center

import (
	"encoding/json"
	"fmt"
	"slices"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
)

func mountAnnouncementReadForTest(s *Server, r *gin.Engine) {
	for _, ri := range r.Routes() {
		if ri.Method == "POST" && ri.Path == "/api/v1/announcements/read" {
			return
		}
	}
	auth := r.Group("/api/v1", s.authenticate)
	s.announcementReadRoutes(auth)
}

func TestAnnouncementValidation(t *testing.T) {
	parallelTest(t)
	a := defaultAnnouncement()
	raw, _ := json.Marshal(a)
	if _, e := decodeAnnouncement(raw); e != nil {
		t.Fatal(e)
	}
	for _, raw := range []string{`null`, `{}`, `{"type":"html"}`, `{"type":"info","content":"ok","unknown":1}`, `{"type":"info","enabled":true,"content":"ok"}`, `{"type":"info","enabled":true,"public":true}`, `{"type":"info","content":"\u0000"}`, `{"type":"info"} {}`} {
		if _, e := decodeAnnouncement([]byte(raw)); e == nil {
			t.Fatal("invalid announcement accepted", raw)
		}
	}
	valid := `{"enabled":true,"public":true,"authenticated":false,"title":"提醒","content":"<script>alert(1)</script>\nPlain text","type":"warning","dismissible":true}`
	parsed, e := decodeAnnouncement([]byte(valid))
	if e != nil || parsed.Content != "<script>alert(1)</script>\nPlain text" {
		t.Fatal("literal text changed", e)
	}
	revA, err := announcementRevision(a)
	if err != nil {
		t.Fatal(err)
	}
	revParsed, err := announcementRevision(parsed)
	if err != nil {
		t.Fatal(err)
	}
	if revA == revParsed {
		t.Fatal("revision did not change")
	}
}

func TestAnnouncementCrossDeviceReadAndEviction(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	mountAnnouncementReadForTest(s, admin.router)

	mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "erin@example.test", "password": "Passw0rd"}, 200)
	mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "frank@example.test", "password": "Passw0rd"}, 200)
	erinDev1 := login(t, s, "erin@example.test", "Passw0rd")
	erinDev1.router = admin.router
	erinDev2 := login(t, s, "erin@example.test", "Passw0rd")
	erinDev2.router = admin.router
	frank := login(t, s, "frank@example.test", "Passw0rd")
	frank.router = admin.router
	anon := &testClient{t: t, router: admin.router}

	doc := mustJSON(t, admin, "GET", "/api/v1/admin/announcement", nil, 200)
	rev := doc["revision"].(string)
	saved := mustJSON(t, admin, "PUT", "/api/v1/admin/announcement", map[string]any{
		"announcement": map[string]any{
			"enabled":       true,
			"title":         "系统公告",
			"content":       "本周五凌晨升级维护",
			"type":          "info",
			"authenticated": true,
			"public":        true,
			"dismissible":   true,
		},
		"revision": rev,
	}, 200)

	// 匿名接口保持原有结构，不返回 dismissed / read_revisions。
	pubRes := mustJSON(t, anon, "GET", "/api/v1/announcements/public", nil, 200)
	if _, hasDismissed := pubRes["dismissed"]; hasDismissed {
		t.Fatalf("public endpoint must not expose dismissed: %v", pubRes)
	}
	if _, hasRevs := pubRes["read_revisions"]; hasRevs {
		t.Fatalf("public endpoint must not expose read_revisions: %v", pubRes)
	}
	mustJSON(t, anon, "POST", "/api/v1/announcements/read", map[string]any{"revision": "rev-1"}, 401)

	// 登录设备 1 读取当前公告：初始未读，read_revisions 为空数组。
	res1 := mustJSON(t, erinDev1, "GET", "/api/v1/announcements", nil, 200)
	ann1 := res1["announcement"].(map[string]any)
	noticeRev := ann1["notice_revision"].(string)
	if res1["dismissed"] != false || len(res1["read_revisions"].([]any)) != 0 {
		t.Fatalf("unexpected initial authed announcement: %v", res1)
	}

	// 设备 1 标记已读；设备 2（同用户）应立即看到 dismissed=true 与该 revision；其他用户 frank 仍为 false。
	mustJSON(t, erinDev1, "POST", "/api/v1/announcements/read", map[string]any{"revision": ""}, 400)
	markRes := mustJSON(t, erinDev1, "POST", "/api/v1/announcements/read", map[string]any{"revision": noticeRev}, 200)
	if markRes["ok"] != true || markRes["dismissed"] != true {
		t.Fatalf("unexpected mark read response: %v", markRes)
	}
	// 重复提交同一 revision 应去重。
	markRes2 := mustJSON(t, erinDev1, "POST", "/api/v1/announcements/read", map[string]any{"revision": noticeRev}, 200)
	if len(markRes2["read_revisions"].([]any)) != 1 {
		t.Fatalf("expected deduplicated read_revisions, got %v", markRes2["read_revisions"])
	}

	res2 := mustJSON(t, erinDev2, "GET", "/api/v1/announcements", nil, 200)
	if res2["dismissed"] != true || len(res2["read_revisions"].([]any)) != 1 || res2["read_revisions"].([]any)[0] != noticeRev {
		t.Fatalf("device 2 did not sync read state: %v", res2)
	}

	frankRes := mustJSON(t, frank, "GET", "/api/v1/announcements", nil, 200)
	if frankRes["dismissed"] != false || len(frankRes["read_revisions"].([]any)) != 0 {
		t.Fatalf("user isolation broken: %v", frankRes)
	}

	// 管理员更新公告内容产生新 revision，已读旧版的用户应重新看到未读提示。
	mustJSON(t, admin, "PUT", "/api/v1/admin/announcement", map[string]any{
		"announcement": map[string]any{
			"enabled":       true,
			"title":         "系统公告 V2",
			"content":       "维护已提前结束",
			"type":          "success",
			"authenticated": true,
			"public":        true,
			"dismissible":   true,
		},
		"revision": saved["revision"].(string),
	}, 200)
	resAfterUpdate := mustJSON(t, erinDev2, "GET", "/api/v1/announcements", nil, 200)
	if resAfterUpdate["dismissed"] != false || len(resAfterUpdate["read_revisions"].([]any)) != 1 {
		t.Fatalf("new revision should be unread while preserving history: %v", resAfterUpdate)
	}

	// 超过 50 条时按时间淘汰最旧条目，并支持并发写入不覆盖。
	for i := 0; i < 55; i++ {
		mustJSON(t, erinDev1, "POST", "/api/v1/announcements/read", map[string]any{"revision": fmt.Sprintf("hist-rev-%02d", i)}, 200)
	}
	finalRes := mustJSON(t, erinDev2, "GET", "/api/v1/announcements", nil, 200)
	revs := finalRes["read_revisions"].([]any)
	if len(revs) != maxAnnouncementReadRevisions {
		t.Fatalf("expected %d retained revisions, got %d", maxAnnouncementReadRevisions, len(revs))
	}
	revSet := make([]string, 0, len(revs))
	for _, r := range revs {
		revSet = append(revSet, r.(string))
	}
	if slices.Contains(revSet, noticeRev) || slices.Contains(revSet, "hist-rev-00") || !slices.Contains(revSet, "hist-rev-54") {
		t.Fatalf("unexpected eviction result: %v", revSet)
	}

	var wg sync.WaitGroup
	for i := 0; i < 15; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			mustJSON(t, frank, "POST", "/api/v1/announcements/read", map[string]any{"revision": fmt.Sprintf("conc-rev-%02d", i)}, 200)
		}()
	}
	wg.Wait()
	frankAfter := mustJSON(t, frank, "GET", "/api/v1/announcements", nil, 200)
	if len(frankAfter["read_revisions"].([]any)) != 15 {
		t.Fatalf("concurrent read writes lost entries: got %d", len(frankAfter["read_revisions"].([]any)))
	}
}
