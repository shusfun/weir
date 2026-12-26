package center

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/internal/geoip"
	"github.com/shusfun/weir/internal/store/ent/audit"
	"github.com/shusfun/weir/internal/store/ent/clientgeominute"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/link"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/packages/contracts"
)

type fakeGeoWithAssets struct {
	fakeGeo
	manifest contracts.GeoIPManifest
	files    map[string]struct {
		path string
		meta contracts.GeoIPAssetMeta
	}
}

func (f *fakeGeoWithAssets) Manifest() contracts.GeoIPManifest { return f.manifest }
func (f *fakeGeoWithAssets) OpenCompressed(kind string) (*os.File, contracts.GeoIPAssetMeta, error) {
	item, ok := f.files[kind]
	if !ok {
		return nil, contracts.GeoIPAssetMeta{}, os.ErrNotExist
	}
	file, err := os.Open(item.path)
	if err != nil {
		return nil, contracts.GeoIPAssetMeta{}, err
	}
	return file, item.meta, nil
}

func f64p(v float64) *float64 { return &v }

func TestAgentClientGeoValidationAndPermissions(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	gid := int(g.id)
	n := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": gid, "preset": "vless-reality", "skip_probe": true}, 200)
	nid := int(n["id"].(float64))
	aliceRes := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "geo-a@example.test", "all_nodes": true}, 200)
	aliceID := int(aliceRes["id"].(float64))
	cfg := g.config(0)
	xrayKey := ""
	for _, cr := range cfg.Credentials {
		if cr.InboundID == int64(nid) && cr.UserKey != "internal" {
			xrayKey = cr.StatsKey
			break
		}
	}
	if xrayKey == "" {
		t.Fatal("missing xray credential stats_key")
	}

	// 将测试链路设置到 Link 上供 edgefront 校验。
	ctx := context.Background()
	l := s.Store.Ent.Link.Query().Where(link.UserIDEQ(aliceID)).FirstX(ctx)
	edgeTag := "elt-alice-1"
	s.Store.Ent.Link.UpdateOneID(l.ID).SetEdgeLinkTag(edgeTag).ExecX(ctx)

	now := time.Now().UTC().Truncate(time.Second)

	// 1. scout 节点调 /agent/client-geo、/agent/geoip/* 精确返 403。
	origRole := s.Store.Ent.Gate.GetX(ctx, gid).Role
	s.Store.Ent.Gate.UpdateOneID(gid).SetRole(gate.RoleScout).ExecX(ctx)
	if code, body := g.call("GET", "/api/v1/agent/geoip/manifest", nil); code != 403 {
		t.Fatalf("scout manifest = %d %s, want 403", code, body)
	}
	if code, body := g.call("GET", "/api/v1/agent/geoip/city", nil); code != 403 {
		t.Fatalf("scout geoip asset = %d %s, want 403", code, body)
	}
	if code, body := g.call("POST", "/api/v1/agent/client-geo", contracts.ClientGeoBatch{
		GateID: int64(gid), SentAt: now, WindowMS: 30000,
	}); code != 403 {
		t.Fatalf("scout client-geo = %d %s, want 403", code, body)
	}
	// 恢复普通 Gate。
	s.Store.Ent.Gate.UpdateOneID(gid).SetRole(origRole).ExecX(ctx)

	// 2. 空批次空闲零写入。
	code, raw := g.call("POST", "/api/v1/agent/client-geo", contracts.ClientGeoBatch{
		GateID: int64(gid), SentAt: now, WindowMS: 30000,
	})
	if code != 200 {
		t.Fatalf("empty batch = %d %s", code, raw)
	}
	var res map[string]any
	_ = json.Unmarshal(raw, &res)
	if res["accepted"] != float64(0) {
		t.Fatalf("empty batch accepted=%v", res["accepted"])
	}
	if cnt := s.Store.Ent.ClientGeoMinute.Query().CountX(ctx); cnt != 0 {
		t.Fatalf("empty batch must not write rows, got %d", cnt)
	}

	// 3. 伪造 gate_id 与 node_id 精确返 403。
	if code, body := g.call("POST", "/api/v1/agent/client-geo", contracts.ClientGeoBatch{
		GateID: int64(gid + 99), SentAt: now, WindowMS: 30000,
	}); code != 403 {
		t.Fatalf("mismatched gate_id = %d %s, want 403", code, body)
	}
	if code, body := g.call("POST", "/api/v1/agent/client-geo", contracts.ClientGeoBatch{
		GateID: int64(gid), SentAt: now, WindowMS: 30000,
		Samples: []contracts.ClientGeoSample{{
			Source: contracts.ClientGeoSourceSingBox, Via: contracts.ClientGeoViaDirect,
			NodeID: int64(nid + 999), Geo: contracts.ClientGeoKey{Country: "US"}, Clients: 1, LastSeen: now,
		}},
	}); code != 403 {
		t.Fatalf("foreign node_id = %d %s, want 403", code, body)
	}

	// 4. xray 空 StatsKey 或 bytes_known=true 返 400。
	if code, body := g.call("POST", "/api/v1/agent/client-geo", contracts.ClientGeoBatch{
		GateID: int64(gid), SentAt: now, WindowMS: 30000,
		Samples: []contracts.ClientGeoSample{{
			Source: contracts.ClientGeoSourceXray, Via: contracts.ClientGeoViaDirect,
			NodeID: int64(nid), StatsKey: "", Geo: contracts.ClientGeoKey{Country: "US"}, Clients: 1, LastSeen: now,
		}},
	}); code != 400 {
		t.Fatalf("xray empty stats_key = %d %s, want 400", code, body)
	}
	if code, body := g.call("POST", "/api/v1/agent/client-geo", contracts.ClientGeoBatch{
		GateID: int64(gid), SentAt: now, WindowMS: 30000,
		Samples: []contracts.ClientGeoSample{{
			Source: contracts.ClientGeoSourceXray, Via: contracts.ClientGeoViaDirect,
			NodeID: int64(nid), StatsKey: xrayKey, BytesKnown: true, Up: 10, Geo: contracts.ClientGeoKey{Country: "US"}, Clients: 1, LastSeen: now,
		}},
	}); code != 400 {
		t.Fatalf("xray bytes_known=true = %d %s, want 400", code, body)
	}

	// 5. edgefront 未知 LinkTag 返 400。
	if code, body := g.call("POST", "/api/v1/agent/client-geo", contracts.ClientGeoBatch{
		GateID: int64(gid), SentAt: now, WindowMS: 30000,
		Samples: []contracts.ClientGeoSample{{
			Source: contracts.ClientGeoSourceEdgeFront, Via: contracts.ClientGeoViaEdge,
			NodeID: int64(nid), LinkTag: "no-such-tag", Colo: "HKG", Geo: contracts.ClientGeoKey{Country: "HK"}, Clients: 1, LastSeen: now,
		}},
	}); code != 400 {
		t.Fatalf("unknown link_tag = %d %s, want 400", code, body)
	}

	// 6. 合法 xray + sing-box 空 StatsKey + edgefront 合法 LinkTag + edgefront direct 空 LinkTag 放行入库。
	code, okRaw := g.call("POST", "/api/v1/agent/client-geo", contracts.ClientGeoBatch{
		GateID: int64(gid), SentAt: now, WindowMS: 30000,
		Samples: []contracts.ClientGeoSample{
			{
				Source: contracts.ClientGeoSourceXray, Via: contracts.ClientGeoViaDirect,
				NodeID: int64(nid), StatsKey: xrayKey, BytesKnown: false,
				Geo:     contracts.ClientGeoKey{Country: "CN", Subdivision: "shanghai", City: "shanghai", CityName: "上海", Lat: f64p(31.23), Lon: f64p(121.47), ASN: 4134, Org: "Chinanet", Province: "shanghai", Carrier: "ct"},
				Clients: 2, LastSeen: now,
			},
			{
				Source: contracts.ClientGeoSourceSingBox, Via: contracts.ClientGeoViaDirect,
				NodeID: int64(nid), StatsKey: "", BytesKnown: true, Up: 100, Down: 200,
				Geo:     contracts.ClientGeoKey{Country: "JP", City: "tokyo", CityName: "东京", Lat: f64p(35.68), Lon: f64p(139.77)},
				Clients: 3, LastSeen: now,
			},
			{
				Source: contracts.ClientGeoSourceEdgeFront, Via: contracts.ClientGeoViaEdge,
				NodeID: int64(nid), LinkTag: edgeTag, Colo: "HKG", BytesKnown: true, Up: 50, Down: 150,
				Geo:     contracts.ClientGeoKey{Country: "HK", City: "hong-kong", CityName: "香港", Lat: f64p(22.32), Lon: f64p(114.17)},
				Clients: 1, LastSeen: now,
			},
			{
				Source: contracts.ClientGeoSourceEdgeFront, Via: contracts.ClientGeoViaDirect,
				NodeID: int64(nid), LinkTag: "", BytesKnown: true, Up: 10, Down: 20,
				Geo:     contracts.ClientGeoKey{Country: "SG", City: "singapore", CityName: "新加坡"},
				Clients: 1, LastSeen: now,
			},
		},
	})
	if code != 200 {
		t.Fatalf("valid batch = %d %s", code, okRaw)
	}
	var okRes map[string]any
	_ = json.Unmarshal(okRaw, &okRes)
	if okRes["accepted"] != float64(4) {
		t.Fatalf("accepted = %v, want 4", okRes["accepted"])
	}
}

