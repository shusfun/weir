package center

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

const (
	cfWAFPhaseCustom = "http_request_firewall_custom"
	cfWAFSkipRef     = "weir-sub-skip"
	cfWAFSkipDesc    = "Weir: 订阅路由跳过 WAF/Bot"
	cfWAFFreePlanMax = 5
	cfWAFFreeBotNote = "免费套餐的 Bot Fight Mode 不能被规则跳过，如订阅仍被拦请在 CF 控制台关闭 Bot Fight Mode"
)

type cfWAFRule struct {
	ID          string `json:"id"`
	Ref         string `json:"ref"`
	Description string `json:"description"`
	Expression  string `json:"expression"`
	Action      string `json:"action"`
}

type cfWAFRuleset struct {
	ID    string      `json:"id"`
	Rules []cfWAFRule `json:"rules"`
}

func cfWAFTargetHosts(mainHost, testHost string) []string {
	var hosts []string
	seen := map[string]bool{}
	for _, raw := range []string{mainHost, testHost} {
		h := normalizedHost(raw)
		if h == "" || seen[h] {
			continue
		}
		seen[h] = true
		hosts = append(hosts, h)
	}
	return hosts
}

func cfWAFSkipExpression(hosts []string) string {
	quoted := make([]string, 0, len(hosts))
	for _, h := range hosts {
		quoted = append(quoted, strconv.Quote(normalizedHost(h)))
	}
	return fmt.Sprintf(`(http.host in {%s} and starts_with(http.request.uri.path, "/sub/"))`, strings.Join(quoted, " "))
}

func cfWAFSkipRulePayload(hosts []string) map[string]any {
	return map[string]any{
		"ref":         cfWAFSkipRef,
		"description": cfWAFSkipDesc,
		"expression":  cfWAFSkipExpression(hosts),
		"action":      "skip",
		"action_parameters": map[string]any{
			"ruleset": "current",
			"phases": []string{
				"http_ratelimit",
				"http_request_firewall_managed",
				"http_request_sbfm",
			},
			"products": []string{
				"zoneLockdown",
				"uaBlock",
				"bic",
				"hot",
				"securityLevel",
				"rateLimit",
				"waf",
			},
		},
		"enabled": true,
	}
}

func (s *Server) wafCFCenterAccess(c *gin.Context) {
	var req struct {
		Action string `json:"action"`
	}
	if !bindAdminSettings(c, &req) {
		return
	}
	if req.Action != "install" && req.Action != "uninstall" {
		failure(c, 400, "invalid_request")
		return
	}
	ctx := c.Request.Context()
	stage := "cf.center.waf." + req.Action
	var err error
	finish := operationStage(ctx, stage)
	defer func() { finish(err) }()

	var view gin.H
	err = s.Store.Lock.Do(ctx, cfAccountKey, func(ctx context.Context) error {
		a, mainHost, err := s.requireCFAccountAndOrigin(ctx)
		if err != nil {
			return err
		}
		st, err := s.readCFCenterAccessStored(ctx)
		if err != nil {
			return err
		}
		if req.Action == "install" {
			err = s.installCFWAFSkipRule(ctx, a, &st, mainHost)
		} else {
			err = s.uninstallCFWAFSkipRule(ctx, a, &st)
		}
		if err != nil {
			return err
		}
		st.LastError = ""
		if err := s.saveCFCenterAccessStored(ctx, st); err != nil {
			return err
		}
		view = s.cfCenterAccessView(ctx, a, st)
		return nil
	})
	if err != nil {
		s.audit(c, stage, cfCenterAccessKey+":waf", "failed")
		respondCFCenterErr(c, err)
		return
	}
	s.audit(c, stage, cfCenterAccessKey+":waf", "ok")
	c.JSON(200, view)
}

