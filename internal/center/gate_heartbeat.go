package center

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/shusfun/weir/internal/store"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/packages/contracts"
)

func validHeartbeatV2(h contracts.Heartbeat) bool {
	digest, err := hex.DecodeString(h.Digest)
	if h.Protocol != contracts.HeartbeatProtocol || err != nil || len(digest) != 32 || strings.ToLower(h.Digest) != h.Digest {
		return false
	}
	if h.Host != nil && !validHeartbeatHost(h.Host, time.Now()) {
		return false
	}
	if !validKernelEvents(h.KernelEvents) || !validExitConnStats(h.ExitConnections) || !validActiveConnections(h.ActiveConnections) || !validCenterSwitch(h.CenterSwitch) {
		return false
	}
	if !h.Full {
		copy := h
		copy.Protocol, copy.Digest, copy.Host, copy.KernelEvents, copy.ExitConnections, copy.ActiveConnections, copy.CenterSwitch = 0, "", nil, nil, nil, nil, nil
		return jsonText(copy) == jsonText(contracts.Heartbeat{})
	}
	if len(h.Version) == 0 || len(h.Version) > 100 || len(h.Hostname) > 255 || (h.Arch != "amd64" && h.Arch != "arm64") || len(h.Center) > 255 || len(h.ListeningPorts) > 4096 || len(h.Kernels) > 4 || len(h.PanelCerts) > 200 {
		return false
	}
	for _, p := range h.ListeningPorts {
		if p.Port < 1 || p.Port > 65535 || (p.Proto != "tcp" && p.Proto != "udp") || len(p.Process) > 255 {
			return false
		}
	}
	for name, version := range h.Kernels {
		if (name != "xray" && name != "sing-box") || len(version) > 100 {
			return false
		}
	}
	if h.SelfUpdate != nil && !validSelfUpdate(h.SelfUpdate) {
		return false
	}
	if h.Firewall != nil && (len(h.Firewall.Rules) > 500 || len(h.Firewall.Error) > 2000 || len(h.Firewall.Tool) > 100) {
		return false
	}
	if h.Panel != nil && (len(h.Panel.Error) > 2000 || len(h.Panel.Version) > 100 || len(h.Panel.Kind) > 100) {
		return false
	}
	actual, err := contracts.HeartbeatDigest(h)
	return err == nil && actual == h.Digest
}

func validCenterSwitch(cs *contracts.CenterSwitchStatus) bool {
	return cs == nil || (len(cs.Target) > 0 && len(cs.Target) <= 255 && len(cs.Error) <= 2000 && !cs.At.IsZero())
}

func validHeartbeatHost(h *contracts.HostSample, now time.Time) bool {
	if h.ObservedAt.IsZero() || now.Sub(h.ObservedAt) > 90*time.Second || h.ObservedAt.After(now.Add(time.Minute)) || len(h.Processes) > 32 || len(h.ObservationID) > 32 || len(h.BootID) > 64 {
		return false
	}
	finite := func(v *float64, max float64) bool {
		return v == nil || !math.IsNaN(*v) && !math.IsInf(*v, 0) && *v >= 0 && *v <= max
	}
	if !finite(h.CPUPercent, 100) || !finite(h.Load1, 100000) || !finite(h.Load5, 100000) || !finite(h.Load15, 100000) ||
		!finite(h.NetRxBps, 1e14) || !finite(h.NetTxBps, 1e14) {
		return false
	}
	if h.CPUCores != nil && (*h.CPUCores < 0 || *h.CPUCores > 65536) {
		return false
	}
	for _, s := range []*string{h.CPUModel, h.Virtualization, h.OSName, h.KernelVersion} {
		if s != nil && len(*s) > 255 {
			return false
		}
	}
	for _, v := range []*int{h.TCPConns, h.UDPConns} {
		if v != nil && (*v < 0 || *v > 10_000_000) {
			return false
		}
	}
	for _, v := range []*uint64{h.MemTotal, h.MemUsed, h.SwapTotal, h.SwapUsed, h.DiskTotal, h.DiskUsed} {
		if v != nil && *v > math.MaxInt64 {
			return false
		}
	}
	if h.MemUsed != nil && h.MemTotal != nil && *h.MemUsed > *h.MemTotal {
		return false
	}
	if h.SwapUsed != nil && h.SwapTotal != nil && *h.SwapUsed > *h.SwapTotal {
		return false
	}
	if h.DiskUsed != nil && h.DiskTotal != nil && *h.DiskUsed > *h.DiskTotal {
		return false
	}
	if h.Health != nil && !finite(h.Health.CPUSteal, 100) {
		return false
	}
	for name, p := range h.Processes {
		if len(name) > 100 || len(p.Error) > 2000 || !finite(p.CPUPercent, 100) {
			return false
		}
	}
	return true
}

