package center

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store/ent/chain"
	"github.com/shusfun/weir/packages/contracts"
)

func TestMemberTypeExitErrorRedactsNodeName(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	followProbeRevisions(t, s)
	gid := int(fg.id)
	ctx := t.Context()

	var (
		mu        sync.Mutex
		steps     []string
		wantOwner int
	)
	captureSteps := func(owner int) []string {
		s.jobs.mu.Lock()
		defer s.jobs.mu.Unlock()
		var out []string
		for _, e := range s.jobs.jobs {
			if e.job.Kind != "action" || e.owner != owner {
				continue
			}
			if e.job.Step != "" {
				out = append(out, e.job.Step)
			}
			for _, l := range e.job.Logs {
				out = append(out, l.Text)
			}
		}
		return out
	}
	fg.serveActions(t, s, map[string]func(contracts.Action) contracts.ActionResult{
		contracts.ActionChainProbe: func(contracts.Action) contracts.ActionResult {
			mu.Lock()
			owner := wantOwner
			steps = append(steps, captureSteps(owner)...)
			mu.Unlock()
			return contracts.ActionResult{Error: "handshake failed"}
		},
	})

	s.GeoDB = fakeGeo{
		"203.0.113.66": {IP: "203.0.113.66", Lat: 22.3, Lon: 114.2, City: "香港", Country: "HK", Org: "SECRET-TYPE-ORG", ASN: 64540},
	}
	mustJSON(t, admin, "PATCH", "/api/v1/admin/gates/"+itoa(gid), map[string]any{
		"name":        "SECRET-TYPE-VPS",
		"public_host": "203.0.113.66",
	}, 200)
	mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": gid, "preset": "vless-reality", "skip_probe": true,
		"name": "SECRET-TYPE-VPS VLESS + REALITY",
	}, 200)

	u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "type-exit-member@example.test", "all_nodes": true, "allow_chain": true,
	}, 200)
	uid := int(u["id"].(float64))
	member := login(t, s, "type-exit-member@example.test", u["password"].(string))
	member.router = admin.router

	secrets := []string{
		"SECRET-TYPE-VPS",
		"SECRET-TYPE-VPS VLESS + REALITY",
		"203.0.113.66",
		"SECRET-TYPE-ORG",
		"64540",
	}
	body := map[string]any{
		"revision": 0,
		"exit":     map[string]any{"kind": "socks5", "address": "198.51.100.25", "port": 1080},
	}

	// 1. 普通用户调用 PUT /api/v1/proxy/types/:type/exit 触发 verificationFailure -> 202 pending.reason 与任务步骤前缀。
	mu.Lock()
	steps = nil
	wantOwner = uid
	mu.Unlock()
	res := mustJSON(t, member, "PUT", "/api/v1/proxy/types/vless-reality/exit", body, 202)
	assertNoSecrets(t, "PUT /api/v1/proxy/types/vless-reality/exit (member 202)", res, secrets)
	mu.Lock()
	memberSteps := strings.Join(steps, "\n")
	mu.Unlock()
	for _, secret := range secrets {
		if strings.Contains(memberSteps, secret) {
			t.Fatalf("member job step leaked %q: %s", secret, memberSteps)
		}
	}
	if !strings.Contains(memberSteps, "VLESS + REALITY") {
		t.Fatalf("expected redacted node name in member job step, got: %s", memberSteps)
	}

	pendingList := mustJSON(t, member, "GET", "/api/v1/proxy/pending-exits", nil, 200)
	assertNoSecrets(t, "GET /api/v1/proxy/pending-exits (member)", pendingList, secrets)

	// 2. 重放路径（pending_exit_replay=true）返回 422 type_exit_failed，detail.nodes[].name 不得含原节点名/VPS名。
	replay := func(actorID int) (int, map[string]any) {
		actor := s.Store.Ent.User.GetX(ctx, actorID)
		rawBody, _ := json.Marshal(body)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("PUT", "/api/v1/proxy/types/vless-reality/exit?user="+itoa(uid), bytes.NewReader(rawBody)).WithContext(ctx)
		c.Request.Header.Set("Content-Type", "application/json")
		c.Params = gin.Params{{Key: "type", Value: "vless-reality"}}
		c.Set("account", actor)
		c.Set("user_id", actor.ID)
		c.Set("role", string(actor.Role))
		c.Set("pending_exit_replay", true)
		s.putTypeExitNow(c, false)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}

	memberCode, memberReplay := replay(uid)
	if memberCode != 422 {
		t.Fatalf("member replay status = %d, body = %v", memberCode, memberReplay)
	}
	assertNoSecrets(t, "putTypeExitNow replay 422 (member)", memberReplay, secrets)

	// 3. 管理员调用同一接口与重放路径仍可见原节点名。
	adminID := int(mustJSON(t, admin, "GET", "/api/v1/me", nil, 200)["id"].(float64))
	mu.Lock()
	steps = nil
	wantOwner = adminID
	mu.Unlock()
	adminRes := mustJSON(t, admin, "PUT", "/api/v1/proxy/types/vless-reality/exit?user="+itoa(uid), body, 202)
	rawAdminRes, _ := json.Marshal(adminRes)
	if !strings.Contains(string(rawAdminRes), "SECRET-TYPE-VPS VLESS + REALITY") {
		t.Fatalf("admin 202 pending.reason missing original node name: %s", rawAdminRes)
	}
	mu.Lock()
	adminSteps := strings.Join(steps, "\n")
	mu.Unlock()
	if !strings.Contains(adminSteps, "SECRET-TYPE-VPS VLESS + REALITY") {
		t.Fatalf("admin job step missing original node name: %s", adminSteps)
	}

	adminCode, adminReplay := replay(adminID)
	if adminCode != 422 {
		t.Fatalf("admin replay status = %d, body = %v", adminCode, adminReplay)
	}
	rawAdminReplay, _ := json.Marshal(adminReplay)
	if !strings.Contains(string(rawAdminReplay), "SECRET-TYPE-VPS VLESS + REALITY") {
		t.Fatalf("admin 422 detail.nodes missing original node name: %s", rawAdminReplay)
	}
}

