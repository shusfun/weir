package center

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

const goSourceMaxLines = 500

// goSourceSizeAllowlist 记录存量超过 500 行的非测试 Go 文件基线行数（跳过 ent/ 生成目录）。
// 允许表里的文件只许变短、不许变长；降到上限以下或文件删除时必须从本表移除。
var goSourceSizeAllowlist = map[string]int{
	"internal/browsertest/server.go":           546,
	"internal/center/account_plans.go":         580,
	"internal/center/action_steps.go":          1455,
	"internal/center/ai_cost.go":               990,
	"internal/center/ai_optimization.go":       822,
	"internal/center/ai_profile.go":            514,
	"internal/center/alerts.go":                872,
	"internal/center/asset_renew.go":           761,
	"internal/center/auth.go":                  786,
	"internal/center/backup.go":                772,
	"internal/center/browser_tests.go":         694,
	"internal/center/capabilities.go":          668,
	"internal/center/capability_list.go":       1343,
	"internal/center/capability_ops.go":        758,
	"internal/center/cli.go":                   863,
	"internal/center/client_geo.go":            1291,
	"internal/center/cloudflare.go":            2014,
	"internal/center/cloudflare_center.go":     905,
	"internal/center/command_search.go":        731,
	"internal/center/concurrency_probe.go":     2067,
	"internal/center/custom_entries.go":        805,
	"internal/center/custom_rules.go":          556,
	"internal/center/defense.go":               1000,
	"internal/center/delete_preview.go":        628,
	"internal/center/diagnostics.go":           653,
	"internal/center/domain_observation.go":    544,
	"internal/center/dsh.go":                   1682,
	"internal/center/dsh_gateway.go":           857,
	"internal/center/dsh_mcp.go":               564,
	"internal/center/edge_feed_parser.go":      699,
	"internal/center/edge_feeds.go":            1308,
	"internal/center/edge_pools.go":            2100,
	"internal/center/edge_score.go":            1729,
	"internal/center/exit_binding.go":          720,
	"internal/center/exit_shaper_quota.go":     705,
	"internal/center/exits.go":                 1662,
	"internal/center/file_distribution.go":     662,
	"internal/center/gate_admin.go":            894,
	"internal/center/gate_delete.go":           1051,
	"internal/center/gate_meter.go":            664,
	"internal/center/gate_ports.go":            625,
	"internal/center/gate_traffic.go":          555,
	"internal/center/github_sources.go":        533,
	"internal/center/kernel_admin.go":          558,
	"internal/center/laya_hosting.go":          519,
	"internal/center/live.go":                  508,
	"internal/center/mail.go":                  526,
	"internal/center/node_access.go":           504,
	"internal/center/node_catalog.go":          679,
	"internal/center/node_certs.go":            1043,
	"internal/center/node_probe.go":            1615,
	"internal/center/nodes.go":                 3071,
	"internal/center/notices.go":               944,
	"internal/center/object_context.go":        1084,
	"internal/center/object_health.go":         892,
	"internal/center/observations.go":          973,
	"internal/center/ops_rejudge.go":           1119,
	"internal/center/origin.go":                614,
	"internal/center/pending_exit.go":          806,
	"internal/center/proxy_groups.go":          826,
	"internal/center/proxy_routes.go":          1275,
	"internal/center/public_layers.go":         1115,
	"internal/center/public_pages.go":          962,
	"internal/center/rate_rank.go":             755,
	"internal/center/rollout.go":               1500,
	"internal/center/rollups.go":               631,
	"internal/center/samples.go":               643,
	"internal/center/scenario_orchestrator.go": 914,
	"internal/center/server.go":                1269,
	"internal/center/sub.go":                   866,
	"internal/center/sub_names.go":             757,
	"internal/center/subscription_profiles.go": 669,
	"internal/center/subscriptions.go":         1552,
	"internal/center/sync.go":                  605,
	"internal/center/tg_poll.go":               741,
	"internal/center/traffic_leak.go":          1092,
	"internal/center/uot.go":                   1793,
	"internal/center/user_renewal.go":          626,
	"internal/center/users.go":                 1970,
	"internal/center/vps_advisor.go":           1027,
	"internal/center/worker_channel.go":        687,
	"internal/fetch/fetch.go":                  748,
	"internal/gate/agent.go":                   1291,
	"internal/gate/client_geo.go":              1016,
	"internal/gate/edgefront.go":               1628,
	"internal/gate/geoip.go":                   645,
	"internal/gate/helper.go":                  1451,
	"internal/gate/host_bench.go":              550,
	"internal/gate/host_repair.go":             586,
	"internal/gate/panel.go":                   585,
	"internal/gate/scout.go":                   594,
	"internal/gate/shaper.go":                  559,
	"internal/gate/worker.go":                  738,
	"internal/geoip/geoip.go":                  658,
	"internal/kernelconf/driver.go":            680,
	"internal/kernelconf/render.go":            651,
	"internal/kernelconf/tmpl.go":              807,
	"internal/netbucket/netbucket.go":          584,
	"internal/nodeprobe/concurrency.go":        715,
	"internal/publiclayers/fetch.go":           1119,
	"internal/selfupdate/selfupdate.go":        1061,
	"internal/store/raw_edge_upgrade.go":       819,
	"internal/store/raw_lock.go":               544,
	"internal/sub/builtin_rules.go":            502,
	"internal/sub/clash_to_url.go":             669,
	"internal/sub/geo.go":                      604,
	"internal/sub/jscompat/regexp.go":          732,
	"internal/sub/jscompat/url.go":             876,
	"internal/sub/jscompat/value.go":           728,
	"internal/sub/node_parser.go":              562,
	"internal/sub/node_transformer.go":         1048,
	"internal/sub/node_utils.go":               525,
	"internal/sub/render_singbox.go":           619,
	"internal/sub/url_to_clash.go":             1167,
	"internal/subgroup/engine.go":              552,
	"internal/subout/plan_render.go":           995,
	"internal/subscription/inventory.go":       557,
	"internal/subscription/parse.go":           521,
	"packages/contracts/edge.go":               525,
	"packages/dsh/agent.go":                    625,
	"packages/dsh/install.go":                  575,
	"packages/dsh/usage.go":                    545,
}

