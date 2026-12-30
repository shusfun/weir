package importguard_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// removedComponentPattern matches removed component references without triggering
// false positives on unrelated words such as "displayAddress" or "ReplayAndBilling".
var removedComponentPattern = regexp.MustCompile(`(?i)\b(ollaya|laya)\b|(?-i:[Ll]aya[A-Z_])|(?i)_laya|laya\.|weir-laya|center-laya`)

const residueGuardSelf = "internal/importguard/removed_component_residue_test.go"

var residueSkipDirs = []string{
	".git",
	".agents",
	".cache",
	".github/release-notes",
	"apps/weir/static",
	"dist",
	"docs",
	"internal/accountsecurity/data",
	"internal/subout/data",
	"node_modules",
}

// residueLineAllowlist restricts remaining references to exact substrings in
// legacy cleanup scripts/tests and W4-B negative regression tests.
var residueLineAllowlist = map[string][]string{
	"deploy/install.sh": {
		"cleanup_legacy_laya",
		"weir-laya-helper.service",
		"weir-laya-prepare.service",
		"weir-center-laya",
		"center-laya",
		"weir-laya",
		"旧版 Laya",
		"grep laya",
	},
	"deploy/install_memory_test.py": {
		"test_rendered_units_and_plan_exclude_laya",
		"test_cleanup_legacy_laya_removes_units_and_dir_without_removing_containers",
		"test_uninstall_calls_cleanup_legacy_laya",
		"cleanup_legacy_laya",
		"weir-laya-helper.service",
		"weir-laya-prepare.service",
		"weir-center-laya",
		"weir-laya",
		"center-laya",
		"center_laya",
		"grep laya",
		`assertNotIn("laya"`,
		"不含 laya",
		"still references laya: {line}",
	},
	"internal/center/worker_channel_laya_repro_test.go": {
		`"laya.prepare"`,
		"unsupported task capability: laya.prepare",
		`"legacy-laya-task-1"`,
		`"legacy:laya:1"`,
	},
	"apps/weir/main_test.go": {
		`"weir laya"`,
		"must not contain weir laya:",
	},
	"internal/gate/worker_observations_test.go": {
		"TestGateRejectsRemovedLayaTasksAndRoutes",
		`"laya.prepare"`,
		`"laya.install"`,
		`"laya.remove"`,
		`"laya.classify"`,
		"runAction(laya.classify)",
		"runCPUTask(laya.classify)",
		`"/laya/prepare"`,
		`"/laya"`,
	},
	"internal/selfupdate/selfupdate_test.go": {
		`"prepare-laya"`,
		"removed prepare-laya action accepted",
	},
}

func isResidueSkippedDir(rel, name string) bool {
	if name == ".git" || name == "node_modules" || name == "dist" {
		return true
	}
	for _, skip := range residueSkipDirs {
		if rel == skip || strings.HasPrefix(rel, skip+"/") {
			return true
		}
	}
	return false
}

func isResidueScannedFile(name string) bool {
	switch name {
	case "go.work", "go.mod":
		return true
	}
	switch filepath.Ext(name) {
	case ".go", ".ts", ".tsx", ".mjs", ".sh", ".py", ".yml", ".yaml", ".css", ".json":
		return true
	}
	return false
}

