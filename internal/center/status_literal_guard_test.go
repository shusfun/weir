package center

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/internal/store/ent/user"
)

var entStatusLiterals = map[string]string{
	string(gate.StatusActive):  "gate.StatusActive",
	string(gate.StatusRevoked): "gate.StatusRevoked",
}

var entRoleLiterals = map[string]string{
	string(user.RoleAdmin):  "user.RoleAdmin",
	string(user.RoleUser):   "user.RoleUser",
	string(gate.RoleGate):   "gate.RoleGate",
	string(gate.RoleScout):  "gate.RoleScout",
	string(node.RoleClient): "node.RoleClient",
	string(node.RoleRelay):  "node.RoleRelay",
}

var statusRoleLiteralExceptions = map[string]struct {
	field  string
	val    string
	count  int
	reason string
}{
	// uninstallPlan.Role 是部署角色（center/gate/standalone），不是 ent gate.Role。
	"cli.go": {field: "Role", val: "gate", count: 1, reason: "uninstallPlan.Role 非 ent 枚举"},
}

func isExceptedStatusOrRoleLiteral(fileName, field, val string) bool {
	ex, ok := statusRoleLiteralExceptions[fileName]
	return ok && ex.field == field && ex.val == val
}

func scanEntStatusOrRoleLiterals(fset *token.FileSet, name string, file *ast.File, seen map[string]int) []string {
	var errs []string
	recordException := func() {
		if seen != nil {
			seen[name]++
		}
	}
	ast.Inspect(file, func(n ast.Node) bool {
		switch stmt := n.(type) {
		case *ast.BinaryExpr:
			if stmt.Op != token.EQL && stmt.Op != token.NEQ {
				return true
			}
			field, lit, kind, ok := matchStatusOrRoleLiteral(stmt)
			if !ok {
				return true
			}
			val, err := strconv.Unquote(lit.Value)
			if err != nil {
				return true
			}
			if isExceptedStatusOrRoleLiteral(name, field, val) {
				recordException()
				return true
			}
			switch field {
			case "Status":
				if constName, bad := entStatusLiterals[val]; bad {
					errs = append(errs, fset.Position(stmt.Pos()).String()+": compare .Status with string literal "+strconv.Quote(val)+"; use "+constName)
				}
			case "Role":
				if constName, bad := entRoleLiterals[val]; bad {
					if kind == "getstring" {
						errs = append(errs, fset.Position(stmt.Pos()).String()+": compare GetString(\"role\") with string literal "+strconv.Quote(val)+"; use string("+constName+")")
					} else {
						errs = append(errs, fset.Position(stmt.Pos()).String()+": compare .Role with string literal "+strconv.Quote(val)+"; use "+constName)
					}
				}
			}
		case *ast.SwitchStmt:
			if stmt.Tag == nil || stmt.Body == nil {
				return true
			}
			field, kind, ok := statusOrRoleExpr(stmt.Tag)
			if !ok {
				return true
			}
			for _, item := range stmt.Body.List {
				cc, ok := item.(*ast.CaseClause)
				if !ok {
					continue
				}
				for _, expr := range cc.List {
					lit, ok := stringBasicLit(expr)
					if !ok {
						continue
					}
					val, err := strconv.Unquote(lit.Value)
					if err != nil {
						continue
					}
					if isExceptedStatusOrRoleLiteral(name, field, val) {
						recordException()
						continue
					}
					switch field {
					case "Status":
						if constName, bad := entStatusLiterals[val]; bad {
							errs = append(errs, fset.Position(expr.Pos()).String()+": switch .Status case string literal "+strconv.Quote(val)+"; use "+constName)
						}
					case "Role":
						if constName, bad := entRoleLiterals[val]; bad {
							if kind == "getstring" {
								errs = append(errs, fset.Position(expr.Pos()).String()+": switch GetString(\"role\") case string literal "+strconv.Quote(val)+"; use string("+constName+")")
							} else {
								errs = append(errs, fset.Position(expr.Pos()).String()+": switch .Role case string literal "+strconv.Quote(val)+"; use "+constName)
							}
						}
					}
				}
			}
		}
		return true
	})
	return errs
}

