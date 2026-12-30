package center

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/shusfun/weir/internal/netbucket"
	"github.com/shusfun/weir/internal/nodeprobe"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/edgeprobesample"
	"github.com/shusfun/weir/internal/store/ent/gate"
)

var edgeProbeHTTPStatusRE = regexp.MustCompile(`(?i)(?:http|status)[^0-9]{0,8}([1-5][0-9]{2})`)

func truncateRunes(s string, max int) string {
	if max <= 0 || utf8.RuneCountInString(s) <= max {
		return s
	}
	out := make([]rune, 0, max)
	for _, r := range s {
		if len(out) >= max {
			break
		}
		out = append(out, r)
	}
	return string(out)
}

func classifyProbeSampleOutcome(r nodeTestResult, probeErr error) (stage string, httpStatus int, bytesCount, durationMS int64, ok bool, why string) {
	ok = r.Status == "passed"
	bytesCount = r.TCP.Bytes
	if bytesCount <= 0 && r.UDP.Bytes > 0 {
		bytesCount = r.UDP.Bytes
	}
	durationMS = r.TCP.LatencyMS
	if durationMS <= 0 && r.UDP.LatencyMS > 0 {
		durationMS = r.UDP.LatencyMS
	}
	why = truncateRunes(safeCheckOutput(r.Why), 255)
	combined := r.TCP.Why + " " + r.Why
	if probeErr != nil {
		combined += " " + probeErr.Error()
		var nf nodeprobe.Failure
		if errors.As(probeErr, &nf) && nf.Stage != "" {
			stage = nf.Stage
		}
	}
	if stage == "" {
		stage = strings.TrimSpace(r.Stage)
	}
	if m := edgeProbeHTTPStatusRE.FindStringSubmatch(combined); len(m) == 2 {
		if code, err := strconv.Atoi(m[1]); err == nil && code >= 100 && code <= 599 {
			httpStatus = code
		}
	}
	if ok {
		if stage == "" {
			stage = "ok"
		}
		if httpStatus == 0 {
			httpStatus = 200
		}
		return stage, httpStatus, bytesCount, durationMS, true, why
	}
	if httpStatus > 0 && stage == "" {
		stage = "http"
	}
	if stage == "" {
		lower := strings.ToLower(combined)
		switch {
		// nodeprobe 已按内核日志归因的拨号失败优先，避免日志里顺带出现的 tls 字样把它改判成握手失败。
		case strings.Contains(combined, "连接节点超时") || strings.Contains(combined, "连接节点失败"):
			stage = "dial"
		case strings.Contains(lower, "tls") || strings.Contains(lower, "x509") || strings.Contains(lower, "certificate"):
			stage = "tls"
		case strings.Contains(lower, "ws") || strings.Contains(lower, "websocket") || strings.Contains(lower, "http"):
			stage = "http"
		case strings.Contains(lower, "dial") || strings.Contains(lower, "timeout") || strings.Contains(lower, "refused"):
			stage = "dial"
		case r.UDP.Status == "failed" && r.TCP.Status == "passed":
			stage = "udp"
		default:
			stage = "probe"
		}
	}
	return stage, httpStatus, bytesCount, durationMS, false, why
}

func (s *Server) recordNodeProbeHistory(ctx context.Context, n *ent.Node, r nodeTestResult) error {
	if s == nil || s.Store == nil || s.Store.Ent == nil || n == nil || n.GateID <= 0 {
		return nil
	}
	if r.Status != "passed" && r.Status != "failed" && r.Status != "unknown" {
		return nil
	}
	at := r.At.UTC()
	if at.IsZero() {
		at = time.Now().UTC()
	}
	create := s.Store.Ent.NodeProbeHistory.Create().
		SetGateID(n.GateID).
		SetNodeID(n.ID).
		SetNodeName(n.Name).
		SetAt(at).
		SetStatus(r.Status).
		SetUDPStatus(r.UDP.Status).
		SetLocation(r.Location).
		SetWhy(nodeprobe.CondenseLog(safeCheckOutput(r.Why), 500))
	if r.TCP.LatencyMS > 0 || r.TCP.Status == "passed" {
		create.SetTCPMs(float64(r.TCP.LatencyMS))
	}
	probeBps := r.ProbeBps
	if probeBps == nil {
		_, _, probeBps, _, _ = candidateProbeView(&r)
	}
	if probeBps != nil && *probeBps > 0 {
		create.SetProbeBps(*probeBps)
	}
	if r.ExecutionGateID > 0 {
		create.SetExecutionGateID(r.ExecutionGateID)
	}
	return create.Exec(ctx)
}

func (s *Server) recordEdgeProbeSample(ctx context.Context, n *ent.Node, c *ent.EdgeCandidate, r nodeTestResult, probeErr error) error {
	if s == nil || s.Store == nil || s.Store.Ent == nil || n == nil || c == nil {
		return nil
	}
	stage, httpStatus, bytesCount, durationMS, ok, why := classifyProbeSampleOutcome(r, probeErr)
	vantage := edgeprobesample.VantageCenter
	execBucketID := ""
	if r.ExecutionGateID > 0 {
		execGate, err := s.Store.Ent.Gate.Get(ctx, r.ExecutionGateID)
		if err == nil {
			if execGate.Role == gate.RoleScout {
				vantage = edgeprobesample.VantageLocalScout
			} else {
				vantage = edgeprobesample.VantageOverseasGate
			}
			if b := s.lookupBucketInMemory(execGate.PublicHost); b != "" && b != netbucket.BucketUnknown {
				execBucketID = b
			}
		} else {
			vantage = edgeprobesample.VantageOverseasGate
		}
	}
	at := r.At.UTC()
	if at.IsZero() {
		at = time.Now().UTC()
	}
	return s.Store.Ent.EdgeProbeSample.Create().
		SetNodeID(n.ID).
		SetCandidateCode(strings.ToLower(strings.TrimSpace(c.Code))).
		SetVantage(vantage).
		SetExecutorGateID(r.ExecutionGateID).
		SetExecutorBucketID(execBucketID).
		SetStage(stage).
		SetHTTPStatus(httpStatus).
		SetBytes(bytesCount).
		SetDurationMs(durationMS).
		SetOk(ok).
		SetWhy(why).
		SetAt(at).
		Exec(ctx)
}
