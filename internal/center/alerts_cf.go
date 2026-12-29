package center

import (
	"context"
	"strings"
	"time"
)

const (
	alertCFRangesStale     = "cf.ranges_stale"
	alertCFEdgeGateResolve = "cf.edge.gate_resolve"
)

func (s *Server) cfAlertConditions(ctx context.Context, now time.Time) ([]alertCondition, error) {
	a := newAlert(now, alertCFRangesStale, "", "system", 0, "Cloudflare IP 段", "Cloudflare IP 段更新异常", "", "/settings")
	if _, ready := s.storeSnapshot(); !ready {
		a.unknown = true
		return []alertCondition{a}, nil
	}
	out := []alertCondition{a}
	appendResolveAlert := func() {
		failures, failedAt := s.gateResolveFailureSnapshot()
		if len(failures) == 0 {
			out = append(out, newAlert(now, alertCFEdgeGateResolve, "", "cf_edge_gate_resolve", 0, "VPS 域名解析", "VPS 公网域名解析失败", "", "/gates"))
			return
		}
		parts := make([]string, 0, len(failures))
		for _, f := range failures {
			parts = append(parts, f.Host+": "+firstNonEmpty(f.Err, "解析失败"))
		}
		ra := newAlert(failedAt, alertCFEdgeGateResolve, "warning", "cf_edge_gate_resolve", 0, "VPS 域名解析", "VPS 公网域名解析失败", strings.Join(parts, "；"), "/gates")
		ra.message = ra.Detail
		out = append(out, ra)
	}
	rec, ok, err := s.readCFRangesRecord(ctx)
	if err != nil {
		return nil, err
	}
	if !ok || (rec.FetchedAt.IsZero() && rec.FailedAt.IsZero() && rec.LastError == "") {
		out[0].unknown = true
		appendResolveAlert()
		return out, nil
	}
	switch {
	case rec.FetchedAt.IsZero():
		// 从未成功拉取（仍在使用内置快照）且已记录失败。
		out[0].Severity = "warning"
		reason := firstNonEmpty(rec.LastError, "未知错误")
		out[0].Detail = "最后成功时间：从未成功；失败原因：" + reason
		out[0].message = out[0].Detail
		if !rec.FailedAt.IsZero() {
			out[0].UpdatedAt = rec.FailedAt.UTC()
		}
	case now.UTC().Sub(rec.FetchedAt) > cfRangesStaleAfter:
		out[0].Severity = "warning"
		lastOK := rec.FetchedAt.Local().Format("2006-01-02 15:04")
		reason := firstNonEmpty(rec.LastError, "超过 24 小时未成功更新")
		out[0].Detail = "最后成功时间：" + lastOK + "；失败原因：" + reason
		out[0].message = out[0].Detail
		out[0].UpdatedAt = rec.FetchedAt.UTC()
	default:
		out[0].UpdatedAt = rec.FetchedAt.UTC()
	}
	appendResolveAlert()
	return out, nil
}
