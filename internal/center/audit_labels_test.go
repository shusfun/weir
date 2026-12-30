package center

import (
	"slices"
	"testing"
)

func TestAuditLabelsCoverRecentAndCommonActions(t *testing.T) {
	if got := auditActionLabel("config.revision"); got != "变更 VPS 配置版本" {
		t.Fatalf("config.revision label = %q, want %q", got, "变更 VPS 配置版本")
	}
	if codes := auditActionsMatching("配置版本"); !slices.Contains(codes, "config.revision") {
		t.Fatalf("auditActionsMatching(配置版本) = %v, missing config.revision", codes)
	}
	// 未登记的动作码必须原样返回，不猜测。
	if got := auditActionLabel("unknown.future_action"); got != "unknown.future_action" {
		t.Fatalf("unknown code = %q, want raw code", got)
	}
	codes := []string{
		"ai.profile.apply", "ai.profile.draft", "announcement.read", "auth.session.revoke-others",
		"backup.preview", "browser.test.configure", "browser.test.create",
		"center.local_gate.enable", "center.origin.set", "center.origin.change",
		"center.gate_origin.set", "center.gate_origin.change", "center.gate_origin.clear",
		"cf.center.config", "cf.center.check", "cf.center.proxy.on", "cf.center.proxy.off", "cf.center.waf.install", "cf.center.waf.uninstall",
		"client_geo.rejected", "cloudflare.migrate", "config.revision",
		"defense.auto.apply", "defense.auto.revoke", "defense.judge", "defense.judge.delete", "defense.judge.test", "defense.policy.apply", "defense.promote", "defense.tighten.confirm",
		"driver.enable", "driver.disable", "dsh.cf-dns",
		"edge_candidate.create", "edge_candidate.update", "edge_candidate.delete", "edge_candidate.import", "edge_candidate.transition",
		"edge_feed.create", "edge_feed.update", "edge_feed.delete", "edge_feed.sync",
		"edge_pool.create", "edge_pool.update", "edge_pool.delete", "edge_pool.no_spare_alert", "edge_pool.no_spare_recovered",
		"exit.renew", "gate.address.initialize", "gate.archive.purge", "gate.cf-dns", "gate.renew", "gate.traffic.configure",
		"guestbook.delete", "guestbook.publish", "guestbook.hide", "guestbook.status", "guestbook.reply",
		"node.authorize", "node.authorize_users", "node.catalog.select", "node.probe_rotate", "node.retest",
		"notice.dismiss", "notice.undismiss", "ops.auto", "page.status_token.rotate",
		"proxy.group.inherit", "proxy.group.prune", "proxy.mode", "gate.optimize_network", "gate.benchmark", "exit.purity", "scenario.apply", "proxy.uot.receiver-applied",
		"rollout.gate.mode", "rollout.gate.start", "rollout.gate.pause", "rollout.gate.resume", "rollout.gate.abort",
		"rollout.kernel.start", "rollout.kernel.pause", "rollout.kernel.resume", "rollout.kernel.abort",
		"security.disposable-email", "security.email-send-limit", "security.gate-pair-rejected",
		"security.gate-pair-role-mismatch", "security.rate-limit", "security.repeated-login-failure",
		"security.tg-callback-invalid", "security.tg-callback-rejected",
		"settings.ai-cost-policy", "settings.ai-optimization", "settings.brand", "settings.client-catalog",
		"settings.cloudflare", "settings.cloudflare.origin_rules", "settings.cloudflare.record",
		"settings.force_disconnect", "settings.github-sources", "settings.retention",
		"traffic_leak.dismiss", "traffic_leak.dismiss_batch",
		"user.admin.migrate", "worker.policy.apply", "worker.projection.dead_letter",
		"auto_optimize.settings", "auto_optimize.shadow", "auto_optimize.apply",
		"auto_optimize.rollback", "auto_optimize.blocked", "auto_optimize.revoke",
		"auto_optimize.circuit_open", "auto_optimize.circuit_reset", "auto_optimize.replenish_check",
	}
	for _, code := range codes {
		label := auditActionLabel(code)
		if label == "" || label == code {
			t.Errorf("audit action %q missing Chinese label (got %q)", code, label)
		}
	}
}
