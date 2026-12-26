package center

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/resource"
)

const upstreamBackup = `{
  "version": 1, "app": "Weir", "type": "weir-subscriptions", "exportedAt": "2026-10-01T00:00:00Z",
  "data": {
    "subscriptions": [
      {"id": "a1", "name": "机场A", "url": "https://sub.example.com/link?token=x", "enabled": true, "customUserAgent": "clash-meta/2.5.0", "exclude": "过期", "enableNodeCache": true, "website": "https://example.com", "notes": "月付"},
      {"id": "a2", "name": "内网", "url": "http://192.168.1.2/sub", "enabled": true},
      {"id": "m1", "name": "家宽", "url": "trojan://p@203.0.113.9:443?sni=example.com#home", "group": "住宅", "enabled": true},
      {"id": "m2", "name": "坏节点", "url": "not a node", "enabled": true}
    ],
    "profiles": [
      {"id": "p1", "name": "日常", "enabled": true, "subscriptions": ["a1", "a2"], "manualNodes": ["m1"], "ruleLevel": "lite", "transformConfig": "clash_acl4ssr_lite", "expiresAt": "2027-01-01T00:00:00Z", "prefixSettings": {"enableManualNodes": false}}
    ],
    "ruleTemplates": [{"id": "t1", "name": "我的模板", "content": "[custom]\nruleset=🎯 全球直连,[]GEOIP,CN\ncustom_proxy_group=🚀 节点选择` + "`" + `select` + "`" + `[]DIRECT\n"}]
  }
}`

