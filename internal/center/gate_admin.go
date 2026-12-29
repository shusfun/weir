package center

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/buildinfo"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/certificate"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/gatedailyrollup"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/internal/store/ent/ratehourlyrollup"
	"github.com/shusfun/weir/internal/store/ent/ratesample"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/internal/store/ent/sample"
	"github.com/shusfun/weir/packages/contracts"
	"github.com/shusfun/weir/packages/laya"
)

func (s *Server) gateAdminRoutes(admin *gin.RouterGroup) {
	admin.GET("/center/local-gate", s.getLocalGate)
	admin.GET("/center/operations/:operation", s.getHostOperation)
	admin.POST("/center/local-gate/preview", s.previewLocalGate)
	admin.POST("/center/local-gate/:id/confirm", s.confirmLocalGate)
	admin.GET("/gates", s.listGates)
	admin.GET("/gates/restart-window", s.getRestartWindowSettings)
	admin.PUT("/gates/restart-window", s.putRestartWindowSettings)
	admin.POST("/gates/invite", s.inviteGate)
	admin.GET("/gates/pairing/:digest", s.pairingStatus)
	admin.GET("/gates/:id", s.getGate)
	admin.GET("/gates/:id/topology", s.gateTopology)
	admin.PATCH("/gates/:id", s.updateGate)
	admin.POST("/gates/:id/renew", s.renewGate)
	admin.POST("/gates/:id/revoke", s.revokeGate)
	admin.POST("/gates/:id/delete-preview", s.previewGateDeletion)
	admin.DELETE("/gates/:id", s.deleteGate)
	admin.GET("/gates/:id/traffic", s.getGateTraffic)
	admin.PUT("/gates/:id/traffic", s.putGateTraffic)
	admin.POST("/gates/:id/update", s.updateGateRelease)
	admin.POST("/gates/:id/restart-window/apply-now", s.applyNowRestartWindow)
	admin.GET("/gates/:id/config", s.previewGateConfig)
	admin.GET("/gates/:id/check-port", s.checkGatePort)
	admin.GET("/gate-archives", s.listGateArchivesHandler)
	admin.GET("/gate-archives/:id", s.getGateArchiveHandler)
	admin.DELETE("/gate-archives/:id", s.deleteGateArchiveHandler)
	admin.DELETE("/gate-archives", s.deleteAllGateArchivesHandler)
	admin.GET("/assets/summary", s.assetSummaryHandler)
}

// gateView 区分「已生效 / 待生效 / 失败 / 离线」，离线以 90 秒未收到心跳为准。
func (s *Server) gateView(g *ent.Gate) gin.H {
	online := gateOnline(g)
	state := "applied"
	switch {
	case g.Status == gate.StatusRevoked:
		state = "revoked"
	case g.FailedRevision >= g.ConfigRevision:
		state = "failed"
	case g.AppliedRevision < g.ConfigRevision:
		state = "pending"
	}
	view := gin.H{
		"object_state": gateObjectState(g),
		"id":           g.ID, "name": g.Name, "role": contracts.EffectiveGateRole(string(g.Role)), "status": g.Status, "online": online, "last_seen_at": g.LastSeenAt,
		"public_host": g.PublicHost, "version": g.Version, "hostname": g.Hostname, "arch": g.Arch,
		"config_revision": g.ConfigRevision, "applied_revision": g.AppliedRevision, "state": state,
		"last_error": g.LastError, "kernels_running": g.KernelsRunning, "kernel_pins": g.KernelPins,
		"listening_ports": g.ListeningPorts, "host": g.Host, "created_at": g.CreatedAt,
		"xray_stats_port": g.XrayStatsPort, "singbox_stats_port": g.SingboxStatsPort, "panel": g.Panel,
		"firewall": g.Firewall, "public_host_hint": s.publicHostHint(g), "colocated": colocated(g),
		// center_version：页面据此标出没跟上中心版本的 VPS；self_update 是它自更新的进度或失败原因
		// （version / state / done / total / source / error / at，见 contracts.SelfUpdateStatus）
		"center_version": buildinfo.Version, "self_update": g.SelfUpdate,
	}
	applyExpiryViewFields(view, g.ExpiresAt, time.Now())
	return view
}