func scanRemovedComponentResidue(root string, allowlist map[string][]string) (violations []string, stale []string, err error) {
	used := make(map[string]map[string]bool, len(allowlist))
	for file, subs := range allowlist {
		m := make(map[string]bool, len(subs))
		for _, sub := range subs {
			m[sub] = false
		}
		used[file] = m
	}

	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return relErr
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if isResidueSkippedDir(rel, d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if rel == residueGuardSelf || !isResidueScannedFile(d.Name()) {
			return nil
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		subs := allowlist[rel]
		lines := strings.Split(string(data), "\n")
		for idx, line := range lines {
			if !removedComponentPattern.MatchString(line) {
				continue
			}
			masked := line
			for _, sub := range subs {
				if strings.Contains(masked, sub) {
					used[rel][sub] = true
					masked = strings.ReplaceAll(masked, sub, strings.Repeat(" ", len(sub)))
				}
			}
			if removedComponentPattern.MatchString(masked) {
				violations = append(violations, rel+":"+strconv.Itoa(idx+1)+": "+strings.TrimSpace(line))
			}
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	for file, subs := range used {
		for sub, hit := range subs {
			if !hit {
				stale = append(stale, file+": "+sub)
			}
		}
	}
	return violations, stale, nil
}

func TestRemovedComponentResidue(t *testing.T) {
	root := repoRoot(t)
	violations, stale, err := scanRemovedComponentResidue(root, residueLineAllowlist)
	if err != nil {
		t.Fatalf("scan repo: %v", err)
	}
	for _, s := range stale {
		t.Errorf("stale allowlist entry: %s", s)
	}
	for _, v := range violations {
		t.Errorf("removed component residue: %s", v)
	}
}

func TestRemovedComponentResidueSelfTest(t *testing.T) {
	root := t.TempDir()
	// Should match across extensions and pattern branches.
	writeGoFixture(t, root, "internal/sample/bad.go", "package sample\nconst x = \"laya\"\nconst y = \"ollaya\"\nvar z = LayaInstallTask{}\nvar p = laya_model\nvar q = foo_laya\nvar r = laya.Client\nvar s = \"weir-laya\"\nvar u = \"center-laya\"\n")
	writeGoFixture(t, root, "apps/ui/bad.ts", "export const k = 'laya';\n")
	writeGoFixture(t, root, "deploy/bad.sh", "echo weir-laya\n")
	writeGoFixture(t, root, ".github/workflows/bad.yml", "name: laya\n")
	writeGoFixture(t, root, "config/bad.json", `{"component":"laya"}`+"\n")
	writeGoFixture(t, root, "go.mod", "module example.com\nrequire example.com/laya v0.0.0\n")
	// Should NOT match unrelated identifiers.
	writeGoFixture(t, root, "apps/ui/clean.tsx", "export const displayAddress = 1;\nexport const TestReplayAndBilling = 2;\n")
	// Should be skipped.
	writeGoFixture(t, root, ".cache/dev.json", `{"laya":true}`+"\n")
	writeGoFixture(t, root, "docs/history.go", "package docs\nconst old = \"laya\"\n")
	writeGoFixture(t, root, "apps/weir/static/bundle.ts", "const old = 'laya';\n")
	// Allowlisted substring passes only if nothing else on the line matches.
	writeGoFixture(t, root, "deploy/install.sh", "echo weir-laya-helper.service\necho weir-laya-helper.service laya.Backdoor\n")

	allow := map[string][]string{
		"deploy/install.sh": {"weir-laya-helper.service", "unused-entry"},
	}
	violations, stale, err := scanRemovedComponentResidue(root, allow)
	if err != nil {
		t.Fatalf("scan fixture: %v", err)
	}
	if len(stale) != 1 || stale[0] != "deploy/install.sh: unused-entry" {
		t.Fatalf("unexpected stale entries: %v", stale)
	}
	wantSubstrings := []string{
		".github/workflows/bad.yml:1:",
		"apps/ui/bad.ts:1:",
		"config/bad.json:1:",
		"deploy/bad.sh:1:",
		"deploy/install.sh:2:",
		"go.mod:2:",
		"internal/sample/bad.go:2:",
		"internal/sample/bad.go:3:",
		"internal/sample/bad.go:4:",
		"internal/sample/bad.go:5:",
		"internal/sample/bad.go:6:",
		"internal/sample/bad.go:7:",
		"internal/sample/bad.go:8:",
		"internal/sample/bad.go:9:",
	}
	if len(violations) != len(wantSubstrings) {
		t.Fatalf("got %d violations %v, want %d", len(violations), violations, len(wantSubstrings))
	}
	for i, want := range wantSubstrings {
		if !strings.HasPrefix(violations[i], want) {
			t.Fatalf("violation[%d] = %q, want prefix %q", i, violations[i], want)
		}
	}
}
