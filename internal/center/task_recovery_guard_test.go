package center

import (
	"go/ast"
	"go/constant"
	"go/parser"
	"go/token"
	"go/types"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// TestTaskLabelsHaveRecoveryOrExpiry 守卫 taskLabels 中每个键都必须满足其一：
//  1. 存在恢复调用点：显式 note(key, nil)，或在非 nil-check 错误分支中直接传 err 变量/调用（如 runNetStep / steps.note）；
//  2. 在 taskAlertTTL 中登记了明确的过期时长（> 0），避免一次性事件告警永不清除。
func TestTaskLabelsHaveRecoveryOrExpiry(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	var parsed []*ast.File
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, parseErr := parser.ParseFile(fset, name, nil, 0)
		if parseErr != nil {
			t.Fatalf("parse %s: %v", name, parseErr)
		}
		parsed = append(parsed, f)
	}

	constMap := collectStringConsts(parsed)
	ttls := readTaskAlertTTLMap(parsed)

	hasRecovery := map[string]bool{}
	hasFailure := map[string]bool{}

	for _, f := range parsed {
		ast.Inspect(f, func(n ast.Node) bool {
			// 识别 runNetStep(lock, taskName, fn) 调用，内部无条件执行 report.note(taskName, runErr)。
			if call, ok := n.(*ast.CallExpr); ok {
				if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "runNetStep" && len(call.Args) >= 2 {
					if key, ok := resolveStringLitOrConst(call.Args[1], constMap); ok {
						hasFailure[key] = true
						hasRecovery[key] = true
					}
				}
			}
			return true
		})
		// 用栈跟踪外层 if 条件，识别是否处在 err != nil 的仅失败分支。
		walkWithIfStack(f, nil, func(n ast.Node, conds []ast.Expr) {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) != 2 {
				return
			}
			key, ok := resolveStringLitOrConst(call.Args[0], constMap)
			if !ok {
				return
			}
			if !isNoteCall(call.Fun) {
				return
			}
			if _, known := taskLabels[key]; !known {
				return
			}
			arg := call.Args[1]
			if id, ok := arg.(*ast.Ident); ok && id.Name == "nil" {
				hasRecovery[key] = true
				return
			}
			hasFailure[key] = true
			if !isDefinitelyNonNilErrArg(arg, conds) {
				hasRecovery[key] = true
			}
		})
	}

	var missing []string
	for key := range taskLabels {
		if hasRecovery[key] {
			continue
		}
		if d, ok := ttls[key]; ok && d > 0 {
			continue
		}
		reason := "no recovery call and no taskAlertTTL entry"
		if !hasFailure[key] {
			reason = "never passed to note() or runNetStep() and no taskAlertTTL entry"
		}
		missing = append(missing, key+" ("+reason+")")
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		t.Fatalf("taskLabels keys missing recovery path or TTL expiry:\n%s", strings.Join(missing, "\n"))
	}
}

func isNoteCall(fun ast.Expr) bool {
	switch fn := fun.(type) {
	case *ast.Ident:
		return fn.Name == "note"
	case *ast.SelectorExpr:
		return fn.Sel.Name == "note"
	}
	return false
}

func collectStringConsts(files []*ast.File) map[string]string {
	out := map[string]string{}
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			vs, ok := n.(*ast.ValueSpec)
			if !ok || len(vs.Names) != len(vs.Values) {
				return true
			}
			for i, name := range vs.Names {
				if lit, ok := vs.Values[i].(*ast.BasicLit); ok && lit.Kind == token.STRING {
					v := constant.MakeFromLiteral(lit.Value, token.STRING, 0)
					if v.Kind() == constant.String {
						out[name.Name] = constant.StringVal(v)
					}
				}
			}
			return true
		})
	}
	return out
}

func resolveStringLitOrConst(expr ast.Expr, consts map[string]string) (string, bool) {
	switch e := expr.(type) {
	case *ast.BasicLit:
		if e.Kind == token.STRING {
			v := constant.MakeFromLiteral(e.Value, token.STRING, 0)
			if v.Kind() == constant.String {
				return constant.StringVal(v), true
			}
		}
	case *ast.Ident:
		if v, ok := consts[e.Name]; ok {
			return v, true
		}
	}
	return "", false
}