func (s *Server) gateParam(c *gin.Context) (*ent.Gate, bool) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		failure(c, 400, "invalid_id")
		return nil, false
	}
	g, err := s.Store.Ent.Gate.Get(c.Request.Context(), id)
	if err != nil {
		failure(c, 404, "gate_not_found")
		return nil, false
	}
	return g, true
}

func (s *Server) gateLayaSummaries(ctx context.Context, gates []*ent.Gate) map[int]gin.H {
	out := make(map[int]gin.H, len(gates))
	configured, _, cfgErr := s.readLayaSettings(ctx)
	now := time.Now()
	hasColocated := false
	for _, g := range gates {
		if colocated(g) {
			hasColocated = true
			break
		}
	}
	centerDeployed, centerStopped, centerVersion := false, false, ""
	if hasColocated {
		if doc, err := s.layaHostDeployment(); err == nil {
			centerVersion = doc.Version
			probeCtx, cancel := context.WithTimeout(ctx, 600*time.Millisecond)
			st, callErr := s.layaHostCall(probeCtx, doc, "status")
			cancel()
			if callErr == nil && st.Status.State == laya.StateRunning {
				centerDeployed = true
			} else if callErr == nil {
				centerStopped = true
			}
		}
	}
	for _, g := range gates {
		deployed, active, stopped, version := false, false, false, ""
		if colocated(g) {
			deployed, stopped, version = centerDeployed, centerStopped, centerVersion
			active = cfgErr == nil && configured.Enabled && configured.Mode != "gate"
		} else if gateOnline(g) {
			obs, obsErr := s.gateLayaObservation(ctx, g.ID)
			if obsErr == nil && freshObservation(obs.ObservedAt, now, 2*time.Minute) {
				version = firstNonEmpty(obs.Version, obs.DeploymentVersion)
				if obs.State == "available" {
					deployed = true
				} else if obs.DeploymentVersion != "" || obs.ImageDigest != "" {
					stopped = true
				}
			}
			active = cfgErr == nil && configured.Enabled && configured.Mode == "gate" && configured.GateID == g.ID
		}
		state := "none"
		switch {
		case deployed && active:
			state = "active"
		case deployed:
			state = "idle"
		case stopped:
			state = "stopped"
		}
		out[g.ID] = gin.H{"state": state, "deployed": deployed, "active": active, "version": version}
	}
	return out
}

func (s *Server) readGateTrafficBatch(ctx context.Context, gates []*ent.Gate) (map[int]gateTrafficSettings, map[int]gateNetworkUsage, error) {
	settingsByGate := make(map[int]gateTrafficSettings, len(gates))
	usageByGate := make(map[int]gateNetworkUsage, len(gates))
	for _, g := range gates {
		settingsByGate[g.ID] = gateTrafficSettings{Mode: "sum", ResetDay: 1}
	}
	if len(gates) == 0 {
		return settingsByGate, usageByGate, nil
	}
	rows, err := s.Store.Ent.Resource.Query().
		Where(resource.KindIn(gateTrafficConfigKind, gateTrafficKind)).
		All(ctx)
	if err != nil {
		return nil, nil, err
	}
	for _, row := range rows {
		gid := row.OwnerID
		if gid == 0 {
			gid, _ = strconv.Atoi(row.Key)
		}
		if _, ok := settingsByGate[gid]; !ok {
			continue
		}
		switch row.Kind {
		case gateTrafficConfigKind:
			st := settingsByGate[gid]
			if err := decodeResource(row, &st); err != nil {
				return nil, nil, err
			}
			settingsByGate[gid] = st
		case gateTrafficKind:
			var us gateNetworkUsage
			if err := decodeResource(row, &us); err != nil {
				return nil, nil, err
			}
			usageByGate[gid] = us
		}
	}
	return settingsByGate, usageByGate, nil
}

