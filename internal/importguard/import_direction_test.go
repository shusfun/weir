package importguard_test

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const modulePrefix = "github.com/shusfun/weir/"

// importRule 定义源目录前缀到禁止依赖的包前缀列表。
type importRule struct {
	sourcePrefixes []string
	forbidden      []string
}

var importDirectionRules = []importRule{
	{
		sourcePrefixes: []string{"packages/"},
		forbidden:      []string{modulePrefix + "internal"},
	},
	{
		sourcePrefixes: []string{"internal/store/"},
		forbidden:      []string{modulePrefix + "internal/center", modulePrefix + "internal/gate"},
	},
	{
		sourcePrefixes: []string{"internal/kernelconf/", "internal/kernels/"},
		forbidden:      []string{modulePrefix + "internal/center", modulePrefix + "internal/gate"},
	},
}

// importAllowlist 登记本单范围外的存量违规，键格式为 "<repo-rel-path> -> <import-path>"。
var importAllowlist = map[string]string{}

func repoRoot(t *testing.T) string {
	t.Helper()
	out, err := exec.Command("git", "rev-parse", "--show-toplevel").Output()
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	return strings.TrimSpace(string(out))
}

func matchPkgPrefix(imp, prefix string) bool {
	return imp == prefix || strings.HasPrefix(imp, prefix+"/")
}

func shouldSkipDir(rel, name string) bool {
	switch name {
	case ".git", "node_modules", "dist":
		return true
	}
	return rel == "internal/store/ent"
}

func checkImportDirection(root string, rules []importRule, allowlist map[string]string) (violations []string, stale []string, parseErrs []string, err error) {
	fset := token.NewFileSet()
	seenAllowlist := make(map[string]bool, len(allowlist))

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
			if shouldSkipDir(rel, d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") {
			return nil
		}

		var matching []importRule
		for _, rule := range rules {
			for _, p := range rule.sourcePrefixes {
				if strings.HasPrefix(rel, p) {
					matching = append(matching, rule)
					break
				}
			}
		}
		if len(matching) == 0 {
			return nil
		}

		file, parseErr := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if parseErr != nil {
			parseErrs = append(parseErrs, rel+": parse imports: "+parseErr.Error())
			return nil
		}
		for _, spec := range file.Imports {
			imp, unqErr := strconv.Unquote(spec.Path.Value)
			if unqErr != nil {
				parseErrs = append(parseErrs, rel+":"+strconv.Itoa(fset.Position(spec.Pos()).Line)+": unquote import "+spec.Path.Value+": "+unqErr.Error())
				continue
			}
			for _, rule := range matching {
				for _, prefix := range rule.forbidden {
					if !matchPkgPrefix(imp, prefix) {
						continue
					}
					key := rel + " -> " + imp
					if _, allowed := allowlist[key]; allowed {
						seenAllowlist[key] = true
						continue
					}
					pos := fset.Position(spec.Pos())
					violations = append(violations, rel+":"+strconv.Itoa(pos.Line)+": forbidden import "+imp)
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, nil, nil, err
	}
	for key := range allowlist {
		if !seenAllowlist[key] {
			stale = append(stale, key)
		}
	}
	return violations, stale, parseErrs, nil
}

func TestImportDirection(t *testing.T) {
	root := repoRoot(t)
	violations, stale, parseErrs, err := checkImportDirection(root, importDirectionRules, importAllowlist)
	if err != nil {
		t.Fatalf("walk repo: %v", err)
	}
	for _, pe := range parseErrs {
		t.Error(pe)
	}
	for _, key := range stale {
		t.Errorf("stale allowlist entry (no longer violated): %s", key)
	}
	for _, v := range violations {
		t.Error(v)
	}
}

func writeGoFixture(t *testing.T, root, rel, content string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestImportDirectionSelfTestPrefixMatching(t *testing.T) {
	if !matchPkgPrefix(modulePrefix+"internal/center", modulePrefix+"internal") {
		t.Fatal("expected internal/center to match internal")
	}
	if matchPkgPrefix(modulePrefix+"internalfoo/bar", modulePrefix+"internal") {
		t.Fatal("expected internalfoo/bar NOT to match internal")
	}

	root := t.TempDir()
	// internal/store/ent must be skipped, while another directory named ent must be scanned.
	writeGoFixture(t, root, "internal/store/ent/gen.go", "package ent\nimport _ \""+modulePrefix+"internal/center\"\n")
	writeGoFixture(t, root, "internal/kernels/ent/bad.go", "package ent\nimport _ \""+modulePrefix+"internal/center\"\n")
	violations, stale, parseErrs, err := checkImportDirection(root, importDirectionRules, nil)
	if err != nil || len(parseErrs) > 0 || len(stale) > 0 {
		t.Fatalf("unexpected error/stale: err=%v parseErrs=%v stale=%v", err, parseErrs, stale)
	}
	if len(violations) != 1 || !strings.HasPrefix(violations[0], "internal/kernels/ent/bad.go:") {
		t.Fatalf("expected only internal/kernels/ent/bad.go violation, got %v", violations)
	}
}

func TestImportDirectionSelfTestDetectsViolation(t *testing.T) {
	root := t.TempDir()
	writeGoFixture(t, root, "packages/sample/a.go", "package sample\nimport _ \""+modulePrefix+"internal/store\"\n")
	violations, stale, parseErrs, err := checkImportDirection(root, importDirectionRules, nil)
	if err != nil || len(parseErrs) > 0 || len(stale) > 0 {
		t.Fatalf("unexpected error/stale: err=%v parseErrs=%v stale=%v", err, parseErrs, stale)
	}
	if len(violations) != 1 || !strings.Contains(violations[0], "packages/sample/a.go:2: forbidden import "+modulePrefix+"internal/store") {
		t.Fatalf("unexpected violations: %v", violations)
	}
}

func TestImportDirectionSelfTestDetectsStaleAllowlist(t *testing.T) {
	root := t.TempDir()
	writeGoFixture(t, root, "packages/sample/clean.go", "package sample\nimport _ \"fmt\"\n")
	staleKey := "packages/sample/clean.go -> " + modulePrefix + "internal/store"
	violations, stale, parseErrs, err := checkImportDirection(root, importDirectionRules, map[string]string{staleKey: "old"})
	if err != nil || len(parseErrs) > 0 || len(violations) > 0 {
		t.Fatalf("unexpected error/violations: err=%v parseErrs=%v violations=%v", err, parseErrs, violations)
	}
	if len(stale) != 1 || stale[0] != staleKey {
		t.Fatalf("expected stale key %q, got %v", staleKey, stale)
	}
}