// readTaskAlertTTLMap 从 AST 读取 var taskAlertTTL = map[string]time.Duration{...} 的键集合（存在即视为已配置正 TTL，运行时另测）。
func readTaskAlertTTLMap(files []*ast.File) map[string]int {
	out := map[string]int{}
	for _, f := range files {
		for _, decl := range f.Decls {
			gd, ok := decl.(*ast.GenDecl)
			if !ok || gd.Tok != token.VAR {
				continue
			}
			for _, spec := range gd.Specs {
				vs, ok := spec.(*ast.ValueSpec)
				if !ok || len(vs.Names) != 1 || vs.Names[0].Name != "taskAlertTTL" || len(vs.Values) != 1 {
					continue
				}
				cl, ok := vs.Values[0].(*ast.CompositeLit)
				if !ok {
					continue
				}
				for _, elt := range cl.Elts {
					kv, ok := elt.(*ast.KeyValueExpr)
					if !ok {
						continue
					}
					if key, ok := resolveStringLitOrConst(kv.Key, nil); ok {
						out[key] = 1
					}
				}
			}
		}
	}
	return out
}

func walkWithIfStack(node ast.Node, conds []ast.Expr, visit func(ast.Node, []ast.Expr)) {
	if node == nil {
		return
	}
	visit(node, conds)
	switch n := node.(type) {
	case *ast.IfStmt:
		if n.Init != nil {
			walkWithIfStack(n.Init, conds, visit)
		}
		walkWithIfStack(n.Cond, conds, visit)
		thenConds := append(conds[:len(conds):len(conds)], n.Cond)
		walkWithIfStack(n.Body, thenConds, visit)
		if n.Else != nil {
			// else 分支里原条件为假，不继承该非 nil 错误条件。
			walkWithIfStack(n.Else, conds, visit)
		}
	default:
		ast.Inspect(node, func(child ast.Node) bool {
			if child == nil || child == node {
				return true
			}
			if _, ok := child.(*ast.IfStmt); ok {
				walkWithIfStack(child, conds, visit)
				return false
			}
			visit(child, conds)
			return true
		})
	}
}

func isDefinitelyNonNilErrArg(arg ast.Expr, conds []ast.Expr) bool {
	// 明显构造的错误值（fmt.Errorf / errors.New / wrapped / errStoreClosed）永不为 nil。
	switch e := arg.(type) {
	case *ast.CallExpr:
		if sel, ok := e.Fun.(*ast.SelectorExpr); ok {
			if pkg, ok := sel.X.(*ast.Ident); ok {
				if (pkg.Name == "fmt" && sel.Sel.Name == "Errorf") || (pkg.Name == "errors" && sel.Sel.Name == "New") {
					return true
				}
			}
		}
	case *ast.Ident:
		if e.Name == "wrapped" || e.Name == "errStoreClosed" || e.Name == "unreadableErr" {
			return true
		}
		for _, c := range conds {
			if condChecksNotNil(c, e.Name) {
				return true
			}
		}
	}
	// 保证未使用导入检查通过（占位）。
	_ = types.Universe
	return false
}

func condChecksNotNil(expr ast.Expr, name string) bool {
	be, ok := expr.(*ast.BinaryExpr)
	if !ok {
		return false
	}
	if be.Op == token.LAND {
		return condChecksNotNil(be.X, name) || condChecksNotNil(be.Y, name)
	}
	if be.Op == token.NEQ {
		if x, ok := be.X.(*ast.Ident); ok && x.Name == name {
			if y, ok := be.Y.(*ast.Ident); ok && y.Name == "nil" {
				return true
			}
		}
		if y, ok := be.Y.(*ast.Ident); ok && y.Name == name {
			if x, ok := be.X.(*ast.Ident); ok && x.Name == "nil" {
				return true
			}
		}
	}
	return false
}