func (s *Server) enrichGateViews(ctx context.Context, items []*ent.Gate, views []gin.H, settingsByGate map[int]gateTrafficSettings, usageByGate map[int]gateNetworkUsage, trafficErr error, now time.Time) {
	if len(items) == 0 {
		return
	}
	gateIDs := make([]int, 0, len(items))
	gateSet := make(map[int]bool, len(items))
	for _, g := range items {
		gateIDs = append(gateIDs, g.ID)
		gateSet[g.ID] = true
	}

	nowUTC := now.UTC()
	today := time.Date(nowUTC.Year(), nowUTC.Month(), nowUTC.Day(), 0, 0, 0, 0, time.UTC)
	from7d := today.AddDate(0, 0, -6).Format("2006-01-02")
	from30d := today.AddDate(0, 0, -29).Format("2006-01-02")
	from90d := today.AddDate(0, 0, -89).Format("2006-01-02")

	// 1. 24h 直连 P90 速率与 24h 活跃用户（RateSample + 24h Sample + 7d dailyUsage）
	ratesByGate := map[int][]float64{}
	activeUsers24h := map[int]map[int]bool{}
	hasRateUsers24h := map[int]bool{}
	addActiveUser := func(gid, uid int) {
		if gid <= 0 || uid <= 0 {
			return
		}
		if activeUsers24h[gid] == nil {
			activeUsers24h[gid] = map[int]bool{}
		}
		activeUsers24h[gid][uid] = true
	}
	nodeToGate := map[int]int{}
	if ns, err := s.Store.Ent.Node.Query().Where(node.GateIDIn(gateIDs...)).Select(node.FieldID, node.FieldGateID).All(ctx); err == nil {
		nodeIDs := make([]int, 0, len(ns))
		for _, n := range ns {
			nodeToGate[n.ID] = n.GateID
			nodeIDs = append(nodeIDs, n.ID)
		}
		if len(nodeIDs) > 0 {
			if rateRows, rErr := s.Store.Ent.RateSample.Query().
				Where(ratesample.NodeIDIn(nodeIDs...), ratesample.ChainIDEQ(0), ratesample.AtGTE(nowUTC.Add(-rateWindow)), ratesample.AtLT(minuteOf(nowUTC))).
				All(ctx); rErr == nil {
				for _, r := range rateRows {
					gid := nodeToGate[r.NodeID]
					if r.Bytes > 0 {
						addActiveUser(gid, r.UserID)
						hasRateUsers24h[gid] = true
					}
					if r.Bytes >= rateMinMinuteBytes && r.Seconds > 0 {
						ratesByGate[gid] = append(ratesByGate[gid], rowRate(r))
					}
				}
			}
		}
	}
	var fallbackRateGates []int
	for _, gid := range gateIDs {
		if len(ratesByGate[gid]) == 0 {
			fallbackRateGates = append(fallbackRateGates, gid)
		}
	}
	if len(fallbackRateGates) > 0 {
		if hrRows, hrErr := s.Store.Ent.RateHourlyRollup.Query().
			Where(ratehourlyrollup.GateIDIn(fallbackRateGates...), ratehourlyrollup.ChainIDEQ(0), ratehourlyrollup.BucketAtGTE(nowUTC.Add(-rateWindow))).
			All(ctx); hrErr == nil {
			for _, r := range hrRows {
				if r.P90Bps != nil && *r.P90Bps > 0 {
					ratesByGate[r.GateID] = append(ratesByGate[r.GateID], *r.P90Bps)
				}
			}
		}
	}

	// 2. 24h / 7d 代理流量
	sampleTraffic24h := map[int]int64{}
	hasSampleTraffic24h := map[int]bool{}
	if sampleRows, sErr := s.Store.Ent.Sample.Query().
		Where(sample.ScopeEQ(sample.ScopeGate), sample.SubjectIDIn(gateIDs...), sample.AtGTE(nowUTC.Add(-24*time.Hour))).
		All(ctx); sErr == nil {
		for _, r := range sampleRows {
			if r.Traffic > 0 {
				sampleTraffic24h[r.SubjectID] += r.Traffic
				hasSampleTraffic24h[r.SubjectID] = true
			}
		}
	}
	traffic7d := map[int]int64{}
	has7d := map[int]bool{}
	hasDaily24h := map[int]bool{}
	if dailyRows, dErr := s.Store.Ent.Resource.Query().
		Where(resource.KindEQ(dailyUsageKind), resource.KeyGTE(from7d+":")).
		All(ctx); dErr == nil {
		cutoff24h := nowUTC.Add(-24 * time.Hour)
		for _, row := range dailyRows {
			var v dailyUsage
			if decodeResource(row, &v) != nil || !gateSet[v.GateID] {
				continue
			}
			traffic7d[v.GateID] += v.Bytes
			has7d[v.GateID] = true
			if !v.ObservedAt.IsZero() && !v.ObservedAt.Before(cutoff24h) {
				hasDaily24h[v.GateID] = true
				if v.Bytes > 0 {
					addActiveUser(v.GateID, v.UserID)
				}
			}
		}
	}

	// 3. 7d / 30d / 90d 在线率
	type uptimeAcc struct {
		sum7, sum30, sum90 float64
		cnt7, cnt30, cnt90 int
	}
	uptimeByGate := map[int]*uptimeAcc{}
	if rollupRows, uErr := s.Store.Ent.GateDailyRollup.Query().
		Where(gatedailyrollup.GateIDIn(gateIDs...), gatedailyrollup.DayGTE(from90d)).
		All(ctx); uErr == nil {
		for _, r := range rollupRows {
			if r.UptimePct == nil {
				continue
			}
			acc := uptimeByGate[r.GateID]
			if acc == nil {
				acc = &uptimeAcc{}
				uptimeByGate[r.GateID] = acc
			}
			v := *r.UptimePct
			acc.sum90 += v
			acc.cnt90++
			if r.Day >= from30d {
				acc.sum30 += v
				acc.cnt30++
			}
			if r.Day >= from7d {
				acc.sum7 += v
				acc.cnt7++
			}
		}
	}

	avgPct := func(sum float64, cnt int) *float64 {
		if cnt == 0 {
			return nil
		}
		v := sum / float64(cnt)
		return &v
	}

	for i, g := range items {
		view := views[i]
		view["place"] = s.locate(ctx, g.PublicHost)
		if trafficErr != nil {
			view["traffic_used"] = (*uint64)(nil)
			view["traffic_quota"] = (*uint64)(nil)
		} else {
			settings := settingsByGate[g.ID]
			usage := usageByGate[g.ID]
			start, _ := networkPeriod(now, settings.ResetDay)
			if usage.Start.Equal(start) && !usage.ObservedAt.IsZero() {
				used := billedNetworkBytes(settings, usage)
				view["traffic_used"] = used
			} else {
				view["traffic_used"] = (*uint64)(nil)
			}
			if settings.Quota > 0 {
				q := settings.Quota
				view["traffic_quota"] = q
			} else {
				view["traffic_quota"] = (*uint64)(nil)
			}
		}
		view["rate_p90_bps"] = RollupPercentile(ratesByGate[g.ID], 0.9)
		if hasSampleTraffic24h[g.ID] {
			v := sampleTraffic24h[g.ID]
			view["proxy_traffic_24h"] = v
		} else if hasDaily24h[g.ID] {
			v := int64(0)
			view["proxy_traffic_24h"] = v
		} else {
			view["proxy_traffic_24h"] = (*int64)(nil)
		}
		if has7d[g.ID] {
			v := traffic7d[g.ID]
			view["proxy_traffic_7d"] = v
		} else if hasSampleTraffic24h[g.ID] {
			v := sampleTraffic24h[g.ID]
			view["proxy_traffic_7d"] = v
		} else {
			view["proxy_traffic_7d"] = (*int64)(nil)
		}
		if hasSampleTraffic24h[g.ID] || hasDaily24h[g.ID] || hasRateUsers24h[g.ID] {
			cnt := len(activeUsers24h[g.ID])
			view["active_users_24h"] = cnt
		} else {
			view["active_users_24h"] = (*int)(nil)
		}
		if acc := uptimeByGate[g.ID]; acc != nil {
			view["uptime_7d_pct"] = avgPct(acc.sum7, acc.cnt7)
			view["uptime_30d_pct"] = avgPct(acc.sum30, acc.cnt30)
			view["uptime_90d_pct"] = avgPct(acc.sum90, acc.cnt90)
		} else {
			view["uptime_7d_pct"] = (*float64)(nil)
			view["uptime_30d_pct"] = (*float64)(nil)
			view["uptime_90d_pct"] = (*float64)(nil)
		}
	}
}

