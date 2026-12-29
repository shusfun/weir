package center

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// ginContextAllowlist 记录 internal/center 存量非测试文件里 *gin.Context 类型表达式的出现次数。
// 允许表里的文件只许变少、不许变多；降到 0 或文件删除时必须从本表移除。
// 新增文件出现 *gin.Context 仅允许在 HTTP 入口文件（*_http.go、*_routes.go、routes*.go、server*.go）。
var ginContextAllowlist = map[string]int{
	"internal/center/account_code_queries.go":    7,
	"internal/center/account_email.go":           1,
	"internal/center/account_plans.go":           10,
	"internal/center/account_policy.go":          3,
	"internal/center/action_drafts.go":           1,
	"internal/center/action_jobs.go":             4,
	"internal/center/action_steps.go":            7,
	"internal/center/addon_announcement.go":      5,
	"internal/center/addon_client_catalog.go":    2,
	"internal/center/addon_client_release.go":    1,
	"internal/center/ai.go":                      1,
	"internal/center/ai_cost.go":                 3,
	"internal/center/ai_optimization.go":         2,
	"internal/center/ai_profile.go":              3,
	"internal/center/alerts.go":                  3,
	"internal/center/appearance.go":              2,
	"internal/center/asset_renew.go":             5,
	"internal/center/audit_summary.go":           1,
	"internal/center/auth.go":                    24,
	"internal/center/auth_nodes.go":              2,
	"internal/center/auto_optimize.go":           1,
	"internal/center/auto_optimize_http.go":      7,
	"internal/center/backup.go":                  7,
	"internal/center/backup_preview.go":          3,
	"internal/center/brand.go":                   4,
	"internal/center/browser_tests.go":           8,
	"internal/center/capabilities.go":            1,
	"internal/center/capability_list.go":         6,
	"internal/center/capability_proxy.go":        4,
	"internal/center/capability_proxy_groups.go": 3,
	"internal/center/capability_proxy_tasks.go":  2,
	"internal/center/catalog_links.go":           1,
	"internal/center/certs.go":                   5,
	"internal/center/cf_edge.go":                 2,
	"internal/center/client_auth.go":             4,
	"internal/center/client_config.go":           1,
	"internal/center/client_devices.go":          3,
	"internal/center/client_diagnose.go":         2,
	"internal/center/client_geo.go":              3,
	"internal/center/client_push.go":             1,
	"internal/center/client_quality.go":          1,
	"internal/center/client_telemetry.go":        1,
	"internal/center/cloudflare.go":              11,
	"internal/center/cloudflare_center.go":       6,
	"internal/center/cloudflare_waf.go":          1,
	"internal/center/command_search.go":          3,
	"internal/center/concurrency_probe.go":       19,
	"internal/center/console_context.go":         2,
	"internal/center/cred_syncer.go":             2,
	"internal/center/custom_entries.go":          7,
	"internal/center/custom_rules.go":            2,
	"internal/center/defense.go":                 10,
	"internal/center/delete_preview.go":          2,
	"internal/center/diagnostics.go":             4,
	"internal/center/domain_observation.go":      4,
	"internal/center/domain_observer.go":         1,
	"internal/center/driver_admin.go":            7,
	"internal/center/dsh.go":                     10,
	"internal/center/dsh_gateway.go":             1,
	"internal/center/edge_feeds.go":              8,
	"internal/center/edge_pools.go":              11,
	"internal/center/edge_score.go":              2,
	"internal/center/events.go":                  1,
	"internal/center/exit_binding.go":            1,
	"internal/center/exit_delete.go":             1,
	"internal/center/exit_directory.go":          1,
	"internal/center/exit_identity.go":           1,
	"internal/center/exit_pin.go":                1,
	"internal/center/exit_spec.go":               1,
	"internal/center/exits.go":                   18,
	"internal/center/extapi.go":                  5,
	"internal/center/file_distribution.go":       6,
	"internal/center/gate_admin.go":              9,
	"internal/center/gate_agent.go":              7,
	"internal/center/gate_archives.go":           7,
	"internal/center/gate_benchmark.go":          3,
	"internal/center/gate_budget.go":             2,
	"internal/center/gate_delete.go":             6,
	"internal/center/gate_follow.go":             1,
	"internal/center/gate_heartbeat.go":          1,
	"internal/center/gate_meter.go":              1,
	"internal/center/gate_pair.go":               7,
	"internal/center/gate_relay.go":              5,
	"internal/center/gate_traffic.go":            2,
	"internal/center/geo.go":                     1,
	"internal/center/github_sources.go":          4,
	"internal/center/host_operations.go":         3,
	"internal/center/host_optimize.go":           1,
	"internal/center/hotspots.go":                1,
	"internal/center/http.go":                    5,
	"internal/center/human.go":                   4,
	"internal/center/infrastructure_config.go":   1,
	"internal/center/install.go":                 3,
	"internal/center/jobs.go":                    4,
	"internal/center/kernel_admin.go":            5,
	"internal/center/laya_discovery.go":          2,
	"internal/center/laya_gate_hosting.go":       3,
	"internal/center/laya_hosting.go":            3,
	"internal/center/laya_targets.go":            1,
	"internal/center/laya_test_job.go":           1,
	"internal/center/linkmap.go":                 5,
	"internal/center/linkmap_live.go":            1,
	"internal/center/live.go":                    1,
	"internal/center/local_gate.go":              4,
	"internal/center/logo.go":                    3,
	"internal/center/mail.go":                    8,
	"internal/center/member_view.go":             1,
	"internal/center/node_catalog.go":            6,
	"internal/center/node_certs.go":              8,
	"internal/center/node_probe.go":              4,
	"internal/center/nodes.go":                   12,
	"internal/center/notices.go":                 4,
	"internal/center/notify.go":                  3,
	"internal/center/object_context.go":          1,
	"internal/center/object_health.go":           1,
	"internal/center/objects.go":                 1,
	"internal/center/observation_analysis.go":    2,
	"internal/center/observations.go":            2,
	"internal/center/onboarding.go":              2,
	"internal/center/ops.go":                     5,
	"internal/center/ops_auto.go":                1,
	"internal/center/origin.go":                  7,
	"internal/center/passkey.go":                 10,
	"internal/center/peak_compare.go":            1,
	"internal/center/pending_exit.go":            18,
	"internal/center/preview_http.go":            1,
	"internal/center/profile_preview.go":         1,
	"internal/center/protected_validate.go":      1,
	"internal/center/protection_actions.go":      2,
	"internal/center/protection_policy.go":       4,
	"internal/center/proxy_groups.go":            3,
	"internal/center/proxy_routes.go":            22,
	"internal/center/public_host.go":             1,
	"internal/center/public_layers.go":           5,
	"internal/center/public_pages.go":            16,
	"internal/center/rate_rank.go":               1,
	"internal/center/reqlog.go":                  2,
	"internal/center/resource_observations.go":   2,
	"internal/center/restart_window_http.go":     3,
	"internal/center/retention_policy.go":        2,
	"internal/center/rollout.go":                 13,
	"internal/center/routing.go":                 5,
	"internal/center/samples.go":                 2,
	"internal/center/scenario_orchestrator.go":   1,
	"internal/center/self_update.go":             3,
	"internal/center/server.go":                  17,
	"internal/center/server_hooks.go":            2,
	"internal/center/sessions.go":                5,
	"internal/center/source_draft.go":            1,
	"internal/center/source_exit_choices.go":     1,
	"internal/center/ssh_install.go":             3,
	"internal/center/store_detect.go":            1,
	"internal/center/sub.go":                     9,
	"internal/center/sub_delivery.go":            2,
	"internal/center/sub_protected_hosts.go":     2,
	"internal/center/sub_pull_stats.go":          1,
	"internal/center/sub_pulls.go":               6,
	"internal/center/sub_snapshot_routes.go":     11,
	"internal/center/subcheck.go":                1,
	"internal/center/subscription_filters.go":    1,
	"internal/center/subscription_probe.go":      2,
	"internal/center/subscription_profiles.go":   6,
	"internal/center/subscription_trace.go":      3,
	"internal/center/subscriptions.go":           21,
	"internal/center/system_status.go":           1,
	"internal/center/topology.go":                1,
	"internal/center/traffic_daily.go":           5,
	"internal/center/traffic_leak.go":            3,
	"internal/center/turnstile.go":               2,
	"internal/center/update_check.go":            1,
	"internal/center/user_renewal.go":            3,
	"internal/center/users.go":                   37,
	"internal/center/vps_advisor.go":             2,
	"internal/center/worker_channel.go":          3,
	"internal/center/worker_observe.go":          7,
	"internal/center/worker_policy.go":           3,
}

