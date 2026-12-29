package center

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/shusfun/weir/internal/store/ent"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/packages/contracts"
)

// 托管商关键词表（与 internal/gate/host_bench.go 保持同逻辑，Gate 不能依赖 center）。
var hostingOrgKeywords = []string{
	"amazon", "aws", "google", "microsoft", "azure", "digitalocean", "linode", "akamai",
	"vultr", "ovh", "hetzner", "oracle", "alibaba", "aliyun", "tencent", "choopa",
	"leaseweb", "contabo", "bandwagon", "it7", "dmit", "racknerd", "colocrossing",
	"cloudflare", "m247", "datacamp", "hostinger", "kamatera", "zenlayer", "psychz",
	"multacom", "cogent", "equinix", "gcore", "packethub", "quadranet", "sharktech",
	"buyvm", "frantech", "upcloud", "scaleway", "ionos", "fastly", "bunny",
}

// classifyIPType 按本地 GeoIP 的 ASN / Org 判断 IP 类型与风险等级。
func classifyIPType(asn uint, org string, known bool) (typ, risk string) {
	if !known || (asn == 0 && strings.TrimSpace(org) == "") {
		return "unknown", "unknown"
	}
	lower := strings.ToLower(org)
	for _, kw := range hostingOrgKeywords {
		if strings.Contains(lower, kw) {
			return "hosting", "medium"
		}
	}
	return "isp", "low"
}

