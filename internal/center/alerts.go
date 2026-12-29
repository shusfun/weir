package center

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/shusfun/weir/internal/selfupdate"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/certificate"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/setting"
	"github.com/shusfun/weir/internal/store/ent/subsource"
	"github.com/shusfun/weir/internal/store/ent/user"
	"github.com/shusfun/weir/internal/subgroup"
	"github.com/shusfun/weir/packages/contracts"
)

const (
	alertRulesKey           = "alert-rules"
	alertGateOffline        = "gate_offline"
	alertVPSTraffic         = "gate_traffic"
	alertUserQuota          = "user_quota"
	alertUserExpiry         = "user_expiry"
	alertSourceExpiry       = "source_expiry"
	alertSubscriptionSource = "source_failed"
	alertGateExpiry         = "gate_expiry"
	alertExitExpiry         = "exit_expiry"
	alertCertificate        = "cert_expiry"
	alertCertificateFailed  = "cert_failed"
	alertTask               = "task_failed"
	alertAI                 = "ai_down"
	alertUpdateFailed       = "update_failed"
	alertSecurityTighten    = "security_tighten"
	alertTrafficLeak        = "traffic_leak"
)

var periodicAlertLabels = map[string]string{
	"refresh-sources": "刷新订阅源",
	"auto-backup":     "自动备份",
	"renew-certs":     "续签证书",
	"daily-brief":     "每日简报",
	"pool-replenish":  "池补位检查",
}

var alertRegistry = []string{
	alertGateOffline, alertVPSTraffic, alertUserQuota, alertUserExpiry, alertSourceExpiry, alertSubscriptionSource,
	alertGateExpiry, alertExitExpiry, alertCertificate, alertCertificateFailed, alertTask, alertAI,
	alertUpdateFailed, alertSecurityTighten, alertTrafficLeak, alertSubPullGap, alertSubProtectedDirect, alertCFRangesStale, alertCFEdgeGateResolve,
	alertPoolSinglePoint,
	alertAutoOptimizeCircuitOpen, alertAutoOptimizeRollbackFailed, alertAutoOptimizeRolledBack,
}

type ChannelRule struct {
	Bell     bool `json:"bell"`
	Telegram bool `json:"telegram"`
	Email    bool `json:"email"`
}

type AlertRules struct {
	Rules                   map[string]ChannelRule `json:"rules"`
	VPSTrafficWarnPercent   int                    `json:"vps_traffic_warn_percent"`
	VPSTrafficCritPercent   int                    `json:"vps_traffic_crit_percent"`
	TrafficLeakThresholdMiB int                    `json:"traffic_leak_threshold_mib"`
	RecoveryNotify          bool                   `json:"recovery_notify"`
}

func defaultAlertRules() AlertRules {
	rules := make(map[string]ChannelRule, len(alertRegistry))
	for _, kind := range alertRegistry {
		rules[kind] = ChannelRule{Bell: true, Telegram: true}
	}
	return AlertRules{
		Rules:                   rules,
		VPSTrafficWarnPercent:   80,
		VPSTrafficCritPercent:   95,
		TrafficLeakThresholdMiB: defaultTrafficLeakThresholdMiB,
		RecoveryNotify:          true,
	}
}

