package center

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// allowedPkgFuncVars 列出确需保留在包级的 func 类型 var 及原因。
// 测试可替换的钩子一律收进 Server.hooks 或显式参数，不再使用包级 var。
var allowedPkgFuncVars = map[string]string{}

// allowedTestAssignedPkgVars 列出确需由测试直接赋值的包级 var 及原因。
var allowedTestAssignedPkgVars = map[string]string{}

// TestNoMutablePackageHooks 使用 go/ast 扫描 internal/center：
//  1. 禁止非测试文件声明包级 func 类型 var（含 func 字面量初始化）；
//  2. 禁止测试文件给任何包级 var 赋值（避免并行测试或后台协程发生 DATA RACE）。
func TestNoMutablePackageHooks(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	pkgVars := map[string]string{}
	funcVars := map[string]string{}

	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, filepath.Join(".", e.Name()), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range file.Decls {
			gd, ok := decl.(*ast.GenDecl)
			if !ok || gd.Tok != token.VAR {
				continue
			}
			for _, spec := range gd.Specs {
				vs := spec.(*ast.ValueSpec)
				for i, name := range vs.Names {
					if name.Name == "_" {
						continue
					}
					pos := fset.Position(name.Pos()).String()
					pkgVars[name.Name] = pos
					if _, isFuncType := vs.Type.(*ast.FuncType); isFuncType {
						funcVars[name.Name] = pos
						continue
					}
					if i < len(vs.Values) {
						if _, isFuncLit := vs.Values[i].(*ast.FuncLit); isFuncLit {
							funcVars[name.Name] = pos
						}
					}
				}
			}
		}
	}

	if len(pkgVars) == 0 {
		t.Fatal("no package-level vars scanned in internal/center")
	}

	var funcVarNames []string
	for name := range funcVars {
		if _, ok := allowedPkgFuncVars[name]; !ok {
			funcVarNames = append(funcVarNames, name)
		}
	}
	sort.Strings(funcVarNames)
	for _, name := range funcVarNames {
		t.Errorf("%s: package-level func var %q is forbidden; move to Server.hooks or pass as parameter", funcVars[name], name)
	}
	for name := range allowedPkgFuncVars {
		if _, ok := funcVars[name]; !ok {
			t.Errorf("stale allowedPkgFuncVars entry %q", name)
		}
	}

	assigned := map[string][]string{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, filepath.Join(".", e.Name()), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			switch stmt := n.(type) {
			case *ast.AssignStmt:
				if stmt.Tok == token.DEFINE {
					return true
				}
				for _, lhs := range stmt.Lhs {
					if id, ok := lhs.(*ast.Ident); ok {
						if _, isPkg := pkgVars[id.Name]; isPkg {
							assigned[id.Name] = append(assigned[id.Name], fset.Position(id.Pos()).String())
						}
					}
				}
			case *ast.IncDecStmt:
				if id, ok := stmt.X.(*ast.Ident); ok {
					if _, isPkg := pkgVars[id.Name]; isPkg {
						assigned[id.Name] = append(assigned[id.Name], fset.Position(id.Pos()).String())
					}
				}
			}
			return true
		})
	}

	var assignedNames []string
	for name := range assigned {
		if _, ok := allowedTestAssignedPkgVars[name]; !ok {
			assignedNames = append(assignedNames, name)
		}
	}
	sort.Strings(assignedNames)
	for _, name := range assignedNames {
		sort.Strings(assigned[name])
		t.Errorf("package-level var %q (defined at %s) is assigned in tests: %s", name, pkgVars[name], strings.Join(assigned[name], ", "))
	}
	for name := range allowedTestAssignedPkgVars {
		if _, ok := assigned[name]; !ok {
			t.Errorf("stale allowedTestAssignedPkgVars entry %q", name)
		}
	}
}