func TestMemberTypeExitChainNameRedacted(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	followProbeRevisions(t, s)
	gid := int(fg.id)
	ctx := t.Context()

	fg.serveActions(t, s, map[string]func(contracts.Action) contracts.ActionResult{
		contracts.ActionChainProbe: func(contracts.Action) contracts.ActionResult {
			return contracts.ActionResult{OK: true}
		},
	})

	s.GeoDB = fakeGeo{
		"203.0.113.66": {IP: "203.0.113.66", Lat: 22.3, Lon: 114.2, City: "香港", Country: "HK", Org: "SECRET-TYPE-ORG", ASN: 64540},
	}
	mustJSON(t, admin, "PATCH", "/api/v1/admin/gates/"+itoa(gid), map[string]any{
		"name":        "SECRET-TYPE-VPS",
		"public_host": "203.0.113.66",
	}, 200)
	mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": gid, "preset": "vless-reality", "skip_probe": true,
		"name": "SECRET-TYPE-VPS VLESS + REALITY",
	}, 200)

	u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "type-exit-chain-member@example.test", "all_nodes": true, "allow_chain": true,
	}, 200)
	uid := int(u["id"].(float64))
	member := login(t, s, "type-exit-chain-member@example.test", u["password"].(string))
	member.router = admin.router

	secrets := []string{
		"SECRET-TYPE-VPS",
		"SECRET-TYPE-VPS VLESS + REALITY",
	}
	body := map[string]any{
		"revision": 0,
		"exit":     map[string]any{"kind": "socks5", "address": "198.51.100.25", "port": 1080},
	}

	// 1. 普通用户保存类型出口成功后，库里 Chain.Name 与 /api/v1/me/chains 响应全文均不得含 VPS 名或节点原名。
	mustJSON(t, member, "PUT", "/api/v1/proxy/types/vless-reality/exit", body, 200)
	memberChainsDB := s.Store.Ent.Chain.Query().Where(chain.UserIDEQ(uid)).AllX(ctx)
	if len(memberChainsDB) != 1 {
		t.Fatalf("expected 1 member chain, got %d", len(memberChainsDB))
	}
	for _, secret := range secrets {
		if strings.Contains(memberChainsDB[0].Name, secret) {
			t.Fatalf("member Chain.Name %q leaked %q", memberChainsDB[0].Name, secret)
		}
	}
	if !strings.Contains(memberChainsDB[0].Name, "VLESS + REALITY") {
		t.Fatalf("expected redacted node name in member Chain.Name, got %q", memberChainsDB[0].Name)
	}
	memberChains := mustJSON(t, member, "GET", "/api/v1/me/chains", nil, 200)
	assertNoSecrets(t, "GET /api/v1/me/chains (member)", memberChains, secrets)

	// 2. 管理员保存同一类型出口时，库里 Chain.Name 仍保留原节点名。
	adminID := int(mustJSON(t, admin, "GET", "/api/v1/me", nil, 200)["id"].(float64))
	s.Store.Ent.User.UpdateOneID(adminID).SetAllNodes(true).SetAllowChain(true).ExecX(ctx)
	mustJSON(t, admin, "PUT", "/api/v1/proxy/types/vless-reality/exit", body, 200)
	adminChainsDB := s.Store.Ent.Chain.Query().Where(chain.UserIDEQ(adminID)).AllX(ctx)
	if len(adminChainsDB) != 1 {
		t.Fatalf("expected 1 admin chain, got %d", len(adminChainsDB))
	}
	if !strings.Contains(adminChainsDB[0].Name, "SECRET-TYPE-VPS VLESS + REALITY") {
		t.Fatalf("admin Chain.Name %q missing original node name", adminChainsDB[0].Name)
	}
}