func (s *Server) alertRules(ctx context.Context) (AlertRules, error) {
	cfg := defaultAlertRules()
	row, err := s.Store.Ent.Setting.Query().Where(setting.KeyEQ(alertRulesKey)).Only(ctx)
	if ent.IsNotFound(err) {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	raw, err := json.Marshal(row.Value)
	if err != nil {
		return cfg, err
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return cfg, err
	}
	if cfg.Rules == nil {
		cfg.Rules = make(map[string]ChannelRule, len(alertRegistry))
	}
	for _, kind := range alertRegistry {
		if _, ok := cfg.Rules[kind]; !ok {
			cfg.Rules[kind] = ChannelRule{Bell: true, Telegram: true}
		}
	}
	if cfg.TrafficLeakThresholdMiB <= 0 {
		cfg.TrafficLeakThresholdMiB = defaultTrafficLeakThresholdMiB
	}
	return cfg, nil
}

func (s *Server) alertRoutes(admin *gin.RouterGroup) {
	admin.GET("/settings/alert-rules", s.getAlertRules)
	admin.PUT("/settings/alert-rules", s.putAlertRules)
	admin.GET("/alerts", s.listAlerts)
	admin.GET("/traffic-leaks", s.listTrafficLeaks)
	admin.POST("/traffic-leaks/dismiss", s.batchDismissTrafficLeaks)
	admin.POST("/traffic-leaks/:gateID/:statsKey/dismiss", s.dismissTrafficLeak)
}

func (s *Server) getAlertRules(c *gin.Context) {
	cfg, err := s.alertRules(c.Request.Context())
	if err != nil {
		failInternal(c, 503, "alert_rules_unavailable", err)
		return
	}
	c.JSON(200, cfg)
}

func (s *Server) putAlertRules(c *gin.Context) {
	cfg := defaultAlertRules()
	if !bind(c, &cfg) {
		return
	}
	if cfg.VPSTrafficWarnPercent < 1 || cfg.VPSTrafficWarnPercent >= cfg.VPSTrafficCritPercent || cfg.VPSTrafficCritPercent > 100 {
		failure(c, 422, "invalid_alert_rules")
		return
	}
	if cfg.TrafficLeakThresholdMiB < 1 || cfg.TrafficLeakThresholdMiB > 10240 {
		failure(c, 422, "invalid_alert_rules")
		return
	}
	if cfg.Rules == nil {
		failure(c, 422, "invalid_alert_rules")
		return
	}
	for kind := range cfg.Rules {
		if !slices.Contains(alertRegistry, kind) {
			failure(c, 422, "invalid_alert_kind")
			return
		}
	}
	cfgMap, encErr := toMap(cfg)
	if encErr != nil {
		failInternal(c, 500, "encode_failed", encErr)
		return
	}
	if err := s.Store.Ent.Setting.Create().SetKey(alertRulesKey).SetValue(cfgMap).
		OnConflictColumns(setting.FieldKey).UpdateNewValues().Exec(c.Request.Context()); err != nil {
		failInternal(c, 503, "alert_rules_unavailable", err)
		return
	}
	c.JSON(200, cfg)
}

type alertItem struct {
	ID         string    `json:"id"`
	Kind       string    `json:"kind"`
	Severity   string    `json:"severity"`
	Title      string    `json:"title"`
	Detail     string    `json:"detail,omitempty"`
	ObjectType string    `json:"object_type,omitempty"`
	ObjectID   int       `json:"object_id"`
	ObjectName string    `json:"object_name,omitempty"`
	Href       string    `json:"href,omitempty"`
	UpdatedAt  time.Time `json:"updated_at"`
}

type alertCondition struct {
	alertItem
	message          string
	noticeID         string
	notifyName       string
	unknown          bool
	silent           bool
	protectionOutbox bool
	expiresAt        *time.Time
	renewalCycle     string
	expiryLoaded     bool
}

func newAlert(now time.Time, kind, severity, objectType string, id int, name, label, reason, href string) alertCondition {
	key := kind + ":" + objectType
	if id != 0 {
		key += ":" + itoa(id)
	}
	return alertCondition{
		alertItem: alertItem{ID: key, Kind: kind, Severity: severity, Title: label, Detail: reason,
			ObjectType: objectType, ObjectID: id, ObjectName: name, Href: href, UpdatedAt: now.UTC()},
	}
}

func (s *Server) listAlerts(c *gin.Context) {
	ctx := c.Request.Context()
	rules, err := s.alertRules(ctx)
	if err != nil {
		failInternal(c, 503, "alerts_unavailable", err)
		return
	}
	active, err := s.alertConditions(ctx, time.Now(), rules)
	if err != nil {
		failInternal(c, 503, "alerts_unavailable", err)
		return
	}
	items := make([]alertItem, 0)
	for _, alert := range active {
		if alert.Severity != "" && rules.Rules[alert.Kind].Bell {
			items = append(items, alert.alertItem)
		}
	}
	for _, a := range s.activeEdgeNoSpareAlerts(ctx) {
		name := firstNonEmpty(a.PoolName, "入口池 #"+itoa(a.PoolID))
		items = append(items, alertItem{
			ID:         edgeNoSpareAlertKey(a.PoolID),
			Kind:       "edge_no_spare",
			Severity:   "warning",
			Title:      fmt.Sprintf("优选入口池「%s」无健康备胎可替换", name),
			Detail:     fmt.Sprintf("唯一活跃候选 %s 触及隔离门槛但无健康 shadow 备胎，已保持现有通路；请补充候选。", a.CandidateCode),
			ObjectType: "edge_pool",
			ObjectID:   a.PoolID,
			ObjectName: name,
			Href:       "/edge-pools",
			UpdatedAt:  a.UpdatedAt,
		})
	}
	c.JSON(200, gin.H{"items": items})
}

func alertNotices(conditions []alertCondition, rules AlertRules) (out []Notice) {
	for _, a := range conditions {
		if a.Severity == "" || !rules.Rules[a.Kind].Bell {
			continue
		}
		n := Notice{ID: firstNonEmpty(a.noticeID, a.ID), Level: "warn", Title: a.Title, Detail: a.Detail,
			Extra: map[string]any{"kind": a.Kind, "severity": a.Severity, "object_id": a.ObjectID}}
		if a.Kind == alertUpdateFailed {
			n.Action = &NoticeAction{Kind: "update", Label: "查看"}
		} else if a.Href != "" {
			n.Action = &NoticeAction{Kind: "open", Label: "查看", To: a.Href}
		}
		out = append(out, n)
	}
	return out
}

func (s *Server) alertConditions(ctx context.Context, now time.Time, rules AlertRules) ([]alertCondition, error) {
	cfg, err := s.notifySettings(ctx)
	if err != nil {
		return nil, err
	}
	out, err := s.certificateAlertConditions(ctx, now)
	if err != nil {
		return nil, err
	}

	gates, err := s.Store.Ent.Gate.Query().Where(gate.StatusEQ(gate.StatusActive)).Order(gate.ByID()).All(ctx)
	if err != nil {
		return nil, err
	}
	for _, g := range gates {
		href := "/gates?gate=" + itoa(g.ID)
		seen, err := s.effectiveGateSeenAt(ctx, g)
		if err != nil {
			return nil, err
		}
		offline := newAlert(now, alertGateOffline, "", "gate", g.ID, g.Name, "VPS「"+g.Name+"」已离线", "", href)
		offline.silent, offline.unknown = !cfg.GateOffline, seen == nil
		if !offline.silent && !offline.unknown && now.Sub(*seen) > 5*time.Minute {
			offline.Severity, offline.UpdatedAt = "warning", seen.UTC()
			offline.Detail = "最近心跳 " + seen.Local().Format("01-02 15:04")
			offline.message = "已离线，" + offline.Detail
		}
		expires := expiryAlert(now, alertGateExpiry, "gate", g.ID, g.Name, href, g.ExpiresAt, effectiveNotifyDays(cfg.GateExpiry, 3))
		expires.notifyName = "VPS #" + itoa(g.ID)
		expires.expiresAt = g.ExpiresAt
		expires.renewalCycle = g.RenewalCycle
		expires.expiryLoaded = true
		out = append(out, offline, expires)
		trafficCfg, usage, err := readGateTraffic(ctx, s.Store.Ent, g.ID)
		if err != nil {
			return nil, err
		}
		a := newAlert(now, alertVPSTraffic, "", "gate", g.ID, g.Name, g.Name+" 供应商流量提醒", "", "/gates?gate="+itoa(g.ID)+"&traffic="+itoa(g.ID))
		start, _ := networkPeriod(now, trafficCfg.ResetDay)
		a.unknown = trafficCfg.Quota > 0 && (usage.ObservedAt.IsZero() || !usage.Start.Equal(start))
		if trafficCfg.Quota > 0 && !a.unknown {
			used := billedNetworkBytes(trafficCfg, usage)
			percent := float64(used) * 100 / float64(trafficCfg.Quota)
			if percent >= float64(rules.VPSTrafficCritPercent) {
				a.Severity = "critical"
			} else if percent >= float64(rules.VPSTrafficWarnPercent) {
				a.Severity = "warning"
			}
			a.UpdatedAt = usage.ObservedAt.UTC()
			a.Detail = fmt.Sprintf("当前用量 %.1f%%（%s / %s）", percent, subgroup.FormatBytes(int64(min(used, 1<<63-1))), subgroup.FormatBytes(int64(min(trafficCfg.Quota, 1<<63-1))))
			if a.Severity != "" {
				if now.Sub(usage.ObservedAt) > gateOnlineTTL {
					a.Detail += "；观测已过期，显示最后累计值"
				}
				a.Detail += "。网卡观测可能不完整，可按供应商账单校准"
			}
			a.message = a.Detail
		}
		a.silent = trafficCfg.Quota == 0
		out = append(out, a)
	}

	settings, err := s.subscriptionSettings(ctx)
	if err != nil {
		return nil, err
	}
	sources, err := s.Store.Ent.SubSource.Query().Select(subsource.FieldID, subsource.FieldName, subsource.FieldTitle,
		subsource.FieldEnabled, subsource.FieldUserInfo, subsource.FieldRefreshHours, subsource.FieldFetchedAt, subsource.FieldLastError, subsource.FieldLastAttemptAt).
		Order(subsource.ByID()).All(ctx)
	if err != nil {
		return nil, err
	}
	for _, src := range sources {
		name := firstNonEmpty(src.Name, src.Title, "订阅源 #"+itoa(src.ID))
		a := newAlert(now, alertSubscriptionSource, "", "source", src.ID, name, "", "", "/subscriptions?tab=sources&source="+itoa(src.ID))
		a.silent = !src.Enabled
		hours := sourceRefreshHours(src, settings)
		switch {
		case !src.Enabled:
		case src.LastError != "":
			a.Severity, a.Title, a.Detail = "warning", "订阅源「"+name+"」刷新失败", "请在订阅源详情查看刷新结果。"
			a.message = "订阅源刷新失败"
			if src.LastAttemptAt != nil {
				a.UpdatedAt = src.LastAttemptAt.UTC()
			}
		case hours > 0 && src.FetchedAt != nil && now.Sub(*src.FetchedAt) >= 2*time.Duration(hours)*time.Hour:
			a.Severity, a.Title, a.Detail = "warning", "订阅源「"+name+"」长期未刷新", fmt.Sprintf("距上次成功刷新已超过 %d 小时。", 2*hours)
			a.UpdatedAt = src.FetchedAt.UTC()
			a.message = a.Detail
		default:
			a.unknown = src.FetchedAt == nil
		}
		out = append(out, a)
		var expiry *time.Time
		if seconds := parseUserInfo(src.UserInfo)["expire"]; seconds > 0 {
			expires := time.Unix(seconds, 0)
			expiry = &expires
		}
		expires := expiryAlert(now, alertSourceExpiry, "source", src.ID, name, a.Href, expiry, cfg.SourceExpiry)
		expires.silent = expires.silent || !src.Enabled
		if expires.silent {
			expires.Severity = ""
		}
		out = append(out, expires)
	}
	accounts, err := s.accountAlertConditions(ctx, now, cfg)
	if err != nil {
		return nil, err
	}
	out = append(out, accounts...)

	s.tasks.lockAndPrune(now)
	for name, f := range s.tasks.failing {
		label := firstNonEmpty(taskLabels[name], periodicAlertLabels[name])
		if label == "" || name == "check-alerts" || now.Sub(f.since) < time.Minute {
			continue
		}
		if _, grouped := s.tasks.failing["worker.maintenance"]; grouped && workerMaintenanceStep(name) {
			continue
		}
		a := newAlert(f.since, alertTask, "warning", "task", 0, label, "周期任务「"+label+"」持续失败", f.msg, "/ops/observe?tab=system")
		a.ID += ":" + name
		a.message = "周期任务持续失败"
		out = append(out, a)
	}
	s.tasks.mu.Unlock()
	ai, err := s.aiAlertConditions(ctx, now)
	if err != nil {
		return nil, err
	}
	out = append(out, ai...)
	system, err := s.systemAlertConditions(ctx, now)
	if err != nil {
		return nil, err
	}
	out = append(out, system...)
	leaks, err := s.trafficLeakAlertConditions(ctx, now)
	if err != nil {
		return nil, err
	}
	out = append(out, leaks...)
	subConds, err := s.subAlertConditions(ctx, now, cfg)
	if err != nil {
		return nil, err
	}
	out = append(out, subConds...)
	cfConds, err := s.cfAlertConditions(ctx, now)
	if err != nil {
		return nil, err
	}
	out = append(out, cfConds...)
	poolConds, err := s.poolAlertConditions(ctx, now)
	if err != nil {
		return nil, err
	}
	out = append(out, poolConds...)
	autoOptConds, err := s.autoOptimizeAlertConditions(ctx, now)
	if err != nil {
		return nil, err
	}
	out = append(out, autoOptConds...)
	slices.SortFunc(out, func(a, b alertCondition) int { return strings.Compare(a.ID, b.ID) })
	return out, nil
}

func (s *Server) certificateAlertConditions(ctx context.Context, now time.Time) ([]alertCondition, error) {
	certs, err := s.Store.Ent.Certificate.Query().Select(certificate.FieldID, certificate.FieldName, certificate.FieldDomain,
		certificate.FieldSource, certificate.FieldCertPem, certificate.FieldNotAfter, certificate.FieldStatus, certificate.FieldCreatedAt, certificate.FieldRenewedAt).
		Order(certificate.ByID()).All(ctx)
	if err != nil {
		return nil, err
	}
	var out []alertCondition
	for _, c := range certs {
		name := firstNonEmpty(c.Name, c.Domain, "证书 #"+itoa(c.ID))
		a := newAlert(now, alertCertificate, "", "certificate", c.ID, name, "", "", "/gates?certs=1&focus=cert:"+itoa(c.ID))
		switch {
		case c.Source == certificate.SourceSelfSigned:
			a.Severity, a.Title, a.Detail = "warning", "证书「"+name+"」降级为自签名", "客户端可能无法验证证书。"
			a.message = "使用自签名证书"
		case c.NotAfter != nil && !c.NotAfter.After(now):
			a.Severity, a.Title, a.Detail = "critical", "证书「"+name+"」已过期", "到期时间 "+c.NotAfter.Local().Format("2006-01-02 15:04")
			a.message = "证书已过期，" + a.Detail
		case c.NotAfter != nil && contracts.CertExpiringSoon(certNotBefore(c.CertPem), *c.NotAfter, now):
			a.Severity, a.Title, a.Detail = "warning", "证书「"+name+"」即将到期", "到期时间 "+c.NotAfter.Local().Format("2006-01-02 15:04")
			a.message = "证书即将到期，" + a.Detail
		default:
			a.unknown = c.NotAfter == nil
		}
		if c.NotAfter != nil {
			a.UpdatedAt = c.CreatedAt.UTC()
			if c.RenewedAt != nil {
				a.UpdatedAt = c.RenewedAt.UTC()
			}
		}
		out = append(out, a)
		failed := newAlert(a.UpdatedAt, alertCertificateFailed, "", "certificate", c.ID, name, "证书「"+name+"」续签失败",
			"上次自动续签未成功，请查看证书状态。", a.Href)
		if c.Status == certificate.StatusFailed && c.Source != certificate.SourceSelfSigned {
			failed.Severity, failed.message = "warning", "证书续签失败"
		}
		out = append(out, failed)
	}

	return out, nil
}

func expiryAlert(now time.Time, kind, objectType string, id int, name, href string, expires *time.Time, days int) alertCondition {
	a := newAlert(now, kind, "", objectType, id, name, "", "", href)
	a.silent = days == 0
	if a.silent || expires == nil {
		return a
	}
	status, left := computeExpiry(expires, now)
	if left == nil || *left > days {
		return a
	}
	if kind == alertUserExpiry || kind == alertSourceExpiry {
		if !expires.After(now) {
			return a
		}
	}
	a.Severity = "warning"
	when := "将于"
	if status == "expired" {
		a.Severity, when = "critical", "已于"
	}
	date := formatExpiryDate(expires)
	if kind == alertGateExpiry || kind == alertExitExpiry {
		a.noticeID = objectType + "-expiry:" + itoa(id) + ":" + date
	}
	a.message = when + " " + date + " 到期"
	a.Title, a.Detail = name+" "+a.message, a.message
	return a
}

func (s *Server) accountAlertConditions(ctx context.Context, now time.Time, cfg NotifySettings) ([]alertCondition, error) {
	users, err := s.Store.Ent.User.Query().Where(user.EnabledEQ(true), user.RoleEQ(user.RoleUser)).
		Select(user.FieldID, user.FieldName, user.FieldEmail, user.FieldQuota, user.FieldUsed, user.FieldUnlimited, user.FieldExpiresAt, user.FieldUpdatedAt).
		Order(user.ByID()).All(ctx)
	if err != nil {
		return nil, err
	}
	var out []alertCondition
	for _, u := range users {
		name := firstNonEmpty(u.Name, u.Email)
		href := "/users?user=" + itoa(u.ID)
		quota := newAlert(u.UpdatedAt, alertUserQuota, "", "user", u.ID, name, "", "", href)
		quota.notifyName = safeAlertName(u.Name, "用户 #"+itoa(u.ID))
		quota.silent = cfg.UserQuota == 0 || u.Unlimited || u.Quota <= 0
		if !quota.silent && float64(u.Used)*100/float64(u.Quota) >= float64(cfg.UserQuota) {
			quota.Severity, quota.Title = "warning", "用户「"+name+"」额度不足"
			quota.Detail = "已用 " + subgroup.FormatBytes(u.Used) + " / " + subgroup.FormatBytes(u.Quota)
			quota.message = quota.Detail
		}
		expires := expiryAlert(now, alertUserExpiry, "user", u.ID, name, href, u.ExpiresAt, cfg.UserExpiry)
		expires.notifyName = quota.notifyName
		out = append(out, quota, expires)
	}
	exits, err := s.Store.Ent.Exit.Query().Where(entexit.EnabledEQ(true), entexit.OwnerUserIDIsNil(),
		entexit.KindNotIn(entexit.KindFreedom, entexit.KindBlackhole, entexit.KindNode, entexit.KindSource)).
		Select(entexit.FieldID, entexit.FieldRemark, entexit.FieldExpiresAt, entexit.FieldRenewalCycle).Order(entexit.ByID()).All(ctx)
	if err != nil {
		return nil, err
	}
	for _, e := range exits {
		name := firstNonEmpty(e.Remark, "出口 #"+itoa(e.ID))
		a := expiryAlert(now, alertExitExpiry, "exit", e.ID, name, "/proxies?exit="+itoa(e.ID), e.ExpiresAt, effectiveNotifyDays(cfg.ExitExpiry, 3))
		a.notifyName = "出口 #" + itoa(e.ID)
		a.expiresAt = e.ExpiresAt
		a.renewalCycle = e.RenewalCycle
		a.expiryLoaded = true
		out = append(out, a)
	}
	return out, nil
}

func (s *Server) systemAlertConditions(ctx context.Context, now time.Time) ([]alertCondition, error) {
	out := []alertCondition{}
	handoff, hasHandoff := selfupdate.ReadHandoff()
	op, hasOperation := readVersionOperation(handoff, hasHandoff)
	brand := s.brandName(ctx)
	update := newAlert(now, alertUpdateFailed, "", "update", 0, brand, "上次更新没有成功", "", "/system?setting=update")
	if hasOperation && op.State == "failed" && op.Finished != nil && now.Sub(*op.Finished) < 7*24*time.Hour {
		update.Severity, update.Detail, update.UpdatedAt = "warning", redact(op.Error), op.Finished.UTC()
		update.message = "上次更新失败"
		update.noticeID = "update-failed:" + op.ID
	}
	check := s.updateCheckSnapshot()
	versionCheck := newAlert(now, alertUpdateFailed, "", "version_check", 0, brand, "版本检查失败", "", "/system?setting=update")
	versionCheck.noticeID = "weir-update-check"
	if check.Error != "" {
		versionCheck.Severity, versionCheck.Detail, versionCheck.message = "warning", redact(check.Error), "版本检查失败"
	}
	out = append(out, update, versionCheck)

	actions, err := s.protectionActions(ctx)
	if err != nil {
		return nil, err
	}
	for _, action := range actions {
		if !action.automaticOrigin() || action.RevokedAt != nil || !action.Permanent && !action.Until.After(now) {
			continue
		}
		a := newAlert(action.CreatedAt, alertSecurityTighten, "warning", "security", action.EventID, brand,
			"已临时收紧安全策略", "请在安全观测核对处置。", "/ops/observe?tab=security")
		a.ID += ":" + action.ID
		a.message = "已临时收紧安全策略"
		a.protectionOutbox = true
		out = append(out, a)
	}
	return out, nil
}

func (s *Server) aiAlertConditions(ctx context.Context, now time.Time) ([]alertCondition, error) {
	l, revision, err := s.readLayaSettings(ctx)
	if err != nil {
		return nil, err
	}
	d, err := s.dshHealth(ctx, now)
	if err != nil {
		return nil, err
	}
	layaHealth := componentHealth{State: "disabled"}
	if l.Enabled {
		if l.Mode == "gate" {
			observation, err := s.gateLayaObservation(ctx, l.GateID)
			if err != nil {
				return nil, err
			}
			layaHealth = observedComponent(observation, now)
		} else {
			layaHealth.State = "unknown"
			s.layaHealth.RLock()
			if s.layaHealth.revision == revision {
				layaHealth = observedComponent(s.layaHealth.model, now)
			}
			s.layaHealth.RUnlock()
		}
	}
	var out []alertCondition
	for _, service := range []struct {
		name, settings string
		health         componentHealth
	}{{"Laya", "laya", layaHealth}, {"dsh", "dsh", d["health"].(componentHealth)}} {
		a := newAlert(now, alertAI, "", service.settings, 0, service.name, service.name+" 服务异常", "", "/system?setting="+service.settings)
		a.silent = service.health.State == "disabled"
		switch service.health.State {
		case "failed", "unavailable", "stopped", "unknown":
			a.Severity, a.message = "warning", "AI 服务异常"
			a.Detail = "当前状态：" + service.health.State
			if service.health.Code != "" {
				a.Detail += "（" + service.health.Code + "）"
			}
		}
		if at := service.health.ObservedAt; at != nil && !at.IsZero() {
			a.UpdatedAt = at.UTC()
		}
		out = append(out, a)
	}
	usageAlert := newAlert(now, alertAI, "", "dsh-usage", 0, "dsh 用量采集", "dsh 连续未返回 token 用量", "", "/system?setting=ai-optimization")
	if streak := s.aiUsageMissingStreak(ctx); streak >= 3 {
		usageAlert.Severity = "warning"
		usageAlert.message = "dsh 连续多次未上报用量"
		usageAlert.Detail = fmt.Sprintf("最近连续 %d 次 dsh 后台分析缺少完整 token 用量，请检查 @deepseek-ai/dsh 版本与日志采集。", streak)
	}
	out = append(out, usageAlert)
	return out, nil
}

const alertStatePrefix = "alert-state:"

type alertState struct {
	Kind         string    `json:"kind"`
	LastSeverity string    `json:"last_severity"`
	LastSentAt   time.Time `json:"last_sent_at"`
	Active       bool      `json:"active"`
	Message      string    `json:"message"`
	Recipient    int       `json:"recipient,omitempty"`
}

var alertSecretLike = regexp.MustCompile(`(?i)[0-9a-f]{8,}|[A-Za-z0-9_-]{20,}|(?:token|pass(?:word|wd)|secret|uuid|private[ _-]?key)`)

func safeAlertName(name, fallback string) string {
	if name == "" || utf8.RuneCountInString(name) > 64 || alertSecretLike.MatchString(name) {
		return fallback
	}
	for _, r := range name {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune(" ._-()（）", r) {
			return fallback
		}
	}
	return name
}

func alertMessage(a alertCondition, recovered bool) string {
	fallback := "#" + itoa(a.ObjectID)
	if a.ObjectID == 0 {
		fallback = "系统"
	}
	name := firstNonEmpty(a.notifyName, safeAlertName(a.ObjectName, fallback))
	text := a.message
	if recovered {
		text = "已恢复"
	}
	return name + " · " + text + "\n" + a.Href
}

func (s *Server) deliverAlerts(ctx context.Context, now time.Time, rules AlertRules, notify NotifySettings, conditions []alertCondition) error {
	return s.Store.Lock.Do(ctx, "alert-delivery", func(ctx context.Context) error {
		_, automaticAI := s.automaticAI(ctx)
		byID := make(map[string]alertCondition, len(conditions))
		for _, a := range conditions {
			if !automaticAI && (a.Kind == alertAI || a.protectionOutbox) {
				a.silent = true
			}
			byID[a.ID] = a
		}
		telegram := notify.Enabled && notify.BotToken != "" && notify.ChatID != ""
		var recipients []*ent.User
		var err error
		for _, rule := range rules.Rules {
			if rule.Email {
				recipients, err = s.Store.Ent.User.Query().Where(user.RoleEQ(user.RoleAdmin), user.EnabledEQ(true)).
					Select(user.FieldID, user.FieldEmail).All(ctx)
				if err != nil {
					return err
				}
				break
			}
		}
		email := map[int]string{}
		for _, u := range recipients {
			email[u.ID] = u.Email
		}
		keys, err := s.Store.KV.Keys(ctx, alertStatePrefix, 100000)
		if err != nil {
			return err
		}
		var failures error
		for _, key := range keys {
			raw, ok, err := s.Store.KV.Get(ctx, key)
			if err != nil || !ok {
				failures = errors.Join(failures, err)
				continue
			}
			var state alertState
			if err := json.Unmarshal([]byte(raw), &state); err != nil {
				failures = errors.Join(failures, err)
				continue
			}
			id, _, _ := strings.Cut(strings.TrimPrefix(key, alertStatePrefix), "|")
			a, exists := byID[id]
			rule := rules.Rules[state.Kind]
			address := email[state.Recipient]
			enabled := state.Recipient == 0 && rule.Telegram && telegram || state.Recipient != 0 && rule.Email && address != ""
			if enabled && exists && !a.silent && (a.Severity != "" || a.unknown) {
				continue
			}
			// Missing, removed, disabled or unconfigured objects are retired silently.
			if state.Active && enabled && exists && !a.silent && rules.RecoveryNotify {
				if err := s.sendAlert(ctx, address, alertMessage(a, true)); err != nil {
					failures = errors.Join(failures, err)
					continue
				}
			} else if state.Active && enabled && state.Kind == alertTask && !exists && rules.RecoveryNotify {
				// Failed task conditions are transient in the in-memory task log.
				// An absent entry after restart is not positive recovery evidence.
				if resumed := s.tasks.taskRecovered(id, state.LastSentAt); !resumed {
					continue
				}
				if err := s.sendAlert(ctx, address, state.Message); err != nil {
					failures = errors.Join(failures, err)
					continue
				}
			}
			failures = errors.Join(failures, s.Store.KV.Del(ctx, key))
		}
		for _, a := range conditions {
			rule := rules.Rules[a.Kind]
			if a.Severity == "" || byID[a.ID].silent {
				continue
			}
			if telegram && rule.Telegram && !a.protectionOutbox {
				failures = errors.Join(failures, s.sendActiveAlertWithNotify(ctx, now, notify, a, 0, ""))
			}
			if rule.Email {
				for _, u := range recipients {
					failures = errors.Join(failures, s.sendActiveAlertWithNotify(ctx, now, notify, a, u.ID, u.Email))
				}
			}
		}
		return failures
	})
}

func (s *Server) sendActiveAlert(ctx context.Context, now time.Time, a alertCondition, recipient int, address string) error {
	var notify NotifySettings
	if address == "" && s.Store != nil {
		if cfg, err := s.notifySettings(ctx); err == nil {
			notify = cfg
		}
	}
	return s.sendActiveAlertWithNotify(ctx, now, notify, a, recipient, address)
}

func (s *Server) sendActiveAlertWithNotify(ctx context.Context, now time.Time, notify NotifySettings, a alertCondition, recipient int, address string) error {
	key := alertStatePrefix + a.ID + "|" + itoa(recipient)
	raw, ok, err := s.Store.KV.Get(ctx, key)
	if err != nil {
		return err
	}
	var state alertState
	if ok {
		if err := json.Unmarshal([]byte(raw), &state); err != nil {
			return err
		}
	}
	upgraded := a.Severity == "critical" && state.LastSeverity != "critical"
	if state.Active && !upgraded && now.Sub(state.LastSentAt) < 24*time.Hour {
		if state.LastSeverity == a.Severity {
			return nil
		}
		state.LastSeverity = a.Severity
	} else {
		if err := s.sendAlertCondition(ctx, address, alertMessage(a, false), a, notify); err != nil {
			return err
		}
		state = alertState{Kind: a.Kind, LastSeverity: a.Severity, LastSentAt: now.UTC(), Active: true, Message: alertMessage(a, true), Recipient: recipient}
	}
	body, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return s.Store.KV.Set(ctx, key, string(body), 0)
}

func (s *Server) sendAlertCondition(ctx context.Context, address, text string, a alertCondition, notify NotifySettings) error {
	if address != "" {
		return s.sendMail(ctx, address, s.brandName(ctx)+" 运维提醒", text)
	}
	if buttons := s.alertTelegramButtons(ctx, a, notify); len(buttons) > 0 {
		return s.sendTelegramWithButtons(ctx, text, buttons)
	}
	return s.Notify(ctx, text)
}

func (s *Server) alertTelegramButtons(ctx context.Context, a alertCondition, notify NotifySettings) [][]TelegramInlineButton {
	if !notify.InteractiveEnabled {
		return nil
	}
	switch {
	case a.Kind == alertGateExpiry && a.ObjectType == "gate" && a.ObjectID > 0:
		expiresAt, renewalCycle := a.expiresAt, a.renewalCycle
		if !a.expiryLoaded && s.Store != nil && s.Store.Ent != nil {
			if g, err := s.Store.Ent.Gate.Get(ctx, a.ObjectID); err == nil {
				expiresAt, renewalCycle = g.ExpiresAt, g.RenewalCycle
			}
		}
		if strings.TrimSpace(renewalCycle) == "" {
			return nil
		}
		btn, err := s.buildExpiryRenewalButton(ctx, "gate", a.ObjectID, expiresAt, renewalCycle)
		if err != nil {
			slog.WarnContext(ctx, "build gate renewal button failed", "gate_id", a.ObjectID, "err", redact(err.Error()))
			return nil
		}
		if btn != nil {
			return [][]TelegramInlineButton{{*btn}}
		}
	case a.Kind == alertExitExpiry && a.ObjectType == "exit" && a.ObjectID > 0:
		expiresAt, renewalCycle := a.expiresAt, a.renewalCycle
		if !a.expiryLoaded && s.Store != nil && s.Store.Ent != nil {
			if e, err := s.Store.Ent.Exit.Get(ctx, a.ObjectID); err == nil {
				expiresAt, renewalCycle = e.ExpiresAt, e.RenewalCycle
			}
		}
		if strings.TrimSpace(renewalCycle) == "" {
			return nil
		}
		btn, err := s.buildExpiryRenewalButton(ctx, "exit", a.ObjectID, expiresAt, renewalCycle)
		if err != nil {
			slog.WarnContext(ctx, "build exit renewal button failed", "exit_id", a.ObjectID, "err", redact(err.Error()))
			return nil
		}
		if btn != nil {
			return [][]TelegramInlineButton{{*btn}}
		}
	case a.ObjectType == "node" && a.ObjectID > 0:
		btn, err := s.buildNodeRetestButton(ctx, a.ObjectID)
		if err != nil {
			slog.WarnContext(ctx, "build node retest button failed", "node_id", a.ObjectID, "err", redact(err.Error()))
			return nil
		}
		if btn != nil {
			return [][]TelegramInlineButton{{*btn}}
		}
	}
	return nil
}

func (s *Server) sendAlert(ctx context.Context, address, text string) error {
	if address == "" {
		return s.Notify(ctx, text)
	}
	return s.sendMail(ctx, address, s.brandName(ctx)+" 运维提醒", text)
}