func (s *Server) installCFWAFSkipRule(ctx context.Context, a cfAccount, st *cfCenterAccessStored, mainHost string) error {
	if !isCFHostnameInZone(a.ZoneName, mainHost) {
		return newCFCenterError(422, "cf_host_out_of_zone", fmt.Sprintf("中心主机名 %s 不在当前 Cloudflare 区域（%s）内", mainHost, a.ZoneName), nil)
	}
	if st.TestHostname != "" && !isCFHostnameInZone(a.ZoneName, st.TestHostname) {
		return newCFCenterError(422, "cf_host_out_of_zone", fmt.Sprintf("测试子域名 %s 不在当前 Cloudflare 区域（%s）内", st.TestHostname, a.ZoneName), nil)
	}

	probe := s.cfProbeZone(ctx, a, st.WAF)
	s.applyProbeToStored(st, probe)
	if len(probe.missing) > 0 {
		pe := cfMissingPermErr(probe.missing)
		s.saveCFCenterLastError(ctx, *st, pe.msg)
		return pe
	}

	hosts := cfWAFTargetHosts(mainHost, st.TestHostname)
	rulePayload := cfWAFSkipRulePayload(hosts)
	now := time.Now().UTC()

	var rulesetID, ruleID string
	if probe.rulesetMissing {
		entrypointPath := "/zones/" + url.PathEscape(a.ZoneID) + "/rulesets/phases/" + cfWAFPhaseCustom + "/entrypoint"
		var out cfWAFRuleset
		body := map[string]any{"rules": []map[string]any{rulePayload}}
		if err := s.cfAPI(ctx, a.Token, http.MethodPut, entrypointPath, body, &out); err != nil {
			return s.handleCFWAFWriteErr(ctx, st, err)
		}
		rulesetID = out.ID
		ruleID = findCFWAFRuleIDByRef(out.Rules, cfWAFSkipRef)
		if rulesetID == "" || ruleID == "" {
			msg := "Cloudflare 创建 WAF 规则集后未返回有效 ID"
			st.WAFStatus = "error"
			st.WAFError = msg
			s.saveCFCenterLastError(ctx, *st, msg)
			return newCFCenterError(502, "cloudflare_failed", msg, nil)
		}
	} else {
		rulesetID = probe.ruleset.ID
		if rulesetID == "" {
			msg := "Cloudflare WAF 规则集缺少 ID"
			st.WAFStatus = "error"
			st.WAFError = msg
			s.saveCFCenterLastError(ctx, *st, msg)
			return newCFCenterError(502, "cloudflare_failed", msg, nil)
		}
		existingRuleID := findCFWAFRuleIDByRef(probe.ruleset.Rules, cfWAFSkipRef)
		if existingRuleID != "" {
			if err := s.cfPatchWAFSkipRule(ctx, a, rulesetID, existingRuleID, hosts); err != nil {
				return s.handleCFWAFWriteErr(ctx, st, err)
			}
			ruleID = existingRuleID
		} else {
			if probe.zone.Plan == "free" && len(probe.ruleset.Rules) >= cfWAFFreePlanMax {
				msg := "免费套餐自定义规则已满 5 条"
				s.saveCFCenterLastError(ctx, *st, msg)
				return newCFCenterError(422, "cf_plan_limit", msg, nil)
			}
			rulePayload["position"] = map[string]any{"index": 1}
			addPath := "/zones/" + url.PathEscape(a.ZoneID) + "/rulesets/" + url.PathEscape(rulesetID) + "/rules"
			var raw json.RawMessage
			if err := s.cfAPI(ctx, a.Token, http.MethodPost, addPath, rulePayload, &raw); err != nil {
				return s.handleCFWAFWriteErr(ctx, st, err)
			}
			ruleID = extractCreatedCFWAFRuleID(raw, cfWAFSkipRef)
			if ruleID == "" {
				msg := "Cloudflare 创建 WAF 跳过规则后未返回规则 ID"
				st.WAFStatus = "error"
				st.WAFError = msg
				s.saveCFCenterLastError(ctx, *st, msg)
				return newCFCenterError(502, "cloudflare_failed", msg, nil)
			}
		}
	}

	st.WAF = &cfWAFSkipState{
		RulesetID:   rulesetID,
		RuleID:      ruleID,
		Hosts:       hosts,
		InstalledAt: now,
	}
	st.WAFStatus = "installed"
	st.WAFError = ""
	return nil
}

