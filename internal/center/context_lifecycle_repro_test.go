package center

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"
)

func TestEventsAndDownloadFinishAvoidBareBackgroundContext(t *testing.T) {
	parallelTest(t)
	isContextBackground := func(expr ast.Expr) bool {
		call, ok := expr.(*ast.CallExpr)
		if !ok || len(call.Args) != 0 {
			return false
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Background" {
			return false
		}
		ident, ok := sel.X.(*ast.Ident)
		return ok && ident.Name == "context"
	}

	checks := []struct {
		file    string
		fn      string
		methods []string
	}{
		{
			file:    "events.go",
			fn:      "broadcastConsoleEvent",
			methods: []string{"PublishConsoleEvent"},
		},
		{
			file:    "kernel_admin.go",
			fn:      "startKernelFetch",
			methods: []string{"Save", "IDs", "bumpGates", "saveKernelDefault", "ensureKernelDefault"},
		},
		{
			file:    "dsh.go",
			fn:      "fetchDSH",
			methods: []string{"Save"},
		},
	}

	fset := token.NewFileSet()
	for _, tc := range checks {
		want := map[string]bool{}
		for _, m := range tc.methods {
			want[m] = true
		}
		file, err := parser.ParseFile(fset, tc.file, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", tc.file, err)
		}
		foundFn := false
		for _, decl := range file.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok || fd.Name.Name != tc.fn || fd.Body == nil {
				continue
			}
			foundFn = true
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok || !want[sel.Sel.Name] {
					return true
				}
				for _, arg := range call.Args {
					if isContextBackground(arg) {
						pos := fset.Position(arg.Pos())
						t.Errorf("%s:%d: %s.%s passes bare context.Background()", tc.file, pos.Line, tc.fn, sel.Sel.Name)
					}
				}
				return true
			})
		}
		if !foundFn {
			t.Fatalf("function %s not found in %s", tc.fn, tc.file)
		}
	}
}
