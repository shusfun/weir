package center

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// gateEligibilityEntrypointFiles 是 G2 守卫检查的三个统一入口文件。
var gateEligibilityEntrypointFiles = []string{
	"vps_advisor.go",
	"scenario_orchestrator.go",
	"rate_rank.go",
}

var gateEligibilityForbiddenCalls = map[string]bool{
	"colocated":                 true,
	"gateRateLimited":           true,
	"isQuotaProtected":          true,
	"gateQuotaExceededUnbilled": true,
}

var gateEligibilityForbiddenIdents = map[string]bool{
	"advisorCPUStealWarnPct":    true,
	"advisorCPUStealExcludePct": true,
}

// gateEligibilitySymbolHomes 规定资格判定相关函数/常量的唯一定义位置。
var gateEligibilitySymbolHomes = map[string]string{
	"gateRateLimited":              "gate_eligibility.go",
	"isQuotaProtected":             "gate_eligibility.go",
	"gateQuotaExceededUnbilled":    "gate_eligibility.go",
	"gateQuotaExceededUnbilledMsg": "gate_eligibility.go",
	"quotaWarningReason":           "gate_eligibility.go",
	"gateQuotaAdvice":              "gate_eligibility.go",
	"advisorCPUStealWarnPct":       "gate_eligibility.go",
	"advisorCPUStealExcludePct":    "gate_eligibility.go",
	"colocated":                    "node_access.go",
}

// inspectGateEligibilityUsage 检查单个源码文件是否绕过 gateEligibilityBatch 直接调用底层判定函数或引用阈值常量。
func inspectGateEligibilityUsage(fset *token.FileSet, filename string, src any) ([]string, error) {
	file, err := parser.ParseFile(fset, filename, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	var violations []string
	ast.Inspect(file, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.CallExpr:
			if ident, ok := node.Fun.(*ast.Ident); ok && gateEligibilityForbiddenCalls[ident.Name] {
				pos := fset.Position(ident.Pos())
				violations = append(violations, pos.String()+": forbidden call "+ident.Name+"(...)")
			}
		case *ast.Ident:
			if gateEligibilityForbiddenIdents[node.Name] {
				pos := fset.Position(node.Pos())
				violations = append(violations, pos.String()+": forbidden identifier "+node.Name)
			}
		}
		return true
	})
	return violations, nil
}

// TestGateEligibilityGuard 确保推荐、编排与排序三处入口不绕过 gateEligibilityBatch，
// 且底层资格判定函数与阈值常量仅在约定文件中定义。
func TestGateEligibilityGuard(t *testing.T) {
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()

	for _, name := range gateEligibilityEntrypointFiles {
		path := filepath.Join(dir, name)
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("required entrypoint file missing: %s (%v)", path, err)
		}
		violations, err := inspectGateEligibilityUsage(fset, path, nil)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		for _, v := range violations {
			t.Errorf("%s", v)
		}
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		path := filepath.Join(dir, name)
		file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		for _, decl := range file.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if d.Recv != nil || d.Name == nil {
					continue
				}
				if home, tracked := gateEligibilitySymbolHomes[d.Name.Name]; tracked && name != home {
					t.Errorf("%s: func %s must only be defined in %s", fset.Position(d.Pos()), d.Name.Name, home)
				}
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					vs, ok := spec.(*ast.ValueSpec)
					if !ok {
						continue
					}
					for _, ident := range vs.Names {
						if home, tracked := gateEligibilitySymbolHomes[ident.Name]; tracked && name != home {
							t.Errorf("%s: symbol %s must only be defined in %s", fset.Position(ident.Pos()), ident.Name, home)
						}
					}
				}
			}
		}
	}
}

func TestGateEligibilityGuardSelfTest(t *testing.T) {
	fset := token.NewFileSet()
	badSrc := `package center
func probe(g *int) bool {
	return colocated(g)
}
`
	violations, err := inspectGateEligibilityUsage(fset, "sample.go", badSrc)
	if err != nil {
		t.Fatalf("unexpected parse error: %v", err)
	}
	if len(violations) == 0 {
		t.Fatal("expected guard to catch colocated(g) call, got none")
	}
	if !strings.Contains(strings.Join(violations, "\n"), "colocated") {
		t.Fatalf("expected violation mentioning colocated, got %v", violations)
	}

	badExcludeSrc := `package center
func probeSteal(v float64) bool {
	return v >= advisorCPUStealExcludePct
}
`
	excludeViolations, err := inspectGateEligibilityUsage(fset, "sample_exclude.go", badExcludeSrc)
	if err != nil {
		t.Fatalf("unexpected parse error: %v", err)
	}
	if len(excludeViolations) == 0 {
		t.Fatal("expected guard to catch advisorCPUStealExcludePct reference, got none")
	}
	if !strings.Contains(strings.Join(excludeViolations, "\n"), "advisorCPUStealExcludePct") {
		t.Fatalf("expected violation mentioning advisorCPUStealExcludePct, got %v", excludeViolations)
	}
}