func withoutObservationTime(in map[string]any) map[string]any {
	if len(in) == 0 {
		return nil
	}
	out := map[string]any{}
	for k, v := range in {
		if k != "at" {
			out[k] = v
		}
	}
	return out
}

func firewallFields(f *contracts.FirewallStatus) map[string]any {
	if f == nil {
		return nil
	}
	rules := append([]string(nil), f.Rules...)
	sort.Strings(rules)
	return map[string]any{"tool": f.Tool, "active": f.Active, "rules": rules, "error": f.Error, "managed_version": f.ManagedVersion}
}

// saveHeartbeatSnapshot updates only changed business observations. Host
// sampling and liveness are independent and never cause a Gate row update.
func (s *Server) saveHeartbeatSnapshot(ctx context.Context, g *ent.Gate, h contracts.Heartbeat, now time.Time) (*ent.Gate, bool, error) {
	h.ListeningPorts = append([]contracts.ListeningPort(nil), h.ListeningPorts...)
	sort.Slice(h.ListeningPorts, func(i, j int) bool {
		a, b := h.ListeningPorts[i], h.ListeningPorts[j]
		if a.Port != b.Port {
			return a.Port < b.Port
		}
		if a.Proto != b.Proto {
			return a.Proto < b.Proto
		}
		return a.Process < b.Process
	})
	ports := make([]map[string]any, 0, len(h.ListeningPorts))
	for _, p := range h.ListeningPorts {
		ports = append(ports, map[string]any{"port": p.Port, "proto": p.Proto, "process": p.Process})
	}
	kernels := h.Kernels
	if kernels == nil {
		kernels = map[string]string{}
	}
	upd := g.Update()
	changed := false
	if g.Version != h.Version {
		upd.SetVersion(h.Version)
		changed = true
	}
	if g.Hostname != h.Hostname {
		upd.SetHostname(h.Hostname)
		changed = true
	}
	if g.Arch != h.Arch {
		upd.SetArch(h.Arch)
		changed = true
	}
	if g.CenterURL != h.Center {
		upd.SetCenterURL(h.Center)
		changed = true
	}
	observationsChanged := jsonText(g.ListeningPorts) != jsonText(ports) || jsonText(g.KernelsRunning) != jsonText(kernels)
	if observationsChanged {
		upd.SetListeningPorts(ports).SetKernelsRunning(kernels)
		changed = true
	}
	if g.LastSeenAt == nil || g.Version == "" {
		upd.SetLastSeenAt(now)
		changed = true
	}
	var su map[string]any
	if h.SelfUpdate != nil {
		su = selfUpdateFields(h.SelfUpdate)
	}
	if jsonText(withoutObservationTime(g.SelfUpdate)) != jsonText(withoutObservationTime(su)) {
		if su == nil {
			upd.ClearSelfUpdate()
		} else {
			upd.SetSelfUpdate(su)
		}
		changed = true
	}
	fw := firewallFields(h.Firewall)
	if jsonText(withoutObservationTime(g.Firewall)) != jsonText(fw) {
		if fw == nil {
			upd.ClearFirewall()
		} else {
			fw["at"] = now
			upd.SetFirewall(fw)
		}
		changed = true
	}
	if !changed {
		return g, observationsChanged, nil
	}
	updated, err := upd.Save(ctx)
	return updated, observationsChanged, err
}

