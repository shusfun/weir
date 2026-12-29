package center

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"
)

func isParallelCall(call *ast.CallExpr) bool {
	if ident, ok := call.Fun.(*ast.Ident); ok && ident.Name == "parallelTest" {
		return true
	}
	if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Parallel" {
		return true
	}
	return false
}

func isSlogSetDefaultCall(call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "SetDefault" {
		return false
	}
	pkgIdent, ok := sel.X.(*ast.Ident)
	return ok && pkgIdent.Name == "slog"
}

func isTRunCall(call *ast.CallExpr) (*ast.FuncLit, bool) {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Run" || len(call.Args) < 2 {
		return nil, false
	}
	fnLit, ok := call.Args[1].(*ast.FuncLit)
	return fnLit, ok
}

// TestNoGlobalSlogInParallelTestsGuard 防止同一个测试函数（含子测试闭包）同时调用 parallelTest/t.Parallel 与 slog.SetDefault。
func TestNoGlobalSlogInParallelTestsGuard(t *testing.T) {
	entries, err := filepath.Glob("*_test.go")
	if err != nil {
		t.Fatalf("glob *_test.go: %v", err)
	}
	fset := token.NewFileSet()
	var violations []string
	var checkScope func(label string, body *ast.BlockStmt, parentParallel bool)
	checkScope = func(label string, body *ast.BlockStmt, parentParallel bool) {
		if body == nil {
			return
		}
		var hasParallel, hasSetDefault bool
		var setDefaultPos token.Position
		var subTests []*ast.FuncLit
		var subLabels []string

		ast.Inspect(body, func(n ast.Node) bool {
			if n == nil {
				return false
			}
			// 不跨入 t.Run 的子测试闭包，单独递归判定作用域。
			if call, ok := n.(*ast.CallExpr); ok {
				if fnLit, ok := isTRunCall(call); ok {
					subTests = append(subTests, fnLit)
					subLabels = append(subLabels, label+"/"+fset.Position(call.Pos()).String())
					return false
				}
				if isParallelCall(call) {
					hasParallel = true
				}
				if isSlogSetDefaultCall(call) {
					hasSetDefault = true
					setDefaultPos = fset.Position(call.Pos())
				}
			}
			return true
		})

		effectiveParallel := parentParallel || hasParallel
		if effectiveParallel && hasSetDefault {
			violations = append(violations, setDefaultPos.String()+": "+label+" calls slog.SetDefault in a parallel test")
		}
		for i, fn := range subTests {
			checkScope(subLabels[i], fn.Body, effectiveParallel)
		}
	}

	for _, name := range entries {
		if name == "test_global_slog_guard_test.go" {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || !strings.HasPrefix(fn.Name.Name, "Test") {
				continue
			}
			checkScope(name+":"+fn.Name.Name, fn.Body, false)
		}
	}
	if len(violations) > 0 {
		t.Fatalf("parallel tests mutating global slog logger:\n%s", strings.Join(violations, "\n"))
	}
}
