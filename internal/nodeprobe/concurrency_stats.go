package nodeprobe

import (
	"context"
	"errors"
	"net"
	"sort"
	"strings"

	"github.com/shusfun/weir/packages/contracts"
)

func latencyDegraded(baselineMS, currentMS int64) bool {
	if baselineMS <= 0 || currentMS <= 0 {
		return false
	}
	return currentMS-baselineMS >= ConcurrencyStopP95MinDeltaMS &&
		currentMS >= baselineMS*ConcurrencyStopP95Multiplier
}

func classifyConcurrencyErr(parentCtx, reqCtx context.Context, err error, logSnapshot func() string) string {
	if errors.Is(parentCtx.Err(), context.Canceled) {
		return "cancelled"
	}
	if errors.Is(reqCtx.Err(), context.DeadlineExceeded) || errors.Is(parentCtx.Err(), context.DeadlineExceeded) {
		return "timeout"
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return "timeout"
	}
	if err != nil && strings.Contains(strings.ToLower(err.Error()), "timeout") {
		return "timeout"
	}
	f := ClassifyFailure("", err, snapshotLog(logSnapshot))
	if contracts.ValidConcurrencyErrorKey(f.Stage) {
		return f.Stage
	}
	return "unknown"
}

func summarizeStage(level int, outcomes []stageRequestOutcome, durationMS int64, payloadBytes int) contracts.ConcurrencyStageResult {
	stage := contracts.ConcurrencyStageResult{
		Concurrency: level,
		Requests:    len(outcomes),
		DurationMS:  durationMS,
	}
	if len(outcomes) == 0 {
		return stage
	}
	latencies := make([]int64, 0, len(outcomes))
	perConnBpsList := make([]float64, 0, len(outcomes))
	breakdown := map[string]int{}
	ipSeen := map[string]bool{}
	var ips []string
	var totalBytes int64

	for _, out := range outcomes {
		if out.exitIP != "" && !ipSeen[out.exitIP] && len(ips) < contracts.MaxConcurrencyExitIPs {
			ipSeen[out.exitIP] = true
			ips = append(ips, out.exitIP)
		}
		if out.ok {
			stage.Succeeded++
			latencies = append(latencies, out.latencyMS)
			totalBytes += out.bytes
			if payloadBytes > 0 && out.bytes > 0 && out.latencyMS > 0 {
				perConnBpsList = append(perConnBpsList, float64(out.bytes)*1000.0/float64(out.latencyMS))
			}
		} else {
			stage.Failed++
			key := out.errKey
			if !contracts.ValidConcurrencyErrorKey(key) {
				key = "unknown"
			}
			breakdown[key]++
		}
	}
	stage.TotalBytes = totalBytes
	rate := float64(stage.Succeeded) / float64(stage.Requests)
	stage.SuccessRate = &rate
	if len(breakdown) > 0 {
		stage.ErrorBreakdown = breakdown
	}
	if len(ips) > 0 {
		stage.ExitIPs = ips
	}
	if len(latencies) > 0 {
		sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
		p50 := percentileNearest(latencies, 0.50)
		p95 := percentileNearest(latencies, 0.95)
		mx := latencies[len(latencies)-1]
		stage.LatencyP50MS = &p50
		stage.LatencyP95MS = &p95
		stage.LatencyMaxMS = &mx
	}
	if payloadBytes > 0 && totalBytes > 0 && durationMS > 0 {
		agg := float64(totalBytes) * 1000.0 / float64(durationMS)
		stage.AggregateBps = &agg
	}
	if len(perConnBpsList) > 0 {
		sum := 0.0
		for _, v := range perConnBpsList {
			sum += v
		}
		avg := sum / float64(len(perConnBpsList))
		stage.PerConnBps = &avg
	}
	return stage
}

func percentileNearest(sorted []int64, p float64) int64 {
	if len(sorted) == 0 {
		return 0
	}
	idx := int(p*float64(len(sorted))+0.999999) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}