func TestSubscriptionBackupImportExportAndWebdav(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	mustJSON(t, admin, "POST", "/api/v1/admin/backup/import", map[string]any{"content": upstreamBackup, "password": "wrong"}, 401)
	st := importPreviewedBackup(t, admin, upstreamBackup)
	if st["sources"].(float64) != 1 || st["nodes"].(float64) != 1 || st["profiles"].(float64) != 1 || st["templates"].(float64) != 1 || len(st["skipped"].([]any)) != 2 {
		t.Fatalf("import stats = %v", st)
	}
	ctx := t.Context()
	src := s.Store.Ent.SubSource.Query().OnlyX(ctx)
	if src.FilterExclude != "过期" || !src.NodeCache || src.Remark != "月付" || src.UserAgent != "clash-meta/2.5.0" {
		t.Fatalf("source = %+v", src)
	}
	p := s.Store.Ent.SubProfile.Query().OnlyX(ctx)
	if len(p.SourceIds) != 1 || len(p.NodeIds) != 1 || p.ExpiresAt == nil || p.Settings["template"] != "builtin:clash_acl4ssr_lite" || p.Settings["prepend_manual"] != false || p.Settings["rule_level"] != "lite" {
		t.Fatalf("profile = %+v", p)
	}
	mustJSON(t, admin, "POST", "/api/v1/admin/backup/import/preview", map[string]any{"content": "{}"}, 400)

	// 导出后再导入：数量翻倍（导入只新增），订阅组引用指向新建的源与节点。
	w := admin.do("GET", "/api/v1/admin/backup/export", nil, nil)
	if w.Code != 200 || !strings.Contains(w.Header().Get("Content-Disposition"), "weir-subscriptions-") {
		t.Fatalf("export = %d", w.Code)
	}
	again := importPreviewedBackup(t, admin, w.Body.String())
	if again["sources"].(float64) != 1 || again["nodes"].(float64) != 1 || again["profiles"].(float64) != 1 || again["templates"].(float64) != 1 {
		t.Fatalf("re-import = %v", again)
	}
	if n, _ := s.Store.Ent.SubProfile.Query().Count(ctx); n != 2 {
		t.Fatalf("profiles = %d", n)
	}

	// WebDAV：上传、按保留份数清理、列出、恢复。
	var mu sync.Mutex
	files := map[string][]byte{}
	dav := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, ok := r.BasicAuth(); !ok || u != "bk" || p != "secret" {
			w.WriteHeader(401)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		name := strings.TrimPrefix(r.URL.Path, "/dav/")
		switch r.Method {
		case "PUT":
			b, _ := io.ReadAll(r.Body)
			files[name] = b
			w.WriteHeader(201)
		case "GET":
			b, ok := files[name]
			if !ok {
				w.WriteHeader(404)
				return
			}
			w.Write(b)
		case "DELETE":
			delete(files, name)
			w.WriteHeader(204)
		case "PROPFIND":
			names := make([]string, 0, len(files))
			for n := range files {
				names = append(names, n)
			}
			sort.Strings(names)
			w.WriteHeader(207)
			fmt.Fprint(w, `<?xml version="1.0"?><d:multistatus xmlns:d="DAV:"><d:response><d:href>/dav/</d:href></d:response>`)
			for _, n := range names {
				fmt.Fprintf(w, `<d:response><d:href>/dav/%s</d:href></d:response>`, n)
			}
			fmt.Fprint(w, `</d:multistatus>`)
		}
	}))
	defer dav.Close()
	mustJSON(t, admin, "PUT", "/api/v1/admin/backup/webdav", map[string]any{"url": dav.URL + "/dav", "username": "bk", "password": "secret", "keep": 1, "hours": 24}, 200)
	if v := mustJSON(t, admin, "GET", "/api/v1/admin/backup/webdav", nil, 200); v["password_set"] != true || strings.Contains(mustString(v), "secret") {
		t.Fatalf("webdav view leaks password: %v", v)
	}
	mustJSON(t, admin, "POST", "/api/v1/admin/backup/webdav/run", nil, 200)
	mu.Lock()
	files["weir-subscriptions-00000000-000000.json"] = []byte(upstreamBackup) // 更旧的一份
	mu.Unlock()
	mustJSON(t, admin, "POST", "/api/v1/admin/backup/webdav/run", nil, 200)
	listing := mustJSON(t, admin, "GET", "/api/v1/admin/backup/webdav/files", nil, 200)
	list := listing["files"].([]any)
	if len(list) != 1 {
		t.Fatalf("keep=1 must prune old backups: %v", list)
	}
	mustJSON(t, admin, "POST", "/api/v1/admin/backup/webdav/restore", map[string]any{"file": "../etc/passwd", "password": "Passw0rd"}, 400)
	mustJSON(t, admin, "POST", "/api/v1/admin/backup/webdav/restore", map[string]any{"file": list[0].(map[string]any)["name"], "password": "Passw0rd", "revision": "stale"}, 409)
	preview := mustJSON(t, admin, "POST", "/api/v1/admin/backup/webdav/restore/preview", map[string]any{"file": list[0].(map[string]any)["name"], "revision": listing["revision"]}, 200)
	res := mustJSON(t, admin, "POST", "/api/v1/admin/backup/webdav/restore", map[string]any{"file": list[0].(map[string]any)["name"], "password": "Passw0rd", "revision": listing["revision"], "preview_token": preview["preview_token"]}, 200)
	if res["profiles"].(float64) != 2 {
		t.Fatalf("restore = %v", res)
	}
	_ = json.Valid
}

func importPreviewedBackup(t *testing.T, admin *testClient, content string) map[string]any {
	t.Helper()
	preview := mustJSON(t, admin, "POST", "/api/v1/admin/backup/import/preview", map[string]any{"content": content}, 200)
	return mustJSON(t, admin, "POST", "/api/v1/admin/backup/import", map[string]any{"content": content, "preview_token": preview["preview_token"], "password": "Passw0rd"}, 200)
}

func TestBackupPreviewBindingAndStaleness(t *testing.T) {
	s, admin := newInstalledServer(t)
	ctx := t.Context()
	mustJSON(t, admin, "POST", "/api/v1/admin/backup/import", map[string]any{"content": upstreamBackup, "password": "Passw0rd"}, 409)
	preview := mustJSON(t, admin, "POST", "/api/v1/admin/backup/import/preview", map[string]any{"content": upstreamBackup}, 200)
	if s.Store.Ent.SubSource.Query().CountX(ctx) != 0 || s.Store.Ent.SubProfile.Query().CountX(ctx) != 0 {
		t.Fatal("preview wrote data")
	}
	request := map[string]any{"content": upstreamBackup + " ", "preview_token": preview["preview_token"], "password": "Passw0rd"}
	mustJSON(t, admin, "POST", "/api/v1/admin/backup/import", request, 409)
	request["content"] = upstreamBackup
	s.Store.Ent.SubNode.Create().SetName("changed").SetURL("trojan://p@node.example:443").SaveX(ctx)
	mustJSON(t, admin, "POST", "/api/v1/admin/backup/import", request, 409)
	preview = mustJSON(t, admin, "POST", "/api/v1/admin/backup/import/preview", map[string]any{"content": upstreamBackup}, 200)
	request["preview_token"] = preview["preview_token"]
	mustJSON(t, admin, "POST", "/api/v1/admin/backup/import", request, 200)
	mustJSON(t, admin, "POST", "/api/v1/admin/backup/import", request, 409)
}

