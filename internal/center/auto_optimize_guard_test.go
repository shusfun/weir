package center

import (
	"slices"
	"sort"
	"strings"
	"testing"
)

func TestAutoOptimizeGuardWhitelistAndCatalog(t *testing.T) {
	forbiddenWords := []string{"delete", "retire", "remove", "disable", "revoke", "stop", "drop", "clear"}
	for _, name := range autoOptimizeAutoApply {
		low := strings.ToLower(name)
		for _, w := range forbiddenWords {
			if strings.Contains(low, w) {
				t.Fatalf("autoOptimizeAutoApply action %q contains forbidden verb %q", name, w)
			}
		}
		if slices.Contains(autoOptimizeDraftOnly, name) {
			t.Fatalf("action %q appears in both autoOptimizeAutoApply and autoOptimizeDraftOnly", name)
		}
		c, ok := findCap("auto_optimize", name)
		if !ok {
			t.Fatalf("autoOptimizeAutoApply action %q missing from catalog(\"auto_optimize\")", name)
		}
		if c.Last {
			t.Fatalf("autoOptimizeAutoApply action %q must have Last==false", name)
		}
		if c.Risk == "danger" {
			t.Fatalf("autoOptimizeAutoApply action %q must have Risk!=\"danger\"", name)
		}
	}

	optCaps := catalog("auto_optimize")
	forbiddenPrefixes := []string{
		"user.", "link.", "node.create", "node.delete",
		"exit.", "ai.profile.update", "defense.", "kernel.restart",
		"edge.pool.update_policy",
	}
	for _, c := range optCaps {
		for _, p := range forbiddenPrefixes {
			if strings.HasPrefix(c.Name, p) {
				t.Fatalf("catalog(\"auto_optimize\") unexpectedly exposes %q (matches %q)", c.Name, p)
			}
		}
	}

	// observation 目录必须保持原状（不含 auto_optimize 专属裁剪，也不受本次新增 case 影响）。
	obsNames := make([]string, 0)
	for _, c := range catalog("observation") {
		obsNames = append(obsNames, c.Name)
	}
	sort.Strings(obsNames)
	for _, mustHave := range []string{"user.create", "link.create", "node.update", "host.repair", "edge.enable", "edge.pool.adopt_candidate", "edge.pool.retire_candidate", "proxy.group_update"} {
		if !slices.Contains(obsNames, mustHave) {
			t.Fatalf("catalog(\"observation\") unexpectedly changed: missing %q", mustHave)
		}
	}
	if slices.Contains(obsNames, "ai.profile.update") || slices.Contains(obsNames, "exit.create") {
		t.Fatalf("catalog(\"observation\") leaked forbidden capability")
	}

	// adopt 留在自动执行白名单；unadopt 只用于撤销步骤，不进入白名单或 auto_optimize 目录。
	if !slices.Contains(autoOptimizeAutoApply, "edge.pool.adopt_candidate") {
		t.Fatalf("edge.pool.adopt_candidate must stay in autoOptimizeAutoApply")
	}
	const unadoptName = "edge.pool.unadopt_candidate"
	if slices.Contains(autoOptimizeAutoApply, unadoptName) || slices.Contains(autoOptimizeDraftOnly, unadoptName) || slices.Contains(autoOptimizeReads, unadoptName) {
		t.Fatalf("%s must not appear in autoOptimizeAutoApply/DraftOnly/Reads", unadoptName)
	}
	if _, ok := findCap("auto_optimize", unadoptName); ok {
		t.Fatalf("%s must not be exposed in catalog(\"auto_optimize\")", unadoptName)
	}
	unadoptCap, ok := findCap("dsh", unadoptName)
	if !ok {
		t.Fatalf("%s must be registered in catalog(\"dsh\") for revoke execution", unadoptName)
	}
	if unadoptCap.Kind != "draft" || unadoptCap.Risk != "normal" || unadoptCap.Object != "edge_pool" || unadoptCap.Last {
		t.Fatalf("unexpected %s declaration: %+v", unadoptName, unadoptCap)
	}
	if !strings.Contains(unadoptCap.Purpose, "删除本次新建的候选不能撤回") {
		t.Fatalf("%s Purpose missing created-candidate irreversibility note: %q", unadoptName, unadoptCap.Purpose)
	}
}
