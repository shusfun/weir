package center

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"
)

func isIntLit2(expr ast.Expr) bool {
	lit, ok := expr.(*ast.BasicLit)
	return ok && lit.Kind == token.INT && lit.Value == "2"
}

func checkMinIndependentGatesFile(fset *token.FileSet, file *ast.File) []string {
	bannedNames := map[string]bool{
		"threshold":      true,
		"minIndependent": true,
		"minGates":       true,
	}
	var violations []string
	var checkBlock func(inMinIndepFunc bool, n ast.Node)
	checkBlock = func(inMinIndepFunc bool, n ast.Node) {
		ast.Inspect(n, func(node ast.Node) bool {
			switch x := node.(type) {
			case *ast.FuncDecl:
				if x.Body != nil {
					checkBlock(strings.Contains(x.Name.Name, "MinIndependent"), x.Body)
				}
				return false
			case *ast.FuncLit:
				return true
			case *ast.AssignStmt:
				for i := 0; i < len(x.Lhs) && i < len(x.Rhs); i++ {
					lhs, ok := x.Lhs[i].(*ast.Ident)
					if !ok || !bannedNames[lhs.Name] || !isIntLit2(x.Rhs[i]) {
						continue
					}
					pos := fset.Position(x.Pos())
					violations = append(violations, pos.String()+": "+lhs.Name+" "+x.Tok.String()+" 2 (use effectiveMinIndependentGates / defaultAutoOptimizeMinIndependentGates)")
				}
			case *ast.GenDecl:
				if x.Tok != token.CONST {
					return true
				}
				for _, spec := range x.Specs {
					vs, ok := spec.(*ast.ValueSpec)
					if !ok {
						continue
					}
					for i := 0; i < len(vs.Names) && i < len(vs.Values); i++ {
						if !bannedNames[vs.Names[i].Name] || !isIntLit2(vs.Values[i]) {
							continue
						}
						pos := fset.Position(vs.Pos())
						violations = append(violations, pos.String()+": const "+vs.Names[i].Name+" = 2 (use effectiveMinIndependentGates / defaultAutoOptimizeMinIndependentGates)")
					}
				}
			case *ast.ReturnStmt:
				if !inMinIndepFunc {
					return true
				}
				for _, res := range x.Results {
					if isIntLit2(res) {
						pos := fset.Position(x.Pos())
						violations = append(violations, pos.String()+": return 2 in MinIndependent function (use effectiveMinIndependentGates / defaultAutoOptimizeMinIndependentGates)")
					}
				}
			}
			return true
		})
	}
	checkBlock(false, file)
	return violations
}

// TestMinIndependentGatesFallbackGuard 防止独立 VPS 下限的「= 2」回落字面量散落在 auto_optimize_policy.go 之外。
func TestMinIndependentGatesFallbackGuard(t *testing.T) {
	entries, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatalf("glob *.go: %v", err)
	}
	fset := token.NewFileSet()
	var violations []string
	for _, name := range entries {
		if strings.HasSuffix(name, "_test.go") || name == "auto_optimize_policy.go" {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		violations = append(violations, checkMinIndependentGatesFile(fset, file)...)
	}
	if len(violations) > 0 {
		t.Fatalf("duplicate min-independent-gates fallback literal found:\n%s", strings.Join(violations, "\n"))
	}
}

func TestMinIndependentGatesFallbackGuardSelfTest(t *testing.T) {
	src := `package center
const minGates = 2
const otherConst = 2
func helper() int {
	threshold := 2
	return 2
}
func defaultMinIndependent() int {
	return 2
}
`
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "sample.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	got := checkMinIndependentGatesFile(fset, file)
	if len(got) != 3 {
		t.Fatalf("expected 3 violations (const, assign, return), got %d: %v", len(got), got)
	}
}