func (s *Server) agentHeartbeatV2(c *gin.Context, h contracts.Heartbeat) {
	if !validHeartbeatV2(h) {
		failure(c, 400, "invalid_heartbeat")
		return
	}
	g, ctx := gateFrom(c), c.Request.Context()
	if err := s.saveGateCenterSwitch(ctx, g.ID, h.CenterSwitch); err != nil {
		failInternal(c, 503, "heartbeat_unavailable", err)
		return
	}
	s.absorbExitConnections(ctx, g.ID, h.ExitConnections, time.Now())
	s.recordActiveConnections(g.ID, h.ActiveConnections, time.Now().UTC())
	if err := s.appendKernelEvents(ctx, g.ID, g.ConfigRevision, "", h.KernelEvents); err != nil {
		if errors.Is(err, errEncodeFailed) {
			failInternal(c, 500, "encode_failed", err)
		} else {
			failInternal(c, 503, "save_failed", err)
		}
		return
	}
	for _, ev := range h.KernelEvents {
		if ev.Kind == "crash" || ev.Kind == "recover" {
			s.notifyConsole("gate", itoa(g.ID))
			s.notifyConsole("notices", "")
			break
		}
	}
	now := time.Now().UTC()
	configRev := s.heartbeatConfigRevision(ctx, g)
	reply := contracts.HeartbeatReply{HeartbeatProtocol: contracts.HeartbeatProtocol, ConfigRevision: configRev}
	var telemetryToPublish *gateTelemetry
	revChanged := false
	err := s.Store.Lock.Do(ctx, "gate-heartbeat:"+itoa(g.ID), func(ctx context.Context) error {
		observed, err := s.Store.GateObservation(ctx, g.ID)
		if err != nil {
			return err
		}
		if observed == nil {
			observed = &store.GateObservation{}
		}
		wasOffline := (!observed.SeenAt.IsZero() && now.Sub(observed.SeenAt) >= gateOnlineTTL) ||
			(observed.SeenAt.IsZero() && g.LastSeenAt != nil && now.Sub(*g.LastSeenAt) >= gateOnlineTTL)
		if !h.Full && observed.Digest != h.Digest {
			reply.NeedFull = true
			// Receipt proves liveness, but does not acknowledge a missing snapshot.
			observed.SeenAt = now
			if err := s.Store.SetGateObservation(ctx, g.ID, *observed); err != nil {
				return err
			}
			if wasOffline {
				s.notifyConsole("gate", itoa(g.ID))
			}
			return nil
		}
		first := g.LastSeenAt == nil
		snapshotChanged := false
		if h.Full {
			g, err = s.Store.Ent.Gate.Get(ctx, g.ID)
			if err != nil {
				return err
			}
			var changed bool
			g, changed, err = s.saveHeartbeatSnapshot(ctx, g, h, now)
			if err != nil {
				return err
			}
			snapshotChanged = changed
			if g.PublicHost == "" {
				ip := publicAddress(c.ClientIP())
				// 同机 Gate 经回环配对；只对直接回环请求读取中心网卡，
				// 不让远端上报的 Center 字段借用中心地址。
				if directLoopback(c) && colocated(g) {
					ip, err = s.localPublicHost()
					if err != nil {
						return err
					}
				}
				if ip != "" {
					var count int
					count, err = s.Store.Ent.Gate.Update().Where(gate.IDEQ(g.ID), gate.PublicHostEQ("")).SetPublicHost(ip).Save(ctx)
					if err != nil {
						return err
					}
					if count > 0 {
						s.invalidateGateIPDirectory()
						s.audit(c, "gate.address.initialize", itoa(g.ID), "ok")
					}
					g, err = s.Store.Ent.Gate.Get(ctx, g.ID)
					if err != nil {
						return err
					}
				}
			}
			s.absorbPanelReport(ctx, g, h)
			if changed && g.AppliedRevision >= g.ConfigRevision {
				s.refreshGateReachability(g.ID)
			}
			if g.Role != gate.RoleScout && (changed || g.XrayStatsPort == 0 || g.SingboxStatsPort == 0) {
				before := g.ConfigRevision
				g, err = s.ensureStatsPorts(ctx, g)
				if err != nil {
					return err
				}
				if g.ConfigRevision != before {
					snapshotChanged = true
					revChanged = true
					s.waiters.notify(g.ID)
					_ = s.Store.Notifications.Publish(ctx, "gate:"+itoa(g.ID))
				}
			}
			observed.Digest = h.Digest
		}
		if h.Host != nil {
			b, err := json.Marshal(h.Host)
			if err != nil {
				return err
			}
			var host map[string]any
			if err = json.Unmarshal(b, &host); err != nil {
				return err
			}
			observed.Host = host
			c.Set("observation_id", h.Host.ObservationID)
			s.recordHost(ctx, g.ID, h.Host, now)
			if err = s.recordGateNetwork(ctx, g.ID, h.Host, now); err != nil {
				return err
			}
			tel := buildGateTelemetry(g.ID, h.Host, now, nil)
			if settings, usage, tErr := readGateTraffic(ctx, s.Store.Ent, g.ID); tErr == nil {
				start, _ := networkPeriod(now, settings.ResetDay)
				if usage.Start.Equal(start) && !usage.ObservedAt.IsZero() {
					if used := billedNetworkBytes(settings, usage); used <= math.MaxInt64 {
						v := int64(used)
						tel.TrafficUsed = &v
					}
				}
			}
			telemetryToPublish = &tel
		}
		observed.SeenAt = now
		if err = s.Store.SetGateObservation(ctx, g.ID, *observed); err != nil {
			return err
		}
		if first || wasOffline || snapshotChanged {
			s.notifyConsole("gate", itoa(g.ID))
		}
		reply.Digest = h.Digest
		reply.ConfigRevision = configRev
		return nil
	})
	if err != nil {
		failInternal(c, 503, "heartbeat_unavailable", err)
		return
	}
	if revChanged {
		reply.ConfigRevision = s.heartbeatConfigRevision(ctx, g)
	}
	if telemetryToPublish != nil {
		s.publishGateTelemetry(*telemetryToPublish)
	}
	if g.AppliedRevision > 0 {
		s.tasks.note("tombstone-applied", s.markTombstonesApplied(ctx, g.ID, g.AppliedRevision, now))
	}
	if !reply.NeedFull {
		s.tasks.note("rollout-advance", s.advanceRolloutsOnHeartbeat(ctx, g, g.Version, g.KernelsRunning, h.SelfUpdate, g.FailedRevision, now))
	}
	centerOrigin, err := s.centerOriginChecked(ctx)
	if err != nil {
		failInternal(c, 503, "heartbeat_unavailable", err)
		return
	}
	gateOrigin, err := s.gateOriginChecked(ctx)
	if err != nil {
		failInternal(c, 503, "heartbeat_unavailable", err)
		return
	}
	reply.Center = centerOrigin
	reply.GateOrigin = gateOrigin
	reply.Release = s.heartbeatRelease(ctx, g, g.Version)
	c.JSON(200, reply)
}