func ginImportAlias(file *ast.File) (string, bool) {
	for _, imp := range file.Imports {
		if imp.Path == nil || imp.Path.Value != `"github.com/gin-gonic/gin"` {
			continue
		}
		if imp.Name == nil {
			return "gin", true
		}
		if imp.Name.Name == "_" || imp.Name.Name == "." {
			continue
		}
		return imp.Name.Name, true
	}
	return "", false
}

func countGinContextExprs(file *ast.File) int {
	alias, ok := ginImportAlias(file)
	if !ok {
		return 0
	}
	count := 0
	ast.Inspect(file, func(n ast.Node) bool {
		star, ok := n.(*ast.StarExpr)
		if !ok {
			return true
		}
		sel, ok := unwrapParens(star.X).(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Context" {
			return true
		}
		pkg, ok := unwrapParens(sel.X).(*ast.Ident)
		if ok && pkg.Name == alias {
			count++
		}
		return true
	})
	return count
}

func isAllowedGinEntryFile(base string) bool {
	for _, pattern := range []string{"*_http.go", "*_routes.go", "routes*.go", "server*.go"} {
		if matched, err := filepath.Match(pattern, base); err == nil && matched {
			return true
		}
	}
	return false
}

// TestGinContextRatchet 统计 internal/center 非测试文件里 *gin.Context 类型表达式的出现次数：
// 存量允许表只许变少；表外新文件仅允许在 HTTP 入口文件中使用 *gin.Context。
func TestGinContextRatchet(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no go files found in internal/center")
	}
	sort.Strings(files)

	fset := token.NewFileSet()
	seen := map[string]int{}
	present := map[string]bool{}
	var violations []string
	var grew []string
	var readyToRemove []string

	for _, path := range files {
		base := filepath.Base(path)
		if strings.HasSuffix(base, "_test.go") {
			continue
		}
		file, parseErr := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if parseErr != nil {
			t.Fatalf("parse %s: %v", path, parseErr)
		}
		if ast.IsGenerated(file) {
			continue
		}
		key := "internal/center/" + base
		present[key] = true
		count := countGinContextExprs(file)
		if count > 0 {
			seen[key] = count
		}
		if allowed, ok := ginContextAllowlist[key]; ok {
			if count > allowed {
				grew = append(grew, key+": "+itoa(count)+" 处 > 允许表基线 "+itoa(allowed)+" 处")
			} else if count == 0 {
				readyToRemove = append(readyToRemove, key+": 已无 *gin.Context，请从允许表删除")
			}
		} else if count > 0 && !isAllowedGinEntryFile(base) {
			violations = append(violations, key+": "+itoa(count)+" 处 *gin.Context（非 HTTP 入口文件禁止新接 *gin.Context）")
		}
	}

	var allowKeys []string
	for k := range ginContextAllowlist {
		allowKeys = append(allowKeys, k)
	}
	sort.Strings(allowKeys)
	for _, key := range allowKeys {
		if !present[key] {
			readyToRemove = append(readyToRemove, key+": 文件已不存在，请从允许表删除")
		}
	}

	sort.Strings(violations)
	sort.Strings(grew)
	sort.Strings(readyToRemove)

	if len(violations) > 0 {
		t.Errorf("非 HTTP 入口文件新增 *gin.Context：\n%s", strings.Join(violations, "\n"))
	}
	if len(grew) > 0 {
		t.Errorf("允许表 *gin.Context 次数增加：\n%s", strings.Join(grew, "\n"))
	}
	if len(readyToRemove) > 0 {
		t.Errorf("请从允许表删除：\n%s", strings.Join(readyToRemove, "\n"))
	}
}
