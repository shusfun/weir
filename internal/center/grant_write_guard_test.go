package center

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

var grantWriteMethods = map[string]bool{
	"SetAllNodes":   true,
	"SetNodeIds":    true,
	"ClearNodeIds":  true,
	"AppendNodeIds": true,
	"RemoveNodeIds": true,
}

// grantCreateInitWhitelist 只允许在创建用户初值时调用 User.Create().SetAllNodes(...)。
var grantCreateInitWhitelist = map[string]bool{
	"mail.go":   true,
	"server.go": true,
}

// TestGrantWritesOnlyInGrantService 确保 User 授权字段与 catalog-grants 写入只发生在 grant_service.go。
func TestGrantWritesOnlyInGrantService(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no go files found in internal/center")
	}

	fset := token.NewFileSet()
	checked := 0
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") || name == "grant_service.go" {
			continue
		}
		checked++
		file, parseErr := parser.ParseFile(fset, name, nil, parser.SkipObjectResolution)
		if parseErr != nil {
			t.Fatalf("parse %s: %v", name, parseErr)
		}
		if ast.IsGenerated(file) {
			continue
		}

		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			// 追踪函数内明确属于 Link / SubProfile 的变量名，避免误报。
			nonUserVars := collectNonUserEntVars(fn)

			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				method := sel.Sel.Name
				if grantWriteMethods[method] {
					root, chainMethods := unwindCallChain(sel.X)
					if isNonUserChain(root, chainMethods, nonUserVars) {
						return true
					}
					if grantCreateInitWhitelist[name] && isUserCreateChain(root, chainMethods) {
						return true
					}
					t.Errorf("%s: User grant write %s outside grant_service.go (func %s)", fset.Position(call.Pos()), method, fn.Name.Name)
					return true
				}
				if method == "SetKind" && len(call.Args) == 1 && isCatalogGrantKindArg(call.Args[0]) {
					t.Errorf("%s: catalog-grants Resource write outside grant_service.go (func %s)", fset.Position(call.Pos()), fn.Name.Name)
				}
				return true
			})
		}
	}
	if checked == 0 {
		t.Fatal("no production files scanned")
	}
}

func collectNonUserEntVars(fn *ast.FuncDecl) map[string]bool {
	out := map[string]bool{}
	if fn.Type.Params != nil {
		for _, field := range fn.Type.Params.List {
			if isNonUserEntType(field.Type) {
				for _, name := range field.Names {
					out[name.Name] = true
				}
			}
		}
	}
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		switch stmt := n.(type) {
		case *ast.AssignStmt:
			for i, lhs := range stmt.Lhs {
				ident, ok := lhs.(*ast.Ident)
				if !ok || i >= len(stmt.Rhs) {
					continue
				}
				root, methods := unwindCallChain(stmt.Rhs[i])
				if isNonUserChain(root, methods, out) {
					out[ident.Name] = true
				}
			}
		case *ast.RangeStmt:
			if ident, ok := stmt.X.(*ast.Ident); ok && out[ident.Name] {
				if val, ok := stmt.Value.(*ast.Ident); ok {
					out[val.Name] = true
				}
			}
		}
		return true
	})
	return out
}

func isNonUserEntType(expr ast.Expr) bool {
	star, ok := expr.(*ast.StarExpr)
	if !ok {
		return false
	}
	sel, ok := star.X.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	switch sel.Sel.Name {
	case "Link", "LinkMutation", "LinkCreate", "LinkUpdate", "LinkUpdateOne",
		"SubProfile", "SubProfileMutation", "SubProfileCreate", "SubProfileUpdate", "SubProfileUpdateOne":
		return true
	}
	return false
}

func unwindCallChain(expr ast.Expr) (string, []string) {
	var methods []string
	cur := expr
	for {
		switch x := cur.(type) {
		case *ast.CallExpr:
			if sel, ok := x.Fun.(*ast.SelectorExpr); ok {
				methods = append(methods, sel.Sel.Name)
				cur = sel.X
				continue
			}
			return "", methods
		case *ast.SelectorExpr:
			methods = append(methods, x.Sel.Name)
			cur = x.X
		case *ast.Ident:
			return x.Name, methods
		default:
			return "", methods
		}
	}
}

func isNonUserChain(root string, methods []string, nonUserVars map[string]bool) bool {
	if nonUserVars[root] {
		return true
	}
	for _, m := range methods {
		if m == "Link" || m == "SubProfile" {
			return true
		}
	}
	return false
}

func isUserCreateChain(_ string, methods []string) bool {
	hasCreate, hasUser := false, false
	for _, m := range methods {
		if m == "Create" {
			hasCreate = true
		}
		if m == "User" {
			hasUser = true
		}
	}
	return hasCreate && hasUser
}

func isCatalogGrantKindArg(arg ast.Expr) bool {
	switch x := arg.(type) {
	case *ast.Ident:
		return x.Name == "catalogGrantKind"
	case *ast.BasicLit:
		if x.Kind == token.STRING {
			s, err := strconv.Unquote(x.Value)
			return err == nil && s == "catalog-grants"
		}
	}
	return false
}