// CheckpointOfflineGates writes the final observed time once after a Gate goes
// offline, rather than rewriting its business row on every heartbeat.
func (s *Server) CheckpointOfflineGates(ctx context.Context, now time.Time) error {
	gates, err := s.Store.Ent.Gate.Query().Where(gate.StatusEQ(gate.StatusActive)).All(ctx)
	if err != nil {
		return err
	}
	for _, g := range gates {
		observed, err := s.Store.GateObservation(ctx, g.ID)
		if err != nil {
			return err
		}
		if observed == nil || now.Sub(observed.SeenAt) < gateOnlineTTL {
			continue
		}
		updated, err := s.Store.Ent.Gate.Update().Where(gate.IDEQ(g.ID), gate.Or(gate.LastSeenAtIsNil(), gate.LastSeenAtLT(observed.SeenAt))).SetLastSeenAt(observed.SeenAt).Save(ctx)
		if err != nil {
			return err
		}
		if updated > 0 {
			s.notifyConsole("gate", itoa(g.ID))
			s.notifyConsole("sync", "")
		}
		if off, changed := s.events.markTelemetryOffline(g.ID, observed.SeenAt); changed {
			s.broadcastConsoleEvent(consoleEventBroadcast{Kind: "telemetry", Telemetry: &off})
		}
		s.triggerOps(ctx, g.ID, "gate.offline", "VPS 超过 90 秒没有心跳，最后一次在 "+observed.SeenAt.UTC().Format(time.RFC3339))
	}
	return nil
}

func buildGateTelemetry(gid int, h *contracts.HostSample, now time.Time, trafficUsed *int64) gateTelemetry {
	tel := gateTelemetry{
		GateID:      gid,
		Online:      true,
		LastSeenAt:  now,
		CPU:         h.CPUPercent,
		Load1:       h.Load1,
		NetRxBps:    h.NetRxBps,
		NetTxBps:    h.NetTxBps,
		TCPConns:    h.TCPConns,
		UDPConns:    h.UDPConns,
		TrafficUsed: trafficUsed,
	}
	if h.MemUsed != nil {
		v := int64(*h.MemUsed)
		tel.MemUsed = &v
	}
	if h.MemTotal != nil {
		v := int64(*h.MemTotal)
		tel.MemTotal = &v
	}
	if h.SwapUsed != nil {
		v := int64(*h.SwapUsed)
		tel.SwapUsed = &v
	}
	if h.SwapTotal != nil {
		v := int64(*h.SwapTotal)
		tel.SwapTotal = &v
	}
	if h.DiskUsed != nil {
		v := int64(*h.DiskUsed)
		tel.DiskUsed = &v
	}
	if h.DiskTotal != nil {
		v := int64(*h.DiskTotal)
		tel.DiskTotal = &v
	}
	if h.Health != nil {
		tel.CPUSteal = h.Health.CPUSteal
	}
	return tel
}