func TestAgentClientGeoRejectsIPStrings(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	gid := int(g.id)
	n := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": gid, "preset": "vless-reality", "skip_probe": true}, 200)
	nid := int(n["id"].(float64))
	now := time.Now().UTC().Truncate(time.Second)

	badSamples := []contracts.ClientGeoSample{
		{Source: contracts.ClientGeoSourceSingBox, Via: contracts.ClientGeoViaDirect, NodeID: int64(nid), Geo: contracts.ClientGeoKey{Country: "CN", City: "1.2.3.4"}, Clients: 1, LastSeen: now},
		{Source: contracts.ClientGeoSourceSingBox, Via: contracts.ClientGeoViaDirect, NodeID: int64(nid), Geo: contracts.ClientGeoKey{Country: "CN", Org: "2001:db8::1"}, Clients: 1, LastSeen: now},
		{Source: contracts.ClientGeoSourceEdgeFront, Via: contracts.ClientGeoViaEdge, NodeID: int64(nid), LinkTag: "198.51.100.1", Geo: contracts.ClientGeoKey{Country: "US"}, Clients: 1, LastSeen: now},
		{Source: contracts.ClientGeoSourceEdgeFront, Via: contracts.ClientGeoViaEdge, NodeID: int64(nid), Colo: "[::1]", Geo: contracts.ClientGeoKey{Country: "US"}, Clients: 1, LastSeen: now},
		{Source: contracts.ClientGeoSourceXray, Via: contracts.ClientGeoViaDirect, NodeID: int64(nid), StatsKey: "203.0.113.9", Geo: contracts.ClientGeoKey{Country: "US"}, Clients: 1, LastSeen: now},
	}
	for i, sm := range badSamples {
		if code, body := g.call("POST", "/api/v1/agent/client-geo", contracts.ClientGeoBatch{
			GateID: int64(gid), SentAt: now, WindowMS: 30000, Samples: []contracts.ClientGeoSample{sm},
		}); code != 400 {
			t.Fatalf("case %d client-geo = %d %s, want 400", i, code, body)
		}
		if code, body := g.call("POST", "/api/v1/agent/live", contracts.LiveReport{
			At: now, GeoWindowMS: 2000, ClientGeo: []contracts.ClientGeoSample{sm},
		}); code != 204 {
			t.Fatalf("case %d live = %d %s, want 204 (drop geo only)", i, code, body)
		}
	}
	if samples, _ := s.live.geoSnapshot(gid, time.Now().UTC()); len(samples) != 0 {
		t.Fatalf("bad live geo must be dropped, got %+v", samples)
	}
	_ = s
}