func TestBackupPreviewActorOriginAndExpiry(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	preview := mustJSON(t, admin, "POST", "/api/v1/admin/backup/import/preview", map[string]any{"content": upstreamBackup}, 200)
	token := preview["preview_token"].(string)
	plain, err := s.Crypto.Decrypt(token)
	if err != nil {
		t.Fatal(err)
	}
	var claim backupPreviewClaim
	if err := json.Unmarshal([]byte(plain), &claim); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, origin string
		actor        int
	}{{"another actor", "local", claim.Actor + 1}, {"another origin", "webdav:changed", claim.Actor}} {
		t.Run(test.name, func(t *testing.T) {
			if _, err := s.confirmBackup(t.Context(), test.actor, []byte(upstreamBackup), token, test.origin); !errors.Is(err, errBackupPreviewStale) {
				t.Fatalf("binding rejection = %v", err)
			}
		})
	}
	claim.Expires = time.Now().Add(-time.Second)
	raw, err := json.Marshal(claim)
	if err != nil {
		t.Fatal(err)
	}
	expired, err := s.Crypto.Encrypt(string(raw))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.confirmBackup(t.Context(), claim.Actor, []byte(upstreamBackup), expired, "local"); !errors.Is(err, errBackupPreviewStale) {
		t.Fatalf("expired preview rejection = %v", err)
	}
	if s.Store.Ent.SubSource.Query().CountX(t.Context()) != 0 {
		t.Fatal("rejected preview changed data")
	}
}

func TestBackupFailureRollsBackDataAndReceipt(t *testing.T) {
	parallelTest(t)
	for _, stage := range []string{"profile", "receipt"} {
		t.Run(stage, func(t *testing.T) {
			s, admin := newInstalledServer(t)
			preview := mustJSON(t, admin, "POST", "/api/v1/admin/backup/import/preview", map[string]any{"content": upstreamBackup}, 200)
			var armed atomic.Bool
			injected := errors.New("isolated restore write failure")
			hook := func(next ent.Mutator) ent.Mutator {
				return ent.MutateFunc(func(ctx context.Context, mutation ent.Mutation) (ent.Value, error) {
					kind, _ := mutation.Field("kind")
					if armed.Load() && (stage == "profile" || kind == "backup-import") {
						return nil, injected
					}
					return next.Mutate(ctx, mutation)
				})
			}
			if stage == "profile" {
				s.Store.Ent.SubProfile.Use(hook)
			} else {
				s.Store.Ent.Resource.Use(hook)
			}
			request := map[string]any{"content": upstreamBackup, "preview_token": preview["preview_token"], "password": "Passw0rd"}
			armed.Store(true)
			mustJSON(t, admin, "POST", "/api/v1/admin/backup/import", request, 400)
			ctx := t.Context()
			if s.Store.Ent.SubSource.Query().CountX(ctx) != 0 || s.Store.Ent.SubNode.Query().CountX(ctx) != 0 || s.Store.Ent.RuleTemplate.Query().CountX(ctx) != 0 || s.Store.Ent.SubProfile.Query().CountX(ctx) != 0 || s.Store.Ent.Resource.Query().Where(resource.KindEQ("backup-import")).CountX(ctx) != 0 {
				t.Fatal("failed restore left partial data or consumed its receipt")
			}
			armed.Store(false)
			mustJSON(t, admin, "POST", "/api/v1/admin/backup/import", request, 200)
			mustJSON(t, admin, "POST", "/api/v1/admin/backup/import", request, 409)
		})
	}
}