func (s *Server) uninstallCFWAFSkipRule(ctx context.Context, a cfAccount, st *cfCenterAccessStored) error {
	if st.Main != nil && st.Main.Proxied {
		return newCFCenterError(409, "cf_waf_in_use", "主域名仍经 CF，先关闭主域名橙云", nil)
	}
	if st.WAF == nil || st.WAF.RuleID == "" {
		st.WAF = nil
		st.WAFStatus = "not_installed"
		st.WAFError = ""
		return nil
	}

	probe := s.cfProbeZone(ctx, a, st.WAF)
	s.applyProbeToStored(st, probe)
	if slices.Contains(probe.missing, cfPermWAFEdit) {
		pe := cfMissingPermErr([]string{cfPermWAFEdit})
		s.saveCFCenterLastError(ctx, *st, pe.msg)
		return pe
	}

	rulesetID := st.WAF.RulesetID
	ruleID := st.WAF.RuleID
	if rulesetID == "" {
		rulesetID = probe.ruleset.ID
	}
	if rulesetID == "" {
		if !probe.rulesetMissing {
			msg := probe.wafError
			if msg == "" {
				msg = "无法确认 Cloudflare WAF 规则集状态，已保留本地记录"
			}
			st.WAFStatus = "error"
			st.WAFError = msg
			s.saveCFCenterLastError(ctx, *st, msg)
			return newCFCenterError(502, "cloudflare_failed", msg, nil)
		}
		st.WAF = nil
		st.WAFStatus = "not_installed"
		st.WAFError = ""
		return nil
	}
	var rs cfWAFRuleset
	rsPath := "/zones/" + url.PathEscape(a.ZoneID) + "/rulesets/" + url.PathEscape(rulesetID)
	err := s.cfAPI(ctx, a.Token, http.MethodGet, rsPath, nil, &rs)
	if err != nil {
		var apiErr *cfAPIError
		if errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound {
			st.WAF = nil
			st.WAFStatus = "not_installed"
			st.WAFError = ""
			return nil
		}
		return s.handleCFWAFWriteErr(ctx, st, err)
	}
	var targetRule *cfWAFRule
	for i := range rs.Rules {
		if rs.Rules[i].ID == ruleID {
			targetRule = &rs.Rules[i]
			break
		}
	}
	if targetRule == nil {
		st.WAF = nil
		st.WAFStatus = "not_installed"
		st.WAFError = ""
		return nil
	}
	if targetRule.Ref != cfWAFSkipRef {
		msg := "目标 WAF 规则标识不匹配（非 Weir 创建），已拒绝删除"
		s.saveCFCenterLastError(ctx, *st, msg)
		return newCFCenterError(409, "cf_rule_not_owned", msg, nil)
	}

	delPath := "/zones/" + url.PathEscape(a.ZoneID) + "/rulesets/" + url.PathEscape(rulesetID) + "/rules/" + url.PathEscape(ruleID)
	if err := s.cfAPI(ctx, a.Token, http.MethodDelete, delPath, nil, nil); err != nil {
		var apiErr *cfAPIError
		if !(errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound) {
			return s.handleCFWAFWriteErr(ctx, st, err)
		}
	}

	st.WAF = nil
	st.WAFStatus = "not_installed"
	st.WAFError = ""
	return nil
}

func (s *Server) cfPatchWAFSkipRule(ctx context.Context, a cfAccount, rulesetID, ruleID string, hosts []string) error {
	path := "/zones/" + url.PathEscape(a.ZoneID) + "/rulesets/" + url.PathEscape(rulesetID) + "/rules/" + url.PathEscape(ruleID)
	return s.cfAPI(ctx, a.Token, http.MethodPatch, path, cfWAFSkipRulePayload(hosts), nil)
}

func (s *Server) handleCFWAFWriteErr(ctx context.Context, st *cfCenterAccessStored, err error) error {
	if cfPermissionDenied(err) {
		if !slices.Contains(st.Missing, cfPermWAFEdit) {
			st.Missing = append(st.Missing, cfPermWAFEdit)
		}
		pe := cfMissingPermErr([]string{cfPermWAFEdit})
		st.WAFStatus = "error"
		st.WAFError = pe.msg
		s.saveCFCenterLastError(ctx, *st, pe.msg)
		return pe
	}
	st.WAFStatus = "error"
	st.WAFError = trimErr(err)
	s.saveCFCenterLastError(ctx, *st, trimErr(err))
	return err
}

func findCFWAFRuleIDByRef(rules []cfWAFRule, ref string) string {
	for _, r := range rules {
		if r.Ref == ref && r.ID != "" {
			return r.ID
		}
	}
	return ""
}

func extractCreatedCFWAFRuleID(raw json.RawMessage, ref string) string {
	if len(raw) == 0 {
		return ""
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil { // json-err-tolerated: optional rule id extraction; caller falls back to empty when absent
		slog.Warn("decode cloudflare waf created rule fields failed", "err", sanitizeReasonError(err))
		return ""
	}
	if _, isRuleset := fields["rules"]; isRuleset {
		var rs cfWAFRuleset
		if err := json.Unmarshal(raw, &rs); err != nil { // json-err-tolerated: optional rule id extraction; caller falls back to empty when absent
			slog.Warn("decode cloudflare waf ruleset failed", "err", sanitizeReasonError(err))
			return ""
		}
		return findCFWAFRuleIDByRef(rs.Rules, ref)
	}
	var single cfWAFRule
	if err := json.Unmarshal(raw, &single); err == nil && single.ID != "" && single.Ref == ref {
		return single.ID
	}
	return ""
}