// fillGateCertExpiryBatch 为旧版 Gate 心跳补齐 host.health.cert_not_before 与 cert_expiring（浅拷贝，不改 DB 原 map）。
func (s *Server) fillGateCertExpiryBatch(ctx context.Context, items []*ent.Gate, views []gin.H) {
	if s == nil || s.Store == nil || len(items) == 0 || len(items) != len(views) {
		return
	}
	type pending struct {
		idx    int
		certID int
		health map[string]any
	}
	var todo []pending
	idSet := map[int]struct{}{}
	for i, g := range items {
		if g == nil || g.Host == nil {
			continue
		}
		health, ok := g.Host["health"].(map[string]any)
		if !ok || health == nil || health["cert_expiring"] != nil {
			continue
		}
		cid := healthInt(health["cert_id"])
		if cid <= 0 {
			continue
		}
		todo = append(todo, pending{idx: i, certID: cid, health: health})
		idSet[cid] = struct{}{}
	}
	if len(todo) == 0 {
		return
	}
	ids := make([]int, 0, len(idSet))
	for id := range idSet {
		ids = append(ids, id)
	}
	certs, err := s.Store.Ent.Certificate.Query().
		Where(certificate.IDIn(ids...)).
		Select(certificate.FieldID, certificate.FieldCertPem, certificate.FieldNotAfter).
		All(ctx)
	if err != nil {
		return
	}
	byID := make(map[int]*ent.Certificate, len(certs))
	for _, ct := range certs {
		byID[ct.ID] = ct
	}
	now := time.Now().UTC()
	for _, p := range todo {
		ct := byID[p.certID]
		if ct == nil {
			continue
		}
		nb := certNotBefore(ct.CertPem)
		na := parseHealthTime(p.health["cert_expires_at"])
		if na.IsZero() && ct.NotAfter != nil {
			na = ct.NotAfter.UTC()
		}
		if na.IsZero() {
			continue
		}
		hostCopy := maps.Clone(items[p.idx].Host)
		healthCopy := maps.Clone(p.health)
		if !nb.IsZero() && healthCopy["cert_not_before"] == nil {
			healthCopy["cert_not_before"] = nb.UTC().Format(time.RFC3339)
		}
		healthCopy["cert_expiring"] = contracts.CertExpiringSoon(nb, na, now)
		hostCopy["health"] = healthCopy
		views[p.idx]["host"] = hostCopy
	}
}