// goTestSizeAllowlist 记录存量超过 500 行的 _test.go 文件基线行数（跳过 ent/ 生成目录）。
// 允许表里的文件只许变短、不许变长；降到上限以下或文件删除时必须从本表移除。
var goTestSizeAllowlist = map[string]int{
	"internal/center/admin_only_node_test.go":            665,
	"internal/center/ai_cost_optimization_test.go":       2970,
	"internal/center/asset_renew_test.go":                963,
	"internal/center/auto_optimize_rework_extra_test.go": 651,
	"internal/center/background_lifecycle_repro_test.go": 701,
	"internal/center/c9_backend_repro_test.go":           551,
	"internal/center/capability_ops_test.go":             594,
	"internal/center/cli_test.go":                        703,
	"internal/center/client_geo_test.go":                 819,
	"internal/center/cloudflare_center_test.go":          568,
	"internal/center/cloudflare_test.go":                 1736,
	"internal/center/dsh_test.go":                        920,
	"internal/center/edge_feeds_test.go":                 870,
	"internal/center/edge_pools_test.go":                 610,
	"internal/center/edge_score_test.go":                 1152,
	"internal/center/edge_v0148_test.go":                 1551,
	"internal/center/exit_pin_test.go":                   582,
	"internal/center/file_distribution_test.go":          589,
	"internal/center/gate_admin_test.go":                 535,
	"internal/center/gate_eligibility_test.go":           653,
	"internal/center/github_sources_test.go":             596,
	"internal/center/hardening_repro_test.go":            543,
	"internal/center/json_errors_test.go":                537,
	"internal/center/member_visibility_repro_test.go":    585,
	"internal/center/node_certs_test.go":                 516,
	"internal/center/node_probe_test.go":                 649,
	"internal/center/nodes_test.go":                      628,
	"internal/center/proxy_groups_test.go":               824,
	"internal/center/public_status_test.go":              520,
	"internal/center/public_surface_test.go":             543,
	"internal/center/restart_window_test.go":             1765,
	"internal/center/rollout_test.go":                    886,
	"internal/center/scenario_test.go":                   630,
	"internal/center/security_p1_p2_repro_test.go":       638,
	"internal/center/self_update_run_test.go":            795,
	"internal/center/tg_poll_test.go":                    915,
	"internal/center/traffic_leak_test.go":               688,
	"internal/center/uot_test.go":                        659,
	"internal/e2e/acceptance_e2e_test.go":                1098,
	"internal/e2e/edgefront_e2e_test.go":                 2127,
	"internal/e2e/followup_e2e_test.go":                  505,
	"internal/e2e/protocol_creation_e2e_test.go":         560,
	"internal/e2e/singbox_hotusers_e2e_test.go":          524,
	"internal/e2e/stability_e2e_test.go":                 522,
	"internal/e2e/traffic_e2e_test.go":                   1497,
	"internal/fetch/fetch_test.go":                       542,
	"internal/gate/agent_lifecycle_test.go":              954,
	"internal/gate/apply_users_singbox_test.go":          1156,
	"internal/gate/edgefront_test.go":                    1788,
	"internal/gate/github_test.go":                       649,
	"internal/gate/scout_test.go":                        808,
	"internal/gate/shaper_gate_test.go":                  693,
	"internal/selfupdate/selfupdate_test.go":             1134,
	"internal/store/lock_reentrant_repro_test.go":        645,
	"internal/store/lock_session_test.go":                774,
	"internal/store/migrate_test.go":                     976,
	"internal/store/query_plan_test.go":                  517,
	"internal/store/store_test.go":                       517,
	"internal/subout/protected_render_test.go":           737,
	"packages/contracts/edge_test.go":                    502,
}

