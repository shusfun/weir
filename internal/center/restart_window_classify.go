package center

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"strconv"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/audit"
	"github.com/shusfun/weir/packages/contracts"
)

// securityRevisionSources 是安全事件收紧对应的 config.revision 审计 source 白名单。
// 当前 WithRevisionCause 调用方（browser.test.* / proxy.* / probe.* / exit.delete /
// gate.delete / node.* / chain.delete / scenario.apply）均不直接产出这些 source；
// 凭据撤权、删除、轮换密钥已由投影比对识别为 security。
var securityRevisionSources = map[string]bool{
	"defense.auto.apply":      true,
	"defense.tighten.confirm": true,
	"defense.block":           true,
	"defense.promote":         true,
}

// gateDeliveredProjection 只保存配置结构摘要与活跃凭据的密钥摘要，不存储明文凭据。
type gateDeliveredProjection struct {
	Revision     int64             `json:"revision"`
	ShapeDigest  string            `json:"shape_digest"`
	InboundCount int               `json:"inbound_count"`
	Observable   bool              `json:"observable"`
	ActiveCreds  map[string]string `json:"active_creds"`
}

func restartSHA256Hex(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func projectGateConfig(cfg contracts.GateConfig, now time.Time) (gateDeliveredProjection, error) {
	stripped := cfg
	stripped.Revision = 0
	stripped.TraceID = ""
	stripped.Version = ""
	stripped.ExecutionSeq = 0
	stripped.Budgets = nil
	stripped.ForceDisconnect = nil
	stripped.CertOnly = false
	stripped.ExecutionOnly = false
	stripped.Credentials = nil
	raw, err := json.Marshal(stripped)
	if err != nil {
		return gateDeliveredProjection{}, err
	}
	creds := make(map[string]string, len(cfg.Credentials))
	for _, cred := range cfg.Credentials {
		if cred.Internal || cred.Revoke != "" || !cred.InWindow(now) {
			continue
		}
		creds[cred.StatsKey] = restartSHA256Hex([]byte(cred.UUID + "\x00" + cred.Password))
	}
	return gateDeliveredProjection{
		Revision:     cfg.Revision,
		ShapeDigest:  restartSHA256Hex(raw),
		InboundCount: len(cfg.Inbounds),
		Observable:   len(cfg.Observers) > 0,
		ActiveCreds:  creds,
	}, nil
}

func classifyProjectionChange(prev, next gateDeliveredProjection) string {
	if prev.ShapeDigest == next.ShapeDigest {
		return gateChangeUsersOnly
	}
	for key, oldDigest := range prev.ActiveCreds {
		newDigest, ok := next.ActiveCreds[key]
		if !ok || newDigest != oldDigest {
			return gateChangeSecurity
		}
	}
	// 上一份下发配置没有任何入站时，没有现有连接可断，新增入站直接放行。
	if prev.InboundCount == 0 && next.InboundCount > 0 {
		return gateChangeUsersOnly
	}
	return gateChangeRestart
}

func classifyGateChange(prev, next contracts.GateConfig) string {
	return classifyGateChangeAt(prev, next, time.Now().UTC())
}

func classifyGateChangeAt(prev, next contracts.GateConfig, now time.Time) string {
	p, err := projectGateConfig(prev, now)
	if err != nil {
		return gateChangeSecurity
	}
	n, err := projectGateConfig(next, now)
	if err != nil {
		return gateChangeSecurity
	}
	return classifyProjectionChange(p, n)
}

func auditInt64(v any) (int64, bool) {
	switch n := v.(type) {
	case float64:
		if math.IsNaN(n) || math.IsInf(n, 0) || math.Trunc(n) != n {
			return 0, false
		}
		if n < -9223372036854775808.0 || n >= 9223372036854775808.0 {
			return 0, false
		}
		return int64(n), true
	case int:
		return int64(n), true
	case int64:
		return n, true
	case json.Number:
		i, err := n.Int64()
		return i, err == nil
	case string:
		i, err := strconv.ParseInt(n, 10, 64)
		return i, err == nil
	default:
		return 0, false
	}
}

func (s *Server) hasSecurityRevisionSource(ctx context.Context, gid int, deliveredRev, targetRev int64) (bool, string, error) {
	rows, err := s.Store.Ent.Audit.Query().
		Where(audit.ActionEQ("config.revision"), audit.TargetEQ("gate:"+itoa(gid))).
		Order(ent.Desc(audit.FieldID)).
		Limit(securityRevisionAuditLimit).
		All(ctx)
	if err != nil {
		return false, "", err
	}
	reachedDelivered := false
	for _, row := range rows {
		rev, ok := auditInt64(row.Detail["new_revision"])
		if !ok {
			return true, securitySourceUnparsedReason, nil
		}
		if rev <= deliveredRev {
			reachedDelivered = true
			break
		}
		if rev > targetRev {
			continue
		}
		src, _ := row.Detail["source"].(string)
		if securityRevisionSources[src] {
			return true, securitySourceReason, nil
		}
	}
	if len(rows) == securityRevisionAuditLimit && !reachedDelivered {
		return true, securitySourceWindowExceededReason, nil
	}
	return false, "", nil
}