// TestNoEntStatusOrRoleLiteralsInCenter 确保 internal/center 生产代码比较 .Status/.Role、
// switch .Status/.Role 或 GetString("role") 时使用 ent 生成的枚举常量，而非硬编码字符串字面量。
//
// 注：仅覆盖 gate.Status 与 user/gate/node.Role 的枚举值，避免误报探测结果、草稿、工单等
// 非 ent 结构体上的同名字符串字段（如 "passed" / "down" / "pending"）。
func TestNoEntStatusOrRoleLiteralsInCenter(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no go files found in internal/center")
	}

	fset := token.NewFileSet()
	seen := map[string]int{}
	checked := 0
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, parseErr := parser.ParseFile(fset, name, nil, parser.SkipObjectResolution)
		if parseErr != nil {
			t.Fatalf("parse %s: %v", name, parseErr)
		}
		if ast.IsGenerated(file) {
			continue
		}
		checked++
		for _, msg := range scanEntStatusOrRoleLiterals(fset, name, file, seen) {
			t.Error(msg)
		}
	}
	if checked == 0 {
		t.Fatal("no production files scanned")
	}
	for name, ex := range statusRoleLiteralExceptions {
		if got := seen[name]; got < ex.count {
			t.Errorf("statusRoleLiteralExceptions[%q] allows %d occurrences, but found only %d; 请缩小例外条目 (%s)", name, ex.count, got, ex.reason)
		} else if got > ex.count {
			t.Errorf("statusRoleLiteralExceptions[%q] allows %d occurrences, but found %d; 请勿新增硬编码枚举字面量 (%s)", name, ex.count, got, ex.reason)
		}
	}
}

func TestStatusLiteralGuardCatchesSwitchGetStringRole(t *testing.T) {
	const src = `package p
func f(c interface{ GetString(string) string }) {
	switch c.GetString("role") {
	case "admin":
	case "user":
	}
}`
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "sample.go", src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	errs := scanEntStatusOrRoleLiterals(fset, "sample.go", file, nil)
	if len(errs) != 2 {
		t.Fatalf("expected 2 violations for switch GetString(\"role\"), got %d: %v", len(errs), errs)
	}
	if !strings.Contains(errs[0], "user.RoleAdmin") || !strings.Contains(errs[1], "user.RoleUser") {
		t.Fatalf("unexpected violation messages: %v", errs)
	}
}

func matchStatusOrRoleLiteral(bin *ast.BinaryExpr) (string, *ast.BasicLit, string, bool) {
	if field, kind, ok := statusOrRoleExpr(bin.X); ok {
		if lit, ok := stringBasicLit(bin.Y); ok {
			return field, lit, kind, true
		}
	}
	if field, kind, ok := statusOrRoleExpr(bin.Y); ok {
		if lit, ok := stringBasicLit(bin.X); ok {
			return field, lit, kind, true
		}
	}
	return "", nil, "", false
}

func statusOrRoleExpr(expr ast.Expr) (string, string, bool) {
	if field, ok := statusOrRoleSelector(expr); ok {
		return field, "selector", true
	}
	if isGetStringRoleCall(expr) {
		return "Role", "getstring", true
	}
	return "", "", false
}

func unwrapParens(expr ast.Expr) ast.Expr {
	for {
		paren, ok := expr.(*ast.ParenExpr)
		if !ok {
			return expr
		}
		expr = paren.X
	}
}

func statusOrRoleSelector(expr ast.Expr) (string, bool) {
	for {
		expr = unwrapParens(expr)
		call, ok := expr.(*ast.CallExpr)
		if !ok {
			break
		}
		ident, ok := unwrapParens(call.Fun).(*ast.Ident)
		if !ok || ident.Name != "string" || len(call.Args) != 1 {
			break
		}
		expr = call.Args[0]
	}
	sel, ok := expr.(*ast.SelectorExpr)
	if !ok {
		return "", false
	}
	if sel.Sel.Name == "Status" || sel.Sel.Name == "Role" {
		return sel.Sel.Name, true
	}
	return "", false
}

func isGetStringRoleCall(expr ast.Expr) bool {
	call, ok := unwrapParens(expr).(*ast.CallExpr)
	if !ok || len(call.Args) != 1 {
		return false
	}
	sel, ok := unwrapParens(call.Fun).(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "GetString" {
		return false
	}
	lit, ok := stringBasicLit(call.Args[0])
	if !ok {
		return false
	}
	val, err := strconv.Unquote(lit.Value)
	return err == nil && val == "role"
}

func stringBasicLit(expr ast.Expr) (*ast.BasicLit, bool) {
	lit, ok := unwrapParens(expr).(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return nil, false
	}
	return lit, true
}