func TestGeoIPDistributionRoutes(t *testing.T) {
	parallelTest(t)
	s, _, g := setupGate(t)
	dir := t.TempDir()
	payload := []byte("0123456789abcdef-fake-gz-bytes")
	gzPath := filepath.Join(dir, "city.mmdb.gz")
	if err := os.WriteFile(gzPath, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(payload)
	gzHex := hex.EncodeToString(sum[:])
	rawHex := strings.Repeat("a", 64)
	meta := contracts.GeoIPAssetMeta{
		Kind: "city", GZSHA256: gzHex, GZSize: int64(len(payload)),
		RawSHA256: rawHex, RawSize: 100, BuiltAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	s.GeoDB = &fakeGeoWithAssets{
		fakeGeo:  fakeGeo{},
		manifest: contracts.GeoIPManifest{Ready: true, Assets: []contracts.GeoIPAssetMeta{meta}},
		files: map[string]struct {
			path string
			meta contracts.GeoIPAssetMeta
		}{"city": {path: gzPath, meta: meta}},
	}

	code, raw := g.call("GET", "/api/v1/agent/geoip/manifest", nil)
	if code != 200 {
		t.Fatalf("manifest = %d %s", code, raw)
	}
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	if m["ready"] != true || len(m["assets"].([]any)) != 1 {
		t.Fatalf("manifest = %v", m)
	}
	// 验证 Range 续传与双摘要响应头。
	req := httptest.NewRequest("GET", "https://example.com/api/v1/agent/geoip/city", nil)
	for k, v := range g.requestHeaders("/api/v1/agent/geoip/city") {
		req.Header.Set(k, v)
	}
	req.Header.Set("Range", "bytes=0-9")
	w := httptest.NewRecorder()
	g.c.router.ServeHTTP(w, req)
	if w.Code != http.StatusPartialContent {
		t.Fatalf("status=%d, want 206 body=%s", w.Code, w.Body.String())
	}
	if w.Header().Get("X-GeoIP-GZ-SHA256") != gzHex || w.Header().Get("X-GeoIP-Raw-SHA256") != rawHex {
		t.Fatalf("missing digest headers: %v", w.Header())
	}
}

func TestLinkMapClientPlacesIsolationAndRanges(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	gid := int(g.id)
	s.GeoDB = fakeGeo{}
	n := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": gid, "preset": "vless-reality", "skip_probe": true}, 200)
	nid := int(n["id"].(float64))
	// 标记为 sing-box 节点以验证普通用户 geo_coverage 提示。
	ctx := context.Background()
	s.Store.Ent.Node.UpdateOneID(nid).SetKernel("sing-box").ExecX(ctx)

	aRes := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "p-a@example.test", "all_nodes": true}, 200)
	bRes := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "p-b@example.test", "all_nodes": true}, 200)
	alice := login(t, s, "p-a@example.test", aRes["password"].(string))
	aliceID := int(aRes["id"].(float64))
	bobID := int(bRes["id"].(float64))

	aliceCred := s.Store.Ent.Credential.Query().Where().AllX(ctx)
	var aliceKey, bobKey string
	for _, cr := range aliceCred {
		if cr.NodeID == nid && cr.UserID != nil && !cr.Internal && cr.ProbeParentID == nil {
			if *cr.UserID == aliceID {
				aliceKey = cr.StatsKey
			} else if *cr.UserID == bobID {
				bobKey = cr.StatsKey
			}
		}
	}
	if aliceKey == "" || bobKey == "" {
		t.Fatal("missing credentials")
	}

	// 非法 range 返回 400。
	mustJSON(t, admin, "GET", "/api/v1/admin/linkmap?range=7d", nil, 400)

	now := time.Now().UTC()
	bucket := now.Truncate(time.Minute)
	// 写入：Alice 私人样本（bytes_known=false）、Bob 私人样本、sing-box 无 StatsKey 节点级样本、edgefront direct 无 LinkTag 节点级样本。
	s.Store.Ent.ClientGeoMinute.Create().SetGateID(gid).SetNodeID(nid).SetSource("xray").SetVia("direct").
		SetStatsKey(aliceKey).SetGeoKey("CN:shanghai:shanghai:ct:AS4134").SetCountry("CN").SetCity("shanghai").SetCityName("上海").
		SetAsn(4134).SetOrg("Chinanet").SetProvince("shanghai").SetCarrier("ct").SetColo("HKG").
		SetBucketAt(bucket).SetClientsMax(2).SetBytesKnown(false).SetLastSeenAt(now).ExecX(ctx)
	s.Store.Ent.ClientGeoMinute.Create().SetGateID(gid).SetNodeID(nid).SetSource("xray").SetVia("direct").
		SetStatsKey(bobKey).SetGeoKey("US:ca:la:AS13335").SetCountry("US").SetCity("la").SetCityName("洛杉矶").
		SetBucketAt(bucket).SetClientsMax(1).SetBytesKnown(false).SetLastSeenAt(now).ExecX(ctx)
	s.Store.Ent.ClientGeoMinute.Create().SetGateID(gid).SetNodeID(nid).SetSource("sing-box").SetVia("direct").
		SetStatsKey("").SetGeoKey("JP:tokyo").SetCountry("JP").SetCity("tokyo").SetCityName("东京").
		SetBucketAt(bucket).SetClientsMax(3).SetBytesKnown(true).SetUp(1000).SetDown(2600).SetLastSeenAt(now).ExecX(ctx)
	s.Store.Ent.ClientGeoMinute.Create().SetGateID(gid).SetNodeID(nid).SetSource("edgefront").SetVia("direct").
		SetStatsKey("").SetLinkTag("").SetGeoKey("SG:sg").SetCountry("SG").SetCity("sg").SetCityName("新加坡").
		SetBucketAt(bucket).SetClientsMax(1).SetBytesKnown(true).SetUp(100).SetDown(200).SetLastSeenAt(now).ExecX(ctx)

	adminMap := mustJSON(t, admin, "GET", "/api/v1/admin/linkmap?range=1h", nil, 200)
	adminPlaces := adminMap["client_places"].([]any)
	if len(adminPlaces) != 4 {
		t.Fatalf("admin should see 4 places, got %d: %v", len(adminPlaces), adminPlaces)
	}
	foundNode := false
	for _, raw := range adminPlaces {
		p := raw.(map[string]any)
		if p["country"] == "CN" && (p["bytes"] != nil || p["rate"] != nil || p["rate_split"] != "unsplit") {
			t.Fatalf("bytes_known=false must return null bytes/rate and unsplit: %v", p)
		}
		if p["scope"] == "node" {
			foundNode = true
			if p["link_id"] != nil || p["user_id"] != nil || len(p["possible_links"].([]any)) == 0 {
				t.Fatalf("node-scoped place invalid: %v", p)
			}
		}
	}
	if !foundNode {
		t.Fatal("admin should see node-scoped place")
	}

	userMap := mustJSON(t, alice, "GET", "/api/v1/me/linkmap?range=1h", nil, 200)
	userPlaces := userMap["client_places"].([]any)
	if len(userPlaces) != 1 {
		t.Fatalf("user must see ONLY own link-scoped place, got %d: %v", len(userPlaces), userPlaces)
	}
	up := userPlaces[0].(map[string]any)
	if up["country"] != "CN" || up["asn"] != nil || up["org"] != nil || up["carrier"] != nil || up["province"] != nil || up["colo"] != nil {
		t.Fatalf("user place leaked sensitive fields: %v", up)
	}
	if covs, _ := userMap["geo_coverage"].([]any); len(covs) == 0 {
		t.Fatal("user on sing-box node must receive unsupported_protocol geo_coverage")
	}
}