func (s *Server) runGateBenchmark(c *gin.Context) {
	g, ok := s.gateParam(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	if !gateOnline(g) {
		failure(c, 409, "gate_offline")
		return
	}
	supported, err := s.gateSupportsTask(ctx, g, contracts.ActionHostBench)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	if !supported {
		failure(c, 409, "gate_upgrade_required")
		return
	}
	targets, err := s.gateBenchmarkTargets(ctx, g.ID)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	task := contracts.HostBenchTask{
		MaxBytes: contracts.HostBenchMaxBytes,
		Seconds:  contracts.HostBenchMaxSeconds,
		Targets:  targets,
	}
	taskMap, encErr := toMap(task)
	if encErr != nil {
		failInternal(c, 500, "encode_failed", encErr)
		return
	}
	res, err := s.gateProbe(ctx, g, contracts.ActionHostBench, taskMap, 25*time.Second)
	if err != nil {
		if errors.Is(err, errGateOffline) {
			failure(c, 409, "gate_offline")
			return
		}
		if errors.Is(err, errNoWorker) {
			failure(c, 409, "gate_upgrade_required")
			return
		}
		failDetail(c, 502, "benchmark_failed", err.Error(), nil)
		return
	}
	var bench contracts.GateBenchmark
	raw, err := json.Marshal(res)
	if err != nil {
		failDetail(c, 502, "benchmark_invalid_result", err.Error(), nil)
		return
	}
	if err := json.Unmarshal(raw, &bench); err != nil {
		failDetail(c, 502, "benchmark_invalid_result", err.Error(), nil)
		return
	}
	bench.GateID = g.ID
	bench.MeasuredAt = time.Now().UTC()
	if bench.ExitRTTs == nil {
		bench.ExitRTTs = []contracts.ExitRTT{}
	}
	// Gate 侧未同步本地 ASN 库时，中心用已缓存的 DB-IP ASN 库补全该 VPS 公网 IP 的纯净度归类。
	if (bench.IPPurity == nil || bench.IPPurity.Risk == "" || bench.IPPurity.Risk == "unknown") && s.geoDB() != nil && s.geoDB().Status().Ready {
		if ip := strings.Trim(strings.TrimSpace(g.PublicHost), "[]"); net.ParseIP(ip) != nil {
			if loc, known := s.geoDB().Lookup(ip); known {
				typ, risk := classifyIPType(loc.ASN, loc.Org, true)
				if bench.IPPurity == nil {
					bench.IPPurity = &contracts.IPPurity{}
				}
				bench.IPPurity.Type = typ
				bench.IPPurity.Risk = risk
			}
		}
	}
	if err := s.saveGateBenchmark(ctx, bench); err != nil {
		failInternal(c, 500, "save_failed", err)
		return
	}
	s.audit(c, "gate.benchmark", "gate:"+itoa(g.ID), "ok")
	c.JSON(200, bench)
}

func (s *Server) getGateBenchmark(c *gin.Context) {
	g, ok := s.gateParam(c)
	if !ok {
		return
	}
	b, err := s.cachedGateBenchmark(c.Request.Context(), g.ID)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	if b == nil {
		c.JSON(200, gin.H{"measured": false})
		return
	}
	c.JSON(200, b)
}

func (s *Server) gateBenchmarkTargets(ctx context.Context, gid int) ([]contracts.HostBenchTarget, error) {
	used, err := s.exitsUsedOnGate(ctx, gid)
	if err != nil {
		return nil, err
	}
	if len(used) == 0 {
		return nil, nil
	}
	ids := make([]int, 0, len(used))
	for id := range used {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	exits, err := s.Store.Ent.Exit.Query().
		Where(entexit.IDIn(ids...), entexit.EnabledEQ(true)).
		Order(ent.Asc(entexit.FieldID)).
		All(ctx)
	if err != nil {
		return nil, err
	}
	targets := make([]contracts.HostBenchTarget, 0, min(len(exits), contracts.HostBenchMaxTargets))
	for _, e := range exits {
		if len(targets) >= contracts.HostBenchMaxTargets {
			break
		}
		if e.Kind != entexit.KindSocks5 && e.Kind != entexit.KindHTTP && e.Kind != entexit.KindHTTPS && e.Kind != entexit.KindLink {
			continue
		}
		if !validHostPort(e.Address, e.Port) {
			continue
		}
		host := strings.Trim(strings.TrimSpace(e.Address), "[]")
		targets = append(targets, contracts.HostBenchTarget{
			ExitID: e.ID,
			Label:  firstNonEmpty(e.Remark, e.Tag, "exit-"+itoa(e.ID)),
			Addr:   net.JoinHostPort(host, strconv.Itoa(e.Port)),
		})
	}
	return targets, nil
}

// probeExitPurity 的出口编号取路由参数 :eid（与既有 /exits/:eid 路由一致）。
func (s *Server) probeExitPurity(c *gin.Context) {
	e, ok := s.exitParam(c, true)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	spec, err := s.exitSpec(e)
	if err != nil {
		failInternal(c, 500, "decrypt_failed", err)
		return
	}
	if spec.Kind == "freedom" || spec.Kind == "blackhole" {
		failure(c, 400, "probe_unsupported")
		return
	}
	g, err := s.pickPurityProbeGate(ctx, e)
	if err != nil {
		if errors.Is(err, errGateOffline) {
			failure(c, 409, "gate_offline")
			return
		}
		failInternal(c, 503, "query_failed", err)
		return
	}
	ctx = withAIProbe(ctx)
	probe, err := s.verifyExitOnGate(ctx, g, e.ID, e.OwnerUserID, spec, true, true, "")
	if err != nil {
		if errors.Is(err, errGateOffline) {
			failure(c, 409, "gate_offline")
			return
		}
		failDetail(c, 502, "purity_probe_failed", err.Error(), nil)
		return
	}
	typ, risk := "unknown", "unknown"
	if probe != nil && probe.ExitIP != "" {
		if probe.Place != nil && probe.Place.Known {
			typ, risk = classifyIPType(probe.Place.ASN, probe.Place.Org, true)
		} else if db := s.geoDB(); db != nil && db.Status().Ready {
			loc, known := db.Lookup(probe.ExitIP)
			typ, risk = classifyIPType(loc.ASN, loc.Org, known)
		}
	}
	aiStatus := func(provider string) string {
		if probe == nil {
			return contracts.AIProbeUnknown
		}
		st := probe.AI[provider]
		if !contracts.ValidAIProbeStatus(st) {
			return contracts.AIProbeUnknown
		}
		return st
	}
	openaiStatus := aiStatus(contracts.AIProviderOpenAI)
	claudeStatus := aiStatus(contracts.AIProviderAnthropic)
	googleStatus := aiStatus(contracts.AIProviderGoogle)
	purity := contracts.ExitPurity{
		OK:           probe != nil && probe.OK,
		ExitID:       e.ID,
		MeasuredAt:   time.Now().UTC(),
		Risk:         risk,
		Type:         typ,
		OpenAIStatus: openaiStatus,
		OpenAIOK:     contracts.AIProbeOK(openaiStatus),
		ClaudeStatus: claudeStatus,
		ClaudeOK:     contracts.AIProbeOK(claudeStatus),
		GoogleStatus: googleStatus,
		GoogleOK:     contracts.AIProbeOK(googleStatus),
	}
	if openaiStatus == contracts.AIProbeUnknown && claudeStatus == contracts.AIProbeUnknown && googleStatus == contracts.AIProbeUnknown {
		purity.Errors = []string{"VPS 未返回 AI 连通结果，可能需要升级 Gate"}
	}
	if probe != nil {
		purity.UDPOK = probe.UDP
	}
	if err := s.saveExitPurity(ctx, purity); err != nil {
		failInternal(c, 500, "save_failed", err)
		return
	}
	s.audit(c, "exit.purity", exitOwner(e.ID), "ok")
	c.JSON(200, purity)
}

func (s *Server) pickPurityProbeGate(ctx context.Context, e *ent.Exit) (*ent.Gate, error) {
	tryID := func(id int) (*ent.Gate, bool, error) {
		g, err := s.Store.Ent.Gate.Get(ctx, id)
		if ent.IsNotFound(err) {
			return nil, false, nil
		}
		if err != nil {
			return nil, false, err
		}
		if g.Status != gate.StatusActive || !gateOnline(g) || checkExitPinPolicy(e, g.ID) != nil {
			return nil, false, nil
		}
		return g, true, nil
	}
	if e.GateID != nil && *e.GateID > 0 {
		if g, ok, err := tryID(*e.GateID); err != nil || ok {
			return g, err
		}
	}
	if e.PinnedGateID != nil && *e.PinnedGateID > 0 {
		if g, ok, err := tryID(*e.PinnedGateID); err != nil || ok {
			return g, err
		}
	}
	gates, err := s.Store.Ent.Gate.Query().
		Where(gate.StatusEQ(gate.StatusActive)).
		Order(ent.Asc(gate.FieldID)).
		All(ctx)
	if err != nil {
		return nil, err
	}
	for _, g := range gates {
		if gateOnline(g) && checkExitPinPolicy(e, g.ID) == nil {
			return g, nil
		}
	}
	return nil, errGateOffline
}

func (s *Server) saveGateBenchmark(ctx context.Context, b contracts.GateBenchmark) error {
	return s.updateResource(ctx, contracts.ResourceKindGateBenchmark, itoa(b.GateID), func(map[string]any) (map[string]any, error) {
		return toMap(b)
	})
}

func (s *Server) saveExitPurity(ctx context.Context, p contracts.ExitPurity) error {
	return s.updateResource(ctx, contracts.ResourceKindExitPurity, itoa(p.ExitID), func(map[string]any) (map[string]any, error) {
		return toMap(p)
	})
}

// cachedGateBenchmark 读最近一次基准体检；没测过返回 nil, nil。资产画像与接口共用。
func (s *Server) cachedGateBenchmark(ctx context.Context, gateID int) (*contracts.GateBenchmark, error) {
	row, err := s.Store.Ent.Resource.Query().
		Where(resource.KindEQ(contracts.ResourceKindGateBenchmark), resource.KeyEQ(itoa(gateID))).
		Only(ctx)
	if ent.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(row.Data)
	if err != nil {
		return nil, err
	}
	var out contracts.GateBenchmark
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// cachedExitPurity 读最近一次出口纯净度；没测过返回 nil, nil。
func (s *Server) cachedExitPurity(ctx context.Context, exitID int) (*contracts.ExitPurity, error) {
	row, err := s.Store.Ent.Resource.Query().
		Where(resource.KindEQ(contracts.ResourceKindExitPurity), resource.KeyEQ(itoa(exitID))).
		Only(ctx)
	if ent.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(row.Data)
	if err != nil {
		return nil, err
	}
	var out contracts.ExitPurity
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