func countSourceLines(data []byte) int {
	norm := strings.ReplaceAll(string(data), "\r\n", "\n")
	norm = strings.TrimSuffix(norm, "\n")
	if norm == "" {
		return 0
	}
	return strings.Count(norm, "\n") + 1
}

func scanGoFileSizes(repoRoot string, allowlist map[string]int, testFiles bool) (overLimit, grew, readyToRemove []string, err error) {
	seen := map[string]bool{}
	for _, root := range []string{"internal", "packages"} {
		absRoot := filepath.Join(repoRoot, root)
		walkErr := filepath.WalkDir(absRoot, func(path string, d os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				if d.Name() == "ent" {
					return filepath.SkipDir
				}
				return nil
			}
			name := d.Name()
			if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") != testFiles {
				return nil
			}
			rel, relErr := filepath.Rel(repoRoot, path)
			if relErr != nil {
				return relErr
			}
			key := filepath.ToSlash(rel)
			seen[key] = true

			data, readErr := os.ReadFile(path)
			if readErr != nil {
				return readErr
			}
			lines := countSourceLines(data)
			if allowed, ok := allowlist[key]; ok {
				if lines > allowed {
					grew = append(grew, key+": "+itoa(lines)+" 行 > 允许表基线 "+itoa(allowed)+" 行")
				} else if lines <= goSourceMaxLines {
					readyToRemove = append(readyToRemove, key+": "+itoa(lines)+" 行 <= 上限 "+itoa(goSourceMaxLines)+" 行，请从允许表删除")
				}
			} else if lines > goSourceMaxLines {
				overLimit = append(overLimit, key+": "+itoa(lines)+" 行 > 上限 "+itoa(goSourceMaxLines)+" 行")
			}
			return nil
		})
		if walkErr != nil {
			return nil, nil, nil, walkErr
		}
	}

	var allowKeys []string
	for k := range allowlist {
		allowKeys = append(allowKeys, k)
	}
	sort.Strings(allowKeys)
	for _, key := range allowKeys {
		if !seen[key] {
			readyToRemove = append(readyToRemove, key+": 文件已不存在，请从允许表删除")
		}
	}

	sort.Strings(overLimit)
	sort.Strings(grew)
	sort.Strings(readyToRemove)
	return overLimit, grew, readyToRemove, nil
}