func TestClientGeoSummaryKAnon(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	gid := int(g.id)
	n := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": gid, "preset": "vless-reality", "skip_probe": true}, 200)
	nid := int(n["id"].(float64))
	ctx := context.Background()

	// 创建 4 位用户。
	keys := make([]string, 4)
	for i := range 4 {
		u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "k" + itoa(i) + "@example.test", "all_nodes": true}, 200)
		uid := int(u["id"].(float64))
		for _, cr := range s.Store.Ent.Credential.Query().AllX(ctx) {
			if cr.NodeID == nid && cr.UserID != nil && *cr.UserID == uid && !cr.Internal && cr.ProbeParentID == nil {
				keys[i] = cr.StatsKey
				break
			}
		}
	}
	now := time.Now().UTC().Truncate(time.Minute)

	// 场景 1：1 用户 5 台设备同城（AU / sydney）→ 必须拦截。
	s.Store.Ent.ClientGeoMinute.Create().SetGateID(gid).SetNodeID(nid).SetSource("xray").SetVia("direct").
		SetStatsKey(keys[0]).SetGeoKey("AU:nsw:sydney").SetCountry("AU").SetSubdivision("nsw").SetCity("sydney").SetCityName("悉尼").
		SetBucketAt(now).SetClientsMax(5).SetLastSeenAt(now).ExecX(ctx)
	// 场景 2：2 用户同城（DE / berlin）→ 必须拦截。
	for i := range 2 {
		s.Store.Ent.ClientGeoMinute.Create().SetGateID(gid).SetNodeID(nid).SetSource("xray").SetVia("direct").
			SetStatsKey(keys[i]).SetGeoKey("DE:be:berlin").SetCountry("DE").SetSubdivision("be").SetCity("berlin").SetCityName("柏林").
			SetBucketAt(now).SetClientsMax(1).SetLastSeenAt(now).ExecX(ctx)
	}
	// 场景 3：3 用户同城（JP / tokyo），无其他隐藏城市 → 放行并披露城市。
	for i := range 3 {
		s.Store.Ent.ClientGeoMinute.Create().SetGateID(gid).SetNodeID(nid).SetSource("xray").SetVia("direct").
			SetStatsKey(keys[i]).SetGeoKey("JP:13:tokyo").SetCountry("JP").SetSubdivision("13").SetCity("tokyo").SetCityName("东京").
			SetAsn(17676).SetOrg("SoftBank").SetBucketAt(now).SetClientsMax(2).SetLastSeenAt(now).ExecX(ctx)
	}
	// 场景 4：互补推算（US：la 有 3 人，nyc 有 1 人）→ 整国下沉为仅国家级聚合（清空 cities）。
	for i := range 3 {
		s.Store.Ent.ClientGeoMinute.Create().SetGateID(gid).SetNodeID(nid).SetSource("xray").SetVia("direct").
			SetStatsKey(keys[i]).SetGeoKey("US:ca:la").SetCountry("US").SetSubdivision("ca").SetCity("la").SetCityName("洛杉矶").
			SetBucketAt(now).SetClientsMax(1).SetLastSeenAt(now).ExecX(ctx)
	}
	s.Store.Ent.ClientGeoMinute.Create().SetGateID(gid).SetNodeID(nid).SetSource("xray").SetVia("direct").
		SetStatsKey(keys[3]).SetGeoKey("US:ny:nyc").SetCountry("US").SetSubdivision("ny").SetCity("nyc").SetCityName("纽约").
		SetBucketAt(now).SetClientsMax(1).SetLastSeenAt(now).ExecX(ctx)
	// 场景 5：无 StatsKey 的 sing-box 样本 → 排除并计入 excluded_unverifiable_nodes。
	s.Store.Ent.ClientGeoMinute.Create().SetGateID(gid).SetNodeID(nid).SetSource("sing-box").SetVia("direct").
		SetStatsKey("").SetGeoKey("SG:sg").SetCountry("SG").SetCity("sg").SetCityName("新加坡").
		SetBucketAt(now).SetClientsMax(10).SetLastSeenAt(now).ExecX(ctx)

	res, err := s.clientGeoSummary(ctx, "1h", 0)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(res)
	text := string(raw)
	for _, banned := range []string{"user_id", "link_id", "stats_key", "asn", "org", "carrier", "province", "colo"} {
		if strings.Contains(text, `"`+banned+`"`) {
			t.Fatalf("dsh summary leaked field %q: %s", banned, text)
		}
	}
	if res.ExcludedUnverifiableNodes != 1 || res.CitiesSuppressed < 2 {
		t.Fatalf("unexpected summary counters: %+v", res)
	}
	byCC := map[string]clientGeoCountryBucket{}
	for _, c := range res.Countries {
		byCC[c.Country] = c
	}
	if _, ok := byCC["AU"]; ok {
		t.Fatal("1 user with 5 devices must be suppressed")
	}
	if _, ok := byCC["DE"]; ok {
		t.Fatal("2 users must be suppressed")
	}
	if jp, ok := byCC["JP"]; !ok || len(jp.Cities) != 1 || jp.Cities[0].City != "东京" {
		t.Fatalf("JP 3-user city must be disclosed: %+v", jp)
	}
	if us, ok := byCC["US"]; !ok || len(us.Cities) != 0 {
		t.Fatalf("US complementary inference must collapse to country-only: %+v", us)
	}
}

