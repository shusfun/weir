package gate

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/shusfun/weir/internal/kernelconf"
	"github.com/shusfun/weir/internal/xray"
	"github.com/shusfun/weir/packages/contracts"
)

// 实时上报：有人打开链路页时中心发 live.start，Gate 在期限内每 2 秒读一次两个内核的按凭据、按出口累计计数与网卡收发，
// 直接发给中心（中心只放内存，算出速率推给页面）。期限到了自动停；中心每 30 秒续一次。计量与额度仍走 meter。

const (
	liveEvery   = 2 * time.Second
	liveMaxSpan = 2 * time.Minute
)

// startLive 延长实时上报的期限；没有在跑时启动一个循环。
func (a *Agent) startLive(seconds int) {
	if seconds <= 0 || time.Duration(seconds)*time.Second > liveMaxSpan {
		seconds = int(liveMaxSpan / time.Second)
	}
	until := time.Now().Add(time.Duration(seconds) * time.Second)
	a.liveMu.Lock()
	defer a.liveMu.Unlock()
	if until.After(a.liveUntil) {
		a.liveUntil = until
	}
	if a.liveRunning || a.liveClosed || a.runCtx == nil || a.runCtx.Err() != nil {
		return
	}
	a.liveRunning = true
	ctx := a.runCtx
	a.liveWG.Add(1)
	go func() {
		defer a.liveWG.Done()
		a.liveLoop(ctx)
	}()
}

func (a *Agent) liveLoop(ctx context.Context) {
	defer func() {
		a.liveMu.Lock()
		a.liveRunning = false
		a.liveMu.Unlock()
	}()
	for ctx.Err() == nil {
		a.liveMu.Lock()
		done := time.Now().After(a.liveUntil)
		a.liveMu.Unlock()
		if done {
			return
		}
		if err := a.liveOnce(ctx); err != nil && ctx.Err() == nil {
			log.Printf("live: %v", err)
		}
		sleep(ctx, liveEvery)
	}
}

func (a *Agent) liveOnce(ctx context.Context) error {
	a.initClientGeo()
	a.mu.Lock()
	var cfg contracts.GateConfig
	if a.st.Config != nil {
		cfg = *a.st.Config
	}
	pid := a.pids["xray"]
	a.mu.Unlock()
	now := time.Now().UTC()
	rep := contracts.LiveReport{At: now}
	rep.NetRx, rep.NetTx = netCounters()
	rep.Users, rep.Outbounds = readLiveCountersWith(ctx, cfg, kernelconf.OutboundNames(cfg), a.getStatsClient)
	if !a.isScout() {
		geoDB := a.ensureGeoDB()
		if _, ok := cfg.Observers["sing-box"]; ok {
			a.collectSingboxClientGeo(ctx, cfg, nil, now)
		}
		if cfg.Ports.XrayStats > 0 {
			cov := a.xrayGeo.collect(ctx, cfg, pid, geoDB, a.clientGeoLive, a.clientGeoBatch, true, now, a.getStatsClient)
			if len(cov) > 0 {
				a.setClientGeoCoverage(cov)
			}
		}
		if a.helper != nil {
			var reply contracts.EdgeFrontClientGeoReply
			if err := a.helper.call(ctx, "GET", "/edgefront/client-geo/live", nil, &reply); err == nil {
				for _, s := range reply.Samples {
					a.clientGeoLive.MergeSample(s)
				}
				if reply.Dropped > 0 || reply.Truncated {
					a.clientGeoLive.mu.Lock()
					a.clientGeoLive.dropped += reply.Dropped
					a.clientGeoLive.truncated = a.clientGeoLive.truncated || reply.Truncated
					a.clientGeoLive.mu.Unlock()
				}
				if !reply.DBReady {
					a.setClientGeoCoverage([]contracts.ClientGeoCoverage{{
						Source: contracts.ClientGeoSourceEdgeFront,
						Status: contracts.ClientGeoCoverageDBUnready,
						Reason: "GeoIP 数据库尚未就绪",
					}})
				}
			}
		}
		samples, _, truncated := a.clientGeoLive.Drain()
		rep.GeoWindowMS = int64(liveEvery / time.Millisecond)
		rep.ClientGeo = samples
		rep.GeoTruncated = truncated
		rep.GeoCoverage = a.getClientGeoCoverage()
		applyLiveReportBudget(&rep)
	}
	_, err := a.center.call(ctx, "POST", "/agent/live", rep, nil)
	return err
}

// readLiveCounters 读取两个内核的按凭据与按出口累计；出口换算成 GateConfig 的标签（names），两个内核的同名出口相加。
// 某个内核读不到时它的计数缺席，中心据此显示「未知」而不是 0。
func readLiveCounters(ctx context.Context, cfg contracts.GateConfig, names map[string]string) (users, outbounds []contracts.MeterSample) {
	return readLiveCountersWith(ctx, cfg, names, xray.NewGRPCStatsClientWithEngineAndService)
}

func readLiveCountersWith(ctx context.Context, cfg contracts.GateConfig, names map[string]string, getClient statsClientFactory) (users, outbounds []contracts.MeterSample) {
	outs := map[string]*contracts.MeterSample{}
	defer func() {
		for _, o := range outs {
			outbounds = append(outbounds, *o)
		}
	}()
	for name, spec := range map[string][2]string{"xray": {"xray", "xray.app.stats.command.StatsService"}, "sing-box": {"singbox", "v2ray.core.app.stats.command.StatsService"}} {
		port := cfg.Ports.XrayStats
		if name == "sing-box" {
			port = cfg.Ports.SingboxStats
		}
		if _, used := cfg.Kernels[name]; !used || port == 0 {
			continue
		}
		client, err := getClient(ctx, fmt.Sprintf("127.0.0.1:%d", port), spec[0], spec[1])
		if err != nil {
			continue
		}
		stats, err := client.QueryTrafficStats(ctx)
		if err != nil {
			continue
		}
		seen := map[string]bool{}
		for _, st := range stats {
			sample := contracts.MeterSample{StatsKey: st.ScopeKey, Up: st.Uplink, Down: st.Downlink}
			switch st.ScopeType {
			case "client":
				seen[sample.StatsKey] = true
				users = append(users, sample)
			case "outbound":
				tag, ok := names[st.ScopeKey]
				if !ok {
					continue
				}
				if o := outs[tag]; o != nil {
					o.Up, o.Down = o.Up+sample.Up, o.Down+sample.Down
				} else {
					sample.StatsKey = tag
					outs[tag] = &sample
				}
			}
		}
		users = append(users, idleLiveUsers(cfg, name, seen, time.Now())...)
	}
	return users, outbounds
}

// 只补刚刚成功读取的内核，避免把读取失败、未启用或过期凭据误报为空闲。
func idleLiveUsers(cfg contracts.GateConfig, kernel string, seen map[string]bool, now time.Time) []contracts.MeterSample {
	inbounds := map[int64]bool{}
	for _, in := range cfg.Inbounds {
		if in.Kernel == kernel {
			inbounds[in.ID] = true
		}
	}
	var users []contracts.MeterSample
	for _, c := range cfg.Credentials {
		if inbounds[c.InboundID] && c.InWindow(now) && !seen[c.StatsKey] {
			users = append(users, contracts.MeterSample{StatsKey: c.StatsKey})
		}
	}
	return users
}
