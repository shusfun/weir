package center

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func ginImportNames(file *ast.File) (names map[string]bool, dotImport bool) {
	names = map[string]bool{}
	for _, imp := range file.Imports {
		path, err := strconv.Unquote(imp.Path.Value)
		if err != nil || path != "github.com/gin-gonic/gin" {
			continue
		}
		if imp.Name != nil {
			switch imp.Name.Name {
			case "_":
			case ".":
				dotImport = true
			default:
				names[imp.Name.Name] = true
			}
			continue
		}
		names["gin"] = true
	}
	return names, dotImport
}

func isAllowedGinSetModeFunc(filePath string, fn *ast.FuncDecl) bool {
	if fn.Recv != nil {
		return false
	}
	slash := filepath.ToSlash(filePath)
	if strings.HasSuffix(slash, "_test.go") && fn.Name.Name == "TestMain" {
		return true
	}
	if strings.HasSuffix(slash, "apps/weir/center.go") && fn.Name.Name == "runCenter" {
		return true
	}
	return false
}

func findGinSetModeViolations(fset *token.FileSet, filePath string, file *ast.File) []string {
	pkgs, dotImport := ginImportNames(file)
	if len(pkgs) == 0 && !dotImport {
		return nil
	}
	var violations []string
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		if isAllowedGinSetModeFunc(filePath, fn) {
			continue
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			switch fun := call.Fun.(type) {
			case *ast.SelectorExpr:
				if fun.Sel.Name != "SetMode" {
					return true
				}
				pkgIdent, ok := fun.X.(*ast.Ident)
				if !ok || !pkgs[pkgIdent.Name] {
					return true
				}
			case *ast.Ident:
				if !dotImport || fun.Name != "SetMode" {
					return true
				}
			default:
				return true
			}
			pos := fset.Position(call.Pos())
			violations = append(violations, pos.Filename+":"+strconv.Itoa(pos.Line)+": gin.SetMode is only allowed in TestMain and apps/weir/center.go:runCenter")
			return true
		})
	}
	return violations
}

// TestGinSetModeGuard ensures gin.SetMode is only called inside TestMain (in *_test.go)
// or the real process entrypoint (apps/weir/center.go:runCenter) across internal/** and apps/**.
func TestGinSetModeGuard(t *testing.T) {
	repoRoot := filepath.Join("..", "..")
	fset := token.NewFileSet()
	var violations []string
	for _, root := range []string{"internal", "apps"} {
		dir := filepath.Join(repoRoot, root)
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				if d.Name() == "ent" || d.Name() == "node_modules" || d.Name() == "static" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(d.Name(), ".go") {
				return nil
			}
			file, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(repoRoot, path)
			if err != nil {
				rel = path
			}
			violations = append(violations, findGinSetModeViolations(fset, rel, file)...)
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", root, err)
		}
	}
	if len(violations) > 0 {
		for _, v := range violations {
			t.Error(v)
		}
	}
}

func TestGinSetModeGuardSelfTest(t *testing.T) {
	const src = `package center

import (
	"sync"
	"testing"

	ginalias "github.com/gin-gonic/gin"
)

var once sync.Once

func TestMain(m *testing.M) {
	ginalias.SetMode(ginalias.TestMode)
}

func helper() {
	ginalias.SetMode(ginalias.ReleaseMode)
}

func TestBad(t *testing.T) {
	once.Do(func() { ginalias.SetMode(ginalias.ReleaseMode) })
}
`
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "sample_test.go", src, 0)
	if err != nil {
		t.Fatalf("parse sample: %v", err)
	}
	got := findGinSetModeViolations(fset, "internal/center/sample_test.go", file)
	if len(got) != 2 {
		t.Fatalf("expected 2 violations, got %d: %v", len(got), got)
	}
	if got[0] != "sample_test.go:17: gin.SetMode is only allowed in TestMain and apps/weir/center.go:runCenter" {
		t.Fatalf("unexpected violation[0]: %s", got[0])
	}
	if got[1] != "sample_test.go:21: gin.SetMode is only allowed in TestMain and apps/weir/center.go:runCenter" {
		t.Fatalf("unexpected violation[1]: %s", got[1])
	}

	const dotSrc = `package main

import . "github.com/gin-gonic/gin"

func runCenter() {
	SetMode(ReleaseMode)
}

func other() {
	SetMode(DebugMode)
}
`
	dotFile, err := parser.ParseFile(fset, "apps/weir/center.go", dotSrc, 0)
	if err != nil {
		t.Fatalf("parse dot sample: %v", err)
	}
	dotGot := findGinSetModeViolations(fset, "apps/weir/center.go", dotFile)
	if len(dotGot) != 1 || dotGot[0] != "apps/weir/center.go:10: gin.SetMode is only allowed in TestMain and apps/weir/center.go:runCenter" {
		t.Fatalf("unexpected dot-import violations: %v", dotGot)
	}

	// 非测试文件里的 TestMain 不允许调用 gin.SetMode
	nonTestFile, err := parser.ParseFile(fset, "prod.go", src, 0)
	if err != nil {
		t.Fatalf("parse prod sample: %v", err)
	}
	prodGot := findGinSetModeViolations(fset, "internal/center/prod.go", nonTestFile)
	if len(prodGot) != 3 {
		t.Fatalf("expected 3 violations in non-test file including TestMain, got %d: %v", len(prodGot), prodGot)
	}
}