func TestResolveCacheBounded(t *testing.T) {
	s1 := &Server{}
	s2 := &Server{}
	base := time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)
	for i := range resolveCacheMaxEntries + 50 {
		s1.resolveCache.put("h"+itoa(i)+".example.test", "1.1.1.1", base.Add(time.Duration(i)*time.Millisecond))
	}
	if got := s1.resolveCache.len(); got != resolveCacheMaxEntries {
		t.Fatalf("cache size = %d, want %d", got, resolveCacheMaxEntries)
	}
	if _, ok := s1.resolveCache.get("h0.example.test", base.Add(time.Second)); ok {
		t.Fatal("oldest entry should be evicted")
	}
	if _, ok := s1.resolveCache.get("h"+itoa(resolveCacheMaxEntries+49)+".example.test", base.Add(time.Second)); !ok {
		t.Fatal("newest entry should remain cached")
	}
	if _, ok := s1.resolveCache.get("h"+itoa(resolveCacheMaxEntries+49)+".example.test", base.Add(resolveCacheTTL+time.Minute)); ok {
		t.Fatal("expired entry must miss")
	}
	if s2.resolveCache.len() != 0 {
		t.Fatal("resolveCache must be isolated per Server instance")
	}
}

func TestDeleteUserAndArchiveCascadesClientGeo(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	gid := int(g.id)
	n := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": gid, "preset": "vless-reality", "skip_probe": true}, 200)
	nid := int(n["id"].(float64))
	ctx := context.Background()

	u := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "del@example.test", "all_nodes": true}, 200)
	uid := int(u["id"].(float64))
	l := s.Store.Ent.Link.Query().Where(link.UserIDEQ(uid)).FirstX(ctx)
	tag := "elt-del-1"
	s.Store.Ent.Link.UpdateOneID(l.ID).SetEdgeLinkTag(tag).ExecX(ctx)
	var uKey string
	for _, cr := range s.Store.Ent.Credential.Query().AllX(ctx) {
		if cr.NodeID == nid && cr.UserID != nil && *cr.UserID == uid && !cr.Internal && cr.ProbeParentID == nil {
			uKey = cr.StatsKey
			break
		}
	}
	now := time.Now().UTC().Truncate(time.Minute)
	s.Store.Ent.ClientGeoMinute.Create().SetGateID(gid).SetNodeID(nid).SetSource("xray").SetVia("direct").
		SetStatsKey(uKey).SetGeoKey("CN:bj").SetCountry("CN").SetBucketAt(now).SetClientsMax(1).SetLastSeenAt(now).ExecX(ctx)
	s.Store.Ent.ClientGeoMinute.Create().SetGateID(gid).SetNodeID(nid).SetSource("edgefront").SetVia("edge").
		SetLinkTag(tag).SetGeoKey("HK:hk").SetCountry("HK").SetBucketAt(now).SetClientsMax(1).SetLastSeenAt(now).ExecX(ctx)
	// 无归属节点样本保留给 archive 清理验证。
	s.Store.Ent.ClientGeoMinute.Create().SetGateID(gid).SetNodeID(nid).SetSource("sing-box").SetVia("direct").
		SetStatsKey("").SetGeoKey("JP:tyo").SetCountry("JP").SetBucketAt(now).SetClientsMax(1).SetLastSeenAt(now).ExecX(ctx)
	s.Store.Ent.ClientGeoMinute.Create().SetGateID(gid + 10).SetNodeID(nid + 10).SetSource("sing-box").SetVia("direct").
		SetStatsKey("").SetGeoKey("US:la").SetCountry("US").SetBucketAt(now).SetClientsMax(1).SetLastSeenAt(now).ExecX(ctx)

	mustJSON(t, admin, "DELETE", "/api/v1/admin/users/"+itoa(uid), nil, 204)
	if c := s.Store.Ent.ClientGeoMinute.Query().Where(clientgeominute.Or(clientgeominute.StatsKeyEQ(uKey), clientgeominute.LinkTagEQ(tag))).CountX(ctx); c != 0 {
		t.Fatalf("deleted user geo rows must be removed, got %d", c)
	}
	if c := s.Store.Ent.ClientGeoMinute.Query().Where(clientgeominute.GateIDEQ(gid)).CountX(ctx); c != 1 {
		t.Fatalf("node-scoped row must remain after user delete, got %d", c)
	}
	if err := s.purgeGateArchiveTx(ctx, gid); err != nil {
		t.Fatal(err)
	}
	if c := s.Store.Ent.ClientGeoMinute.Query().Where(clientgeominute.GateIDEQ(gid)).CountX(ctx); c != 0 {
		t.Fatalf("gate archive purge must delete gate geo rows, got %d", c)
	}
	if c := s.Store.Ent.ClientGeoMinute.Query().Where(clientgeominute.GateIDEQ(gid + 10)).CountX(ctx); c != 1 {
		t.Fatalf("other gate geo rows must remain, got %d", c)
	}
	_ = node.FieldID
}