func TestAdminCreateTypeExitForMemberRedactsChainName(t *testing.T) {
	parallelTest(t)
	s, admin, fg := setupGate(t)
	followProbeRevisions(t, s)
	gid := int(fg.id)
	ctx := t.Context()

	adminID := int(mustJSON(t, admin, "GET", "/api/v1/me", nil, 200)["id"].(float64))
	var (
		mu    sync.Mutex
		steps []string
	)
	fg.serveActions(t, s, map[string]func(contracts.Action) contracts.ActionResult{
		contracts.ActionChainProbe: func(contracts.Action) contracts.ActionResult {
			s.jobs.mu.Lock()
			var got []string
			for _, e := range s.jobs.jobs {
				if e.job.Kind != "action" || e.owner != adminID {
					continue
				}
				if e.job.Step != "" {
					got = append(got, e.job.Step)
				}
				for _, l := range e.job.Logs {
					got = append(got, l.Text)
				}
			}
			s.jobs.mu.Unlock()
			mu.Lock()
			steps = append(steps, got...)
			mu.Unlock()
			return contracts.ActionResult{OK: true}
		},
	})

	s.GeoDB = fakeGeo{
		"203.0.113.66": {IP: "203.0.113.66", Lat: 22.3, Lon: 114.2, City: "香港", Country: "HK", Org: "SECRET-TYPE-ORG", ASN: 64540},
	}
	mustJSON(t, admin, "PATCH", "/api/v1/admin/gates/"+itoa(gid), map[string]any{
		"name":        "SECRET-TYPE-VPS",
		"public_host": "203.0.113.66",
	}, 200)
	mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{
		"gate_id": gid, "preset": "vless-reality", "skip_probe": true,
		"name": "SECRET-TYPE-VPS VLESS + REALITY",
	}, 200)

	u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{
		"email": "admin-for-member@example.test", "all_nodes": true, "allow_chain": true,
	}, 200)
	uid := int(u["id"].(float64))
	member := login(t, s, "admin-for-member@example.test", u["password"].(string))
	member.router = admin.router

	secrets := []string{
		"SECRET-TYPE-VPS",
		"SECRET-TYPE-VPS VLESS + REALITY",
	}
	body := map[string]any{
		"revision": 0,
		"exit":     map[string]any{"kind": "socks5", "address": "198.51.100.25", "port": 1080},
	}

	// 管理员代普通用户保存类型出口：管理员的响应与任务进度保留原名，落库 Chain.Name 与普通用户 /me/chains 必须脱敏。
	adminRes := mustJSON(t, admin, "PUT", "/api/v1/proxy/types/vless-reality/exit?user="+itoa(uid), body, 200)
	rawAdminRes, _ := json.Marshal(adminRes)
	if !strings.Contains(string(rawAdminRes), "SECRET-TYPE-VPS VLESS + REALITY") {
		t.Fatalf("admin response missing original node name: %s", rawAdminRes)
	}
	mu.Lock()
	adminSteps := strings.Join(steps, "\n")
	mu.Unlock()
	if !strings.Contains(adminSteps, "SECRET-TYPE-VPS VLESS + REALITY") {
		t.Fatalf("admin job step missing original node name: %s", adminSteps)
	}

	memberChainsDB := s.Store.Ent.Chain.Query().Where(chain.UserIDEQ(uid)).AllX(ctx)
	if len(memberChainsDB) != 1 {
		t.Fatalf("expected 1 member chain, got %d", len(memberChainsDB))
	}
	for _, secret := range secrets {
		if strings.Contains(memberChainsDB[0].Name, secret) {
			t.Fatalf("member Chain.Name %q leaked %q when created by admin", memberChainsDB[0].Name, secret)
		}
	}
	if !strings.Contains(memberChainsDB[0].Name, "VLESS + REALITY") {
		t.Fatalf("expected redacted node name in member Chain.Name, got %q", memberChainsDB[0].Name)
	}
	memberChains := mustJSON(t, member, "GET", "/api/v1/me/chains", nil, 200)
	assertNoSecrets(t, "GET /api/v1/me/chains (member, created by admin)", memberChains, secrets)
}