// TestGoSourceSizeRatchet 扫描 internal/** 与 packages/** 下的 Go 源码与 _test.go 文件（跳过 ent/ 目录），
// 防止新增超 500 行文件或存量超限文件继续变长。
func TestGoSourceSizeRatchet(t *testing.T) {
	repoRoot := filepath.Join("..", "..")
	report := func(label string, allowlist map[string]int, testFiles bool) {
		overLimit, grew, readyToRemove, err := scanGoFileSizes(repoRoot, allowlist, testFiles)
		if err != nil {
			t.Fatalf("scan %s: %v", label, err)
		}
		if len(overLimit) > 0 {
			t.Errorf("新增超 %d 行 %s：\n%s", goSourceMaxLines, label, strings.Join(overLimit, "\n"))
		}
		if len(grew) > 0 {
			t.Errorf("允许表 %s 变长：\n%s", label, strings.Join(grew, "\n"))
		}
		if len(readyToRemove) > 0 {
			t.Errorf("请从允许表删除（%s）：\n%s", label, strings.Join(readyToRemove, "\n"))
		}
	}
	report("Go 文件", goSourceSizeAllowlist, false)
	report("Go 测试文件", goTestSizeAllowlist, true)
}

func TestGoSourceSizeRatchetSelfTest(t *testing.T) {
	writeLines := func(t *testing.T, path string, n int) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		body := strings.Repeat("// line\n", n)
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	newRoot := func(t *testing.T) string {
		t.Helper()
		tmp := t.TempDir()
		for _, sub := range []string{"internal", "packages"} {
			if err := os.MkdirAll(filepath.Join(tmp, sub), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		return tmp
	}

	t.Run("new_test_file_over_limit_fails", func(t *testing.T) {
		tmp := newRoot(t)
		writeLines(t, filepath.Join(tmp, "internal", "pkg", "x_test.go"), 501)
		writeLines(t, filepath.Join(tmp, "internal", "ent", "ignored_test.go"), 501)
		overLimit, grew, readyToRemove, err := scanGoFileSizes(tmp, map[string]int{}, true)
		if err != nil {
			t.Fatal(err)
		}
		if len(overLimit) != 1 || !strings.Contains(overLimit[0], "internal/pkg/x_test.go") {
			t.Fatalf("overLimit=%v, want [internal/pkg/x_test.go ...]", overLimit)
		}
		if len(grew) != 0 || len(readyToRemove) != 0 {
			t.Fatalf("grew=%v readyToRemove=%v, want empty", grew, readyToRemove)
		}
	})

	t.Run("allowlisted_test_file_grew_fails", func(t *testing.T) {
		tmp := newRoot(t)
		writeLines(t, filepath.Join(tmp, "internal", "pkg", "x_test.go"), 502)
		overLimit, grew, readyToRemove, err := scanGoFileSizes(tmp, map[string]int{
			"internal/pkg/x_test.go": 501,
		}, true)
		if err != nil {
			t.Fatal(err)
		}
		if len(grew) != 1 || !strings.Contains(grew[0], "internal/pkg/x_test.go") || !strings.Contains(grew[0], "502 行 > 允许表基线 501 行") {
			t.Fatalf("grew=%v, want growth error for internal/pkg/x_test.go", grew)
		}
		if len(overLimit) != 0 || len(readyToRemove) != 0 {
			t.Fatalf("overLimit=%v readyToRemove=%v, want empty", overLimit, readyToRemove)
		}
	})

	t.Run("allowlisted_test_file_at_baseline_passes", func(t *testing.T) {
		tmp := newRoot(t)
		writeLines(t, filepath.Join(tmp, "internal", "pkg", "x_test.go"), 501)
		overLimit, grew, readyToRemove, err := scanGoFileSizes(tmp, map[string]int{
			"internal/pkg/x_test.go": 501,
		}, true)
		if err != nil {
			t.Fatal(err)
		}
		if len(overLimit) != 0 || len(grew) != 0 || len(readyToRemove) != 0 {
			t.Fatalf("overLimit=%v grew=%v readyToRemove=%v, want empty", overLimit, grew, readyToRemove)
		}
	})

	t.Run("allowlisted_test_file_ready_to_remove", func(t *testing.T) {
		tmp := newRoot(t)
		writeLines(t, filepath.Join(tmp, "internal", "pkg", "x_test.go"), 500)
		overLimit, grew, readyToRemove, err := scanGoFileSizes(tmp, map[string]int{
			"internal/pkg/x_test.go":    510,
			"internal/pkg/gone_test.go": 520,
		}, true)
		if err != nil {
			t.Fatal(err)
		}
		if len(overLimit) != 0 || len(grew) != 0 || len(readyToRemove) != 2 {
			t.Fatalf("overLimit=%v grew=%v readyToRemove=%v, want 2 readyToRemove", overLimit, grew, readyToRemove)
		}
	})
}