func TestLiveGeoFirstFrame(t *testing.T) {
	var h liveHub
	wait := h.wait()
	t0 := time.Date(2026, 12, 22, 1, 0, 0, 0, time.UTC)
	h.ingestAt(1, contracts.LiveReport{
		At:          t0,
		GeoWindowMS: 2000,
		ClientGeo: []contracts.ClientGeoSample{{
			Source: contracts.ClientGeoSourceSingBox, Via: contracts.ClientGeoViaDirect,
			NodeID: 5, Geo: contracts.ClientGeoKey{Country: "JP", City: "tokyo"},
			Clients: 2, BytesKnown: true, Up: 1000, Down: 3000, LastSeen: t0,
		}},
	}, t0)
	select {
	case <-wait:
	default:
		t.Fatal("first frame with ClientGeo must notify subscribers")
	}
	samples, _ := h.geoSnapshot(1, t0.Add(time.Second))
	if len(samples) != 1 || samples[0].rate == nil || *samples[0].rate != 2000 {
		t.Fatalf("unexpected first-frame geo snapshot: %+v", samples)
	}
}

func TestLiveGeoTTLNoFlicker(t *testing.T) {
	var h liveHub
	t0 := time.Date(2026, 12, 22, 1, 0, 0, 0, time.UTC)
	// T=0 上报 Xray 样本。
	h.ingestAt(1, contracts.LiveReport{
		At:          t0,
		GeoWindowMS: 2000,
		ClientGeo: []contracts.ClientGeoSample{{
			Source: contracts.ClientGeoSourceXray, Via: contracts.ClientGeoViaDirect,
			NodeID: 5, StatsKey: "k1", Geo: contracts.ClientGeoKey{Country: "CN", City: "shanghai"},
			Clients: 1, BytesKnown: false, LastSeen: t0,
		}},
	}, t0)
	// T=2s、T=4s 空 ClientGeo 帧不应清空 Xray。
	h.ingestAt(1, contracts.LiveReport{At: t0.Add(2 * time.Second)}, t0.Add(2*time.Second))
	h.ingestAt(1, contracts.LiveReport{At: t0.Add(4 * time.Second)}, t0.Add(4*time.Second))
	if samples, _ := h.geoSnapshot(1, t0.Add(5*time.Second)); len(samples) != 1 {
		t.Fatalf("xray geo must persist across empty 2s frames, got %d", len(samples))
	}
	// T=16s 超过 15s TTL 后自然过期。
	if samples, _ := h.geoSnapshot(1, t0.Add(16*time.Second)); len(samples) != 0 {
		t.Fatalf("xray geo must expire after 15s TTL, got %d", len(samples))
	}
	// sing-box 10s TTL。
	t1 := t0.Add(20 * time.Second)
	h.ingestAt(1, contracts.LiveReport{
		At: t1, GeoWindowMS: 2000,
		ClientGeo: []contracts.ClientGeoSample{{
			Source: contracts.ClientGeoSourceSingBox, Via: contracts.ClientGeoViaDirect,
			NodeID: 5, Geo: contracts.ClientGeoKey{Country: "US"}, Clients: 1, LastSeen: t1,
		}},
	}, t1)
	if samples, _ := h.geoSnapshot(1, t1.Add(9*time.Second)); len(samples) != 1 {
		t.Fatal("sing-box geo must stay alive before 10s")
	}
	if samples, _ := h.geoSnapshot(1, t1.Add(11*time.Second)); len(samples) != 0 {
		t.Fatal("sing-box geo must expire after 10s")
	}
}