func healthInt(v any) int {
	switch x := v.(type) {
	case int:
		return x
	case int64:
		return int(x)
	case float64:
		return int(x)
	case json.Number:
		n, err := x.Int64()
		if err == nil {
			return int(n)
		}
	}
	return 0
}

func parseHealthTime(v any) time.Time {
	switch x := v.(type) {
	case time.Time:
		return x.UTC()
	case *time.Time:
		if x != nil {
			return x.UTC()
		}
	case string:
		if t, err := time.Parse(time.RFC3339Nano, x); err == nil {
			return t.UTC()
		}
		if t, err := time.Parse(time.RFC3339, x); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}

func (s *Server) listGates(c *gin.Context) {
	ctx := c.Request.Context()
	items, err := s.Store.Ent.Gate.Query().Order(ent.Asc(gate.FieldID)).All(ctx)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	layaSummaries := s.gateLayaSummaries(ctx, items)
	cf, cfErr := s.readCFAccount(ctx)
	if cfErr != nil {
		cf.Records = nil
	}
	settingsByGate, usageByGate, trafficErr := s.readGateTrafficBatch(ctx, items)
	rwViews := s.restartWindowViews(ctx, items)
	now := time.Now()
	out := make([]gin.H, 0, len(items))
	for _, g := range items {
		view := s.gateView(g)
		view["restart_window"] = rwViews[g.ID]
		if owners, oErr := s.gatePortOwnersDB(ctx, s.Store.Ent, g); oErr == nil {
			view["listening_ports"] = projectListeningPorts(g, owners)
		}
		view["cf_dns_hostname"] = cf.Records[g.ID].Hostname
		view["kernel_events"] = s.kernelEvents(ctx, g.ID)
		view["laya"] = layaSummaries[g.ID]
		if trafficErr != nil {
			view["traffic_state"] = "unknown"
			view["reset_in_days"] = (*int)(nil)
		} else {
			ts, rid := gateTrafficState(settingsByGate[g.ID], usageByGate[g.ID], now)
			view["traffic_state"] = ts
			view["reset_in_days"] = rid
		}
		gateAssetAdminFields(view, g)
		out = append(out, view)
	}
	s.fillGateCertExpiryBatch(ctx, items, out)
	s.enrichGateViews(ctx, items, out, settingsByGate, usageByGate, trafficErr, now)
	c.JSON(200, gin.H{"items": out})
}

func (s *Server) getGate(c *gin.Context) {
	g, ok := s.gateParam(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	view := s.gateView(g)
	view["restart_window"] = s.restartWindowViews(ctx, []*ent.Gate{g})[g.ID]
	if owners, oErr := s.gatePortOwnersDB(ctx, s.Store.Ent, g); oErr == nil {
		view["listening_ports"] = projectListeningPorts(g, owners)
	}
	view["cf_dns_hostname"] = s.gateCFDNSHostname(ctx, g.ID)
	view["kernel_events"] = s.kernelEvents(ctx, g.ID)
	view["laya"] = s.gateLayaSummaries(ctx, []*ent.Gate{g})[g.ID]
	now := time.Now()
	settings, usage, tErr := readGateTraffic(ctx, s.Store.Ent, g.ID)
	if tErr != nil {
		view["traffic_state"] = "unknown"
		view["reset_in_days"] = (*int)(nil)
	} else {
		ts, rid := gateTrafficState(settings, usage, now)
		view["traffic_state"] = ts
		view["reset_in_days"] = rid
	}
	gateAssetAdminFields(view, g)
	s.fillGateCertExpiryBatch(ctx, []*ent.Gate{g}, []gin.H{view})
	s.enrichGateViews(ctx, []*ent.Gate{g}, []gin.H{view}, map[int]gateTrafficSettings{g.ID: settings}, map[int]gateNetworkUsage{g.ID: usage}, tErr, now)
	c.JSON(200, view)
}

// inviteGate 生成一次性配对凭证（1 小时）与可直接粘贴到 VPS 执行的一行命令。
func (s *Server) inviteGate(c *gin.Context) {
	var req struct {
		Name string `json:"name"`
		Role string `json:"role"`
	}
	if !bind(c, &req) {
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || len(name) > 100 {
		failure(c, 400, "invalid_name")
		return
	}
	reqRole := strings.TrimSpace(req.Role)
	if !contracts.ValidGateRole(reqRole) {
		failure(c, 400, "invalid_gate_role")
		return
	}
	role := contracts.EffectiveGateRole(reqRole)
	origin, err := s.siteOriginChecked(c)
	if err != nil {
		failInternal(c, 503, "origin_unavailable", err)
		return
	}
	if !reachableHTTPSOrigin(origin) {
		failure(c, 409, "center_origin_required")
		return
	}
	token, err := s.newInviteWithRole(c.Request.Context(), name, role)
	if err != nil {
		failInternal(c, 503, "invite_unavailable", err)
		return
	}
	s.audit(c, "gate.invite", name, "ok")
	// WEIR_GITHUB_MIRRORS：「GitHub 加速」里主机名形式的镜像，gate.sh 从 GitHub 下载发布包时按顺序使用
	env := ""
	if m := s.installMirrors(c.Request.Context()); m != "" {
		env = "WEIR_GITHUB_MIRRORS=" + shellQuote(m) + " "
	}
	extraArgs := "--token " + shellQuote(token)
	if role == contracts.GateRoleScout {
		extraArgs += " --role scout"
	}
	command := gateInstallCommand(origin+"/install/gate.sh", token, env, extraArgs)
	// pairing 是凭证的摘要：页面用它查配对进度，凭证本身不出现在网址里
	c.JSON(201, gin.H{"token": token, "command": command, "expires_in": 3600, "pairing": digest(token), "role": role})
}

// pairingStatus 按凭证摘要查「复制安装命令」的配对进度：waiting（命令还没执行）→ paired（已配对，等第一次心跳）
// → online（已上线）；expired 是凭证已过期或已用掉但查不到配对结果（超过 1 小时）。
func (s *Server) pairingStatus(c *gin.Context) {
	sum := strings.ToLower(c.Param("digest"))
	if len(sum) != 64 || strings.Trim(sum, "0123456789abcdef") != "" {
		failure(c, 400, "invalid_id")
		return
	}
	ctx := c.Request.Context()
	if raw, ok, err := s.Store.KV.Get(ctx, "paired:"+sum); err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	} else if ok {
		id, _ := strconv.Atoi(raw)
		g, err := s.Store.Ent.Gate.Get(ctx, id)
		if err != nil {
			c.JSON(200, gin.H{"state": "removed", "gate_id": id})
			return
		}
		state := "paired"
		if g.LastSeenAt != nil {
			state = "online"
		}
		c.JSON(200, gin.H{"state": state, "gate_id": g.ID, "name": g.Name, "paired_at": g.CreatedAt, "last_seen_at": g.LastSeenAt})
		return
	}
	_, ok, err := s.Store.KV.Get(ctx, "pair:"+sum)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	if ok {
		c.JSON(200, gin.H{"state": "waiting"})
		return
	}
	c.JSON(200, gin.H{"state": "expired"})
}

func (s *Server) updateGate(c *gin.Context) {
	g, ok := s.gateParam(c)
	if !ok {
		return
	}
	var req map[string]json.RawMessage
	if !bind(c, &req) {
		return
	}
	upd := g.Update()
	configChanged := false
	if rawRole, hasRole := req["role"]; hasRole && strings.TrimSpace(string(rawRole)) != "null" {
		var nextRole string
		if err := json.Unmarshal(rawRole, &nextRole); err != nil || !contracts.ValidGateRole(strings.TrimSpace(nextRole)) ||
			contracts.EffectiveGateRole(strings.TrimSpace(nextRole)) != contracts.EffectiveGateRole(string(g.Role)) {
			failure(c, 409, "gate_role_immutable")
			return
		}
	}
	if rawName, hasName := req["name"]; hasName {
		var name string
		if err := json.Unmarshal(rawName, &name); err != nil {
			failure(c, 400, "invalid_name")
			return
		}
		if n := strings.TrimSpace(name); n != "" && len(n) <= 100 && n != g.Name {
			upd.SetName(n)
		}
	}
	if rawHost, hasHost := req["public_host"]; hasHost {
		var host string
		if err := json.Unmarshal(rawHost, &host); err != nil {
			failure(c, 400, "invalid_public_host")
			return
		}
		h := strings.TrimSpace(host)
		if h != "" {
			var hostOK bool
			if h, hostOK = s.checkPublicHost(c, h); !hostOK {
				return
			}
		}
		if h != g.PublicHost {
			upd.SetPublicHost(h)
			configChanged = true
		}
	}
	if rawPins, hasPins := req["kernel_pins"]; hasPins && strings.TrimSpace(string(rawPins)) != "null" {
		var reqPins map[string]string
		if err := json.Unmarshal(rawPins, &reqPins); err != nil {
			failure(c, 400, "invalid_kernel_pins")
			return
		}
		pins := map[string]string{}
		for k, v := range reqPins {
			if (k == "xray" || k == "sing-box") && strings.TrimSpace(v) != "" {
				pins[k] = strings.TrimSpace(v)
			}
		}
		existingPins := map[string]string{}
		for k, v := range g.KernelPins {
			if (k == "xray" || k == "sing-box") && strings.TrimSpace(v) != "" {
				existingPins[k] = strings.TrimSpace(v)
			}
		}
		if !reflect.DeepEqual(pins, existingPins) {
			upd.SetKernelPins(pins)
			configChanged = true
		}
	}
	hasExp, expVal, expErr := parseExpiryInput(req, "expires_at")
	if expErr != nil {
		failErr(c, 400, expErr)
		return
	}
	if hasExp {
		if expVal != nil {
			upd.SetExpiresAt(*expVal)
		} else {
			upd.ClearExpiresAt()
		}
	}
	if rawNote, hasNote := req["billing_note"]; hasNote {
		if strings.TrimSpace(string(rawNote)) == "null" {
			upd.SetBillingNote("")
		} else {
			var noteInput string
			if err := json.Unmarshal(rawNote, &noteInput); err != nil {
				failErr(c, 400, errors.New("invalid_billing_note: 财务备注格式无效"))
				return
			}
			note, noteErr := validateBillingNote(noteInput)
			if noteErr != nil {
				failErr(c, 400, noteErr)
				return
			}
			upd.SetBillingNote(note)
		}
	}
	assets, hasAssets, assetErr := parseAssetFields(req, gateAssetFieldsOf(g))
	if assetErr != nil {
		failErr(c, 400, assetErr)
		return
	}
	if hasAssets {
		applyAssetFieldsToGateUpdate(upd, assets)
	}
	previewMsg := "更新 VPS 备忘与到期信息（不下发也不重启内核）"
	if configChanged {
		upd.AddConfigRevision(1)
		previewMsg = "保存后这台 VPS 按新设置重新生成配置"
	}
	if dryRun(c, dryResult{Preview: []string{previewMsg}}) {
		return
	}
	g, err := upd.Save(c.Request.Context())
	if err != nil {
		failInternal(c, 500, "save_failed", err)
		return
	}
	if configChanged {
		s.invalidateGateIPDirectory()
		s.waiters.notify(g.ID)
		_ = s.Store.Notifications.Publish(c.Request.Context(), "gate:"+itoa(g.ID))
		s.notifyConsole("sync", "")
	}
	s.notifyConsole("gate", itoa(g.ID))
	s.notifyConsole("notices", "")
	s.audit(c, "gate.update", strconv.Itoa(g.ID), "ok")
	// 写入返回的是持久化字段；重新查询才能合并瞬时心跳和主机观测。
	g, err = s.Store.Ent.Gate.Get(c.Request.Context(), g.ID)
	if err != nil {
		failInternal(c, 503, "query_failed", err)
		return
	}
	view := s.gateView(g)
	view["restart_window"] = s.restartWindowViews(c.Request.Context(), []*ent.Gate{g})[g.ID]
	if owners, oErr := s.gatePortOwnersDB(c.Request.Context(), s.Store.Ent, g); oErr == nil {
		view["listening_ports"] = projectListeningPorts(g, owners)
	}
	gateAssetAdminFields(view, g)
	s.fillGateCertExpiryBatch(c.Request.Context(), []*ent.Gate{g}, []gin.H{view})
	c.JSON(200, view)
}

// revokeGate 立即吊销设备身份：已签发的访问令牌在下一次请求时失效。
func (s *Server) revokeGate(c *gin.Context) {
	g, ok := s.gateParam(c)
	if !ok {
		return
	}
	err := s.Store.Lock.Do(c.Request.Context(), "gate-network:"+itoa(g.ID), func(ctx context.Context) error {
		var err error
		g, err = s.Store.Ent.Gate.UpdateOneID(g.ID).SetStatus(gate.StatusRevoked).Save(ctx)
		return err
	})
	if err != nil {
		failInternal(c, 500, "save_failed", err)
		return
	}
	s.invalidateGateIPDirectory()
	_, credErr := s.RequestCredSync(c.Request.Context())
	s.noteRevokeCredSync(g.ID, credErr)
	s.waiters.notify(g.ID)
	_ = s.Store.Notifications.Publish(c.Request.Context(), "gate:"+itoa(g.ID))
	s.notifyConsole("gate", itoa(g.ID))
	s.notifyConsole("sync", "")
	s.audit(c, "gate.revoke", strconv.Itoa(g.ID), "ok")
	view := s.gateView(g)
	view["restart_window"] = s.restartWindowViews(c.Request.Context(), []*ent.Gate{g})[g.ID]
	c.JSON(200, view)
}

// previewGateConfig 返回将下发给该 Gate 的配置（排查用）；编译失败时给出原因。
func (s *Server) previewGateConfig(c *gin.Context) {
	g, ok := s.gateParam(c)
	if !ok {
		return
	}
	cfg, err := s.compileGateConfig(c.Request.Context(), g)
	if err != nil {
		c.AbortWithStatusJSON(409, gin.H{"error": gin.H{"code": "config_unavailable", "message": err.Error()}})
		return
	}
	c.JSON(200, cfg)
}

func (s *Server) checkGatePort(c *gin.Context) {
	g, ok := s.gateParam(c)
	if !ok {
		return
	}
	if g.Role == gate.RoleScout {
		failure(c, 400, "scout_gate_cannot_host_nodes")
		return
	}
	port, err := strconv.Atoi(strings.TrimSpace(c.Query("port")))
	if err != nil || port < 1 || port > 65535 {
		failure(c, 400, "invalid_port")
		return
	}
	var self int
	if rawSelf := strings.TrimSpace(c.Query("node_id")); rawSelf != "" {
		v, selfErr := strconv.Atoi(rawSelf)
		if selfErr != nil || v < 0 {
			failure(c, 400, "invalid_node_id")
			return
		}
		self = v
	}
	ctx := c.Request.Context()
	if err := s.checkPort(ctx, g, port, self); err != nil {
		code := err.Error()
		switch code {
		case "invalid_port", "port_in_use", "port_in_use_on_gate":
			c.JSON(200, gin.H{"available": false, "port": port, "code": code, "reason": code})
		default:
			failInternal(c, 500, "check_port_failed", err)
		}
		return
	}
	c.JSON(200, gin.H{"available": true, "port": port})
}