func TestLiveReplayGeoOnce(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	g.serveActions(t, s, nil)
	gid := int(g.id)
	s.GeoDB = fakeGeo{}
	n := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": gid, "preset": "vless-reality", "skip_probe": true}, 200)
	nid := int(n["id"].(float64))

	t0 := time.Now().UTC().Add(-10 * time.Second)
	for i := range 5 {
		ts := t0.Add(time.Duration(i*2) * time.Second)
		rep := contracts.LiveReport{At: ts}
		if i == 4 {
			rep.GeoWindowMS = 2000
			rep.ClientGeo = []contracts.ClientGeoSample{{
				Source: contracts.ClientGeoSourceSingBox, Via: contracts.ClientGeoViaDirect,
				NodeID: int64(nid), Geo: contracts.ClientGeoKey{Country: "JP", City: "tokyo"},
				Clients: 2, BytesKnown: true, Up: 1000, Down: 1000, LastSeen: ts,
			}}
		}
		s.live.ingestAt(gid, rep, ts)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	req := httptest.NewRequest("GET", "https://example.com/api/v1/admin/linkmap/live", nil).WithContext(ctx)
	req.AddCookie(admin.cookie)
	w := httptest.NewRecorder()
	admin.router.ServeHTTP(w, req)

	var events []liveEvent
	sc := bufio.NewScanner(strings.NewReader(w.Body.String()))
	curEvent := ""
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "event: ") {
			curEvent = strings.TrimPrefix(line, "event: ")
		} else if strings.HasPrefix(line, "data: ") && curEvent == "frame" {
			var ev liveEvent
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &ev); err == nil {
				events = append(events, ev)
			}
		}
	}
	if len(events) != 4 {
		t.Fatalf("expected 4 replay frames, got %d body=%s", len(events), w.Body.String())
	}
	for i := range 3 {
		if len(events[i].Places) != 0 || len(events[i].Coverage) != 0 {
			t.Fatalf("historical replay frame %d must not carry geo: %+v", i, events[i])
		}
	}
	if len(events[3].Places) != 1 {
		t.Fatalf("last replay frame must carry places once, got %+v", events[3])
	}
	_ = geoip.Status{}
}

func TestAgentLiveTruncatedXrayGeo(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	gid := int(g.id)
	s.GeoDB = fakeGeo{}
	n := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": gid, "preset": "vless-reality", "skip_probe": true}, 200)
	nid := int(n["id"].(float64))
	uRes := mustJSON(t, admin, "POST", "/api/v1/admin/users", map[string]any{"email": "trunc@example.test", "all_nodes": true}, 200)
	alice := login(t, s, "trunc@example.test", uRes["password"].(string))
	cfg := g.config(0)
	var uKey string
	for _, cr := range cfg.Credentials {
		if cr.InboundID == int64(nid) && cr.UserKey != "internal" {
			uKey = cr.StatsKey
			break
		}
	}
	if uKey == "" {
		t.Fatal("missing credential")
	}

	t0 := time.Now().UTC().Add(-2 * time.Second).Truncate(time.Second)
	if code, body := g.call("POST", "/api/v1/agent/live", contracts.LiveReport{
		At: t0, NetRx: u64p(0), NetTx: u64p(0),
		Users: []contracts.MeterSample{{StatsKey: uKey, Down: 0}},
	}); code != 204 {
		t.Fatalf("baseline live = %d %s", code, body)
	}

	// /agent/client-geo 即便 Truncated=true 也必须拒绝空 StatsKey 的 xray 样本。
	if code, body := g.call("POST", "/api/v1/agent/client-geo", contracts.ClientGeoBatch{
		GateID: int64(gid), SentAt: t0.Add(2 * time.Second), WindowMS: 30000, Truncated: true,
		Samples: []contracts.ClientGeoSample{{
			Source: contracts.ClientGeoSourceXray, Via: contracts.ClientGeoViaDirect,
			NodeID: int64(nid), StatsKey: "", Geo: contracts.ClientGeoKey{Country: "US"},
			Clients: 4, BytesKnown: false, LastSeen: t0.Add(2 * time.Second),
		}},
	}); code != 400 {
		t.Fatalf("client-geo truncated xray empty stats_key = %d %s, want 400", code, body)
	}

	// /agent/live 未置 GeoTruncated 时，空 StatsKey 的 xray 样本被丢弃但速率照常入库。
	if code, body := g.call("POST", "/api/v1/agent/live", contracts.LiveReport{
		At: t0.Add(2 * time.Second), NetRx: u64p(2000), NetTx: u64p(1000),
		Users:       []contracts.MeterSample{{StatsKey: uKey, Down: 1000}},
		GeoWindowMS: 2000, GeoTruncated: false,
		ClientGeo: []contracts.ClientGeoSample{{
			Source: contracts.ClientGeoSourceXray, Via: contracts.ClientGeoViaDirect,
			NodeID: int64(nid), StatsKey: "", Geo: contracts.ClientGeoKey{Country: "DE"},
			Clients: 2, BytesKnown: false, LastSeen: t0.Add(2 * time.Second),
		}},
	}); code != 204 {
		t.Fatalf("non-truncated xray empty stats_key live = %d %s, want 204", code, body)
	}
	if gs, _ := s.live.geoSnapshot(gid, time.Now().UTC()); len(gs) != 0 {
		t.Fatalf("non-truncated xray empty stats_key must be dropped, got %+v", gs)
	}

	// /agent/live 置 GeoTruncated=true（foldClientGeoLevel2 产物）应放行并入库为节点级样本。
	if code, body := g.call("POST", "/api/v1/agent/live", contracts.LiveReport{
		At: t0.Add(4 * time.Second), NetRx: u64p(6000), NetTx: u64p(3000),
		Users:       []contracts.MeterSample{{StatsKey: uKey, Down: 5000}},
		GeoWindowMS: 2000, GeoTruncated: true,
		ClientGeo: []contracts.ClientGeoSample{{
			Source: contracts.ClientGeoSourceXray, Via: contracts.ClientGeoViaDirect,
			NodeID: int64(nid), StatsKey: "", Geo: contracts.ClientGeoKey{Country: "US"},
			Clients: 7, BytesKnown: false, LastSeen: t0.Add(4 * time.Second),
		}},
	}); code != 204 {
		t.Fatalf("truncated xray live = %d %s, want 204", code, body)
	}
	frames := s.live.frames(gid, time.Time{})
	if len(frames) != 2 || frames[1].Keys[uKey].Down != 2000 {
		t.Fatalf("rates must be ingested on truncated frame: %+v", frames)
	}

	// 管理员可见为 node 级样本（link_id/user_id = null）。
	adminMap := mustJSON(t, admin, "GET", "/api/v1/admin/linkmap?range=live", nil, 200)
	places, _ := adminMap["client_places"].([]any)
	if len(places) != 1 {
		t.Fatalf("admin places = %v, want 1", adminMap["client_places"])
	}
	p := places[0].(map[string]any)
	if p["scope"] != "node" || p["link_id"] != nil || p["user_id"] != nil || p["country"] != "US" || p["rate_split"] != "unsplit" {
		t.Fatalf("unexpected truncated xray admin place: %v", p)
	}

	// 普通用户必须完全不可见。
	userMap := mustJSON(t, alice, "GET", "/api/v1/me/linkmap?range=live", nil, 200)
	if up, _ := userMap["client_places"].([]any); len(up) != 0 {
		t.Fatalf("user must not see truncated node-scoped xray geo: %v", up)
	}

	// dsh summary 同样排除无归属 xray 样本（若进入分钟表也计为 unverifiable）。
	ctx := context.Background()
	s.Store.Ent.ClientGeoMinute.Create().SetGateID(gid).SetNodeID(nid).SetSource("xray").SetVia("direct").
		SetStatsKey("").SetGeoKey("US").SetCountry("US").SetBucketAt(t0.Truncate(time.Minute)).
		SetClientsMax(7).SetBytesKnown(false).SetLastSeenAt(t0).ExecX(ctx)
	sum, err := s.clientGeoSummary(ctx, "1h", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(sum.Countries) != 0 || sum.ExcludedUnverifiableNodes != 1 {
		t.Fatalf("dsh summary must exclude empty-stats_key xray sample: %+v", sum)
	}
}

func TestAgentLiveBadGeoKeepsRates(t *testing.T) {
	parallelTest(t)
	s, admin, g := setupGate(t)
	gid := int(g.id)
	n := mustJSON(t, admin, "POST", "/api/v1/admin/nodes", map[string]any{"gate_id": gid, "preset": "vless-reality", "skip_probe": true}, 200)
	nid := int(n["id"].(float64))
	cfg := g.config(0)
	var uKey string
	for _, cr := range cfg.Credentials {
		if cr.InboundID == int64(nid) && cr.UserKey != "internal" {
			uKey = cr.StatsKey
			break
		}
	}
	if uKey == "" {
		t.Fatal("missing credential")
	}

	t0 := time.Now().UTC().Add(-2 * time.Second).Truncate(time.Second)
	if code, body := g.call("POST", "/api/v1/agent/live", contracts.LiveReport{
		At: t0, NetRx: u64p(0), NetTx: u64p(0),
		Users: []contracts.MeterSample{{StatsKey: uKey, Down: 0}},
	}); code != 204 {
		t.Fatalf("baseline live = %d %s", code, body)
	}

	// 含 IP 字面量的 geo 被丢弃、速率仍入库、返回 204、写脱 IP 审计记录。
	injectedIP := "203.0.113.42"
	if code, body := g.call("POST", "/api/v1/agent/live", contracts.LiveReport{
		At: t0.Add(2 * time.Second), NetRx: u64p(4000), NetTx: u64p(2000),
		Users:       []contracts.MeterSample{{StatsKey: uKey, Down: 2400}},
		GeoWindowMS: 2000,
		ClientGeo: []contracts.ClientGeoSample{{
			Source: contracts.ClientGeoSourceSingBox, Via: contracts.ClientGeoViaDirect,
			NodeID: int64(nid), Geo: contracts.ClientGeoKey{Country: "US", City: injectedIP},
			Clients: 1, LastSeen: t0.Add(2 * time.Second),
		}},
		GeoCoverage: []contracts.ClientGeoCoverage{{
			Source: contracts.ClientGeoSourceSingBox, NodeID: int64(nid), Status: contracts.ClientGeoCoverageSupported,
		}},
	}); code != 204 {
		t.Fatalf("bad geo live = %d %s, want 204", code, body)
	}
	frames := s.live.frames(gid, time.Time{})
	if len(frames) != 1 || frames[0].Keys[uKey].Down != 1200 || frames[0].Net == nil || frames[0].Net.Down != 2000 {
		t.Fatalf("rates must survive bad geo: %+v", frames)
	}
	if gs, cov := s.live.geoSnapshot(gid, time.Now().UTC()); len(gs) != 0 || len(cov) != 0 {
		t.Fatalf("bad live geo and its coverage must be dropped: gs=%+v cov=%+v", gs, cov)
	}
	ctx := context.Background()
	audits, err := s.Store.Ent.Audit.Query().Where(audit.ActionEQ("client_geo.rejected")).All(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(audits) != 1 || audits[0].Detail["error_code"] != "invalid_client_geo_key" {
		t.Fatalf("expected client_geo.rejected audit, got %+v", audits)
	}
	rawAudit, _ := json.Marshal(audits[0].Detail)
	if strings.Contains(string(rawAudit), injectedIP) {
		t.Fatalf("audit detail leaked IP literal: %s", string(rawAudit))
	}
}
