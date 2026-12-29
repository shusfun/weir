package kernels

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

const kernelCachePkgPath = "github.com/shusfun/weir/internal/kernels"

// allowedKernelCachePutCallers 是唯一允许调用 (kernels.Cache).Put 的生产文件。
// 三个入口都必须在写缓存前的同一函数内先校验 Linux ELF 格式与目标架构。
var allowedKernelCachePutCallers = map[string]string{
	"internal/kernels/fetch.go":        "ValidateLinuxBinary",
	"internal/kernels/artifact.go":     "ExtractArtifact",
	"internal/center/kernel_import.go": "ValidateLinuxBinary",
}

// allowedKernelCacheWriteFiles 是唯一允许直接向 kernels.Cache 目录落盘的实现文件。
// 说明：internal/gate/kernel_download.go 写入的是 Gate 本地 a.kernelsDir()，不经过 kernels.Cache。
var allowedKernelCacheWriteFiles = map[string]bool{
	"internal/kernels/cache.go":                 true,
	"internal/kernels/cache_owner_unix.go":      true,
	"internal/kernels/cache_replace_windows.go": true,
	"internal/kernels/cache_stat_other.go":      true,
	"internal/kernels/cache_stat_unix.go":       true,
	"internal/kernels/cache_stat_unix_other.go": true,
}

func isKernelCacheType(t types.Type, wantPkgPath string) bool {
	if t == nil {
		return false
	}
	if ptr, ok := t.(*types.Pointer); ok {
		t = ptr.Elem()
	}
	named, ok := t.(*types.Named)
	if !ok || named.Obj() == nil || named.Obj().Pkg() == nil {
		return false
	}
	return named.Obj().Name() == "Cache" && named.Obj().Pkg().Path() == wantPkgPath
}

func callFuncName(call *ast.CallExpr) string {
	switch fn := call.Fun.(type) {
	case *ast.Ident:
		return fn.Name
	case *ast.SelectorExpr:
		return fn.Sel.Name
	}
	return ""
}

// inspectKernelCacheWriteFileWithTypes 对单个已类型检查的 Go 文件做函数级校验：
//  1. 接收者识别严格基于 go/types（Cache / *Cache 且来自 wantCachePkgPath），不按变量名猜测；
//  2. 允许调用 Cache.Put 的文件必须在**同一函数内**先调用指定 ELF 校验函数，再调用 Cache.Put；
//  3. 非允许文件里同一函数内既引用 kernels.Cache 类型又直接写文件系统时报错。
func inspectKernelCacheWriteFileWithTypes(fset *token.FileSet, rel string, file *ast.File, info *types.Info, wantCachePkgPath string) []string {
	var violations []string
	checkBody := func(body *ast.BlockStmt) {
		if body == nil {
			return
		}
		var putCalls []*ast.CallExpr
		firstValidatorPos := map[string]token.Pos{}
		fnUsesCache := false
		fnWritesFS := false

		ast.Inspect(body, func(inner ast.Node) bool {
			if inner == nil {
				return false
			}
			// Nested FuncLit is checked as its own function scope.
			if _, isLit := inner.(*ast.FuncLit); isLit {
				return false
			}
			switch x := inner.(type) {
			case *ast.CallExpr:
				if sel, ok := x.Fun.(*ast.SelectorExpr); ok {
					name := sel.Sel.Name
					if name == "Put" && isKernelCacheType(info.TypeOf(sel.X), wantCachePkgPath) {
						putCalls = append(putCalls, x)
					}
					if selPkg, ok := sel.X.(*ast.Ident); ok && selPkg.Name == "os" {
						switch name {
						case "WriteFile", "Create", "CreateTemp", "OpenFile", "Rename":
							fnWritesFS = true
						}
					}
				}
				switch fnName := callFuncName(x); fnName {
				case "ValidateLinuxBinary", "ExtractArtifact":
					if prev, exists := firstValidatorPos[fnName]; !exists || x.Pos() < prev {
						firstValidatorPos[fnName] = x.Pos()
					}
				case "writeCacheTemp", "replaceCacheFile":
					fnWritesFS = true
				}
				if isKernelCacheType(info.TypeOf(x), wantCachePkgPath) {
					fnUsesCache = true
				}
			case *ast.Ident:
				if isKernelCacheType(info.TypeOf(x), wantCachePkgPath) {
					fnUsesCache = true
				}
			case *ast.SelectorExpr:
				if isKernelCacheType(info.TypeOf(x), wantCachePkgPath) {
					fnUsesCache = true
				}
			case *ast.CompositeLit:
				if isKernelCacheType(info.TypeOf(x), wantCachePkgPath) {
					fnUsesCache = true
				}
			}
			return true
		})

		if len(putCalls) > 0 {
			wantValidator, ok := allowedKernelCachePutCallers[rel]
			if !ok {
				for _, call := range putCalls {
					pos := fset.Position(call.Pos())
					violations = append(violations, pos.String()+": unauthorized kernels.Cache.Put call outside allowlist")
				}
			} else {
				vPos, hasValidator := firstValidatorPos[wantValidator]
				for _, call := range putCalls {
					if !hasValidator || vPos >= call.Pos() {
						pos := fset.Position(call.Pos())
						violations = append(violations, pos.String()+": allowed Cache.Put caller must invoke "+wantValidator+" earlier in the same function before writing cache")
					}
				}
			}
		}
		if !allowedKernelCacheWriteFiles[rel] && fnUsesCache && fnWritesFS {
			if _, isPutCaller := allowedKernelCachePutCallers[rel]; !isPutCaller {
				pos := fset.Position(body.Pos())
				violations = append(violations, pos.String()+": writes filesystem in kernel cache path outside Cache.Put")
			}
		}
	}

	ast.Inspect(file, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.FuncDecl:
			checkBody(node.Body)
		case *ast.FuncLit:
			checkBody(node.Body)
		}
		return true
	})
	return violations
}

func loadGoListPackage(fset *token.FileSet, dir string) (pkgPath string, goFiles []string, imp types.Importer, err error) {
	cmd := exec.Command("go", "list", "-export", "-deps", "-json", ".")
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", nil, nil, fmt.Errorf("go list -export -deps -json in %s: %w: %s", dir, err, strings.TrimSpace(stderr.String()))
	}
	exports := map[string]string{}
	dec := json.NewDecoder(bytes.NewReader(out))
	var last struct {
		ImportPath string
		GoFiles    []string
	}
	for {
		var pkg struct {
			ImportPath string
			Export     string
			GoFiles    []string
		}
		if decErr := dec.Decode(&pkg); decErr != nil {
			if errors.Is(decErr, io.EOF) {
				break
			}
			return "", nil, nil, fmt.Errorf("decode go list output in %s: %w", dir, decErr)
		}
		if pkg.ImportPath != "" && pkg.Export != "" {
			exports[pkg.ImportPath] = pkg.Export
		}
		if pkg.ImportPath != "" {
			last.ImportPath = pkg.ImportPath
			last.GoFiles = pkg.GoFiles
		}
	}
	if last.ImportPath == "" {
		return "", nil, nil, fmt.Errorf("go list returned no package for %s", dir)
	}
	imp = importer.ForCompiler(fset, "gc", func(path string) (io.ReadCloser, error) {
		exp, ok := exports[path]
		if !ok {
			return nil, fmt.Errorf("no export file found for package %s", path)
		}
		return os.Open(exp)
	})
	return last.ImportPath, last.GoFiles, imp, nil
}

func typeCheckFiles(fset *token.FileSet, pkgPath string, files []*ast.File, imp types.Importer) (*types.Info, error) {
	info := &types.Info{
		Types:      map[ast.Expr]types.TypeAndValue{},
		Defs:       map[*ast.Ident]types.Object{},
		Uses:       map[*ast.Ident]types.Object{},
		Selections: map[*ast.SelectorExpr]*types.Selection{},
	}
	var firstErr error
	cfg := types.Config{
		Importer: imp,
		Error: func(e error) {
			if firstErr == nil {
				firstErr = e
			}
		},
		DisableUnusedImportCheck: true,
	}
	if _, err := cfg.Check(pkgPath, fset, files, info); err != nil {
		if firstErr != nil {
			return nil, firstErr
		}
		return nil, err
	}
	return info, nil
}

func TestKernelCacheWriteEntrypointGuard(t *testing.T) {
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	candidateDirs := map[string]bool{}
	var scanned int
	for _, root := range []string{"internal", "apps"} {
		absRoot := filepath.Join(repoRoot, root)
		if _, err := os.Stat(absRoot); err != nil {
			continue
		}
		err = filepath.WalkDir(absRoot, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				if d.Name() == "node_modules" || d.Name() == "static" || d.Name() == "ent" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
				return nil
			}
			src, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			scanned++
			if bytes.Contains(src, []byte(".Put(")) || bytes.Contains(src, []byte("kernelCache")) || bytes.Contains(src, []byte("Cache")) {
				candidateDirs[filepath.Dir(path)] = true
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if scanned == 0 {
		t.Fatal("no production Go files scanned")
	}

	var dirs []string
	for dir := range candidateDirs {
		dirs = append(dirs, dir)
	}
	sort.Strings(dirs)

	var violations []string
	for _, dir := range dirs {
		fset := token.NewFileSet()
		pkgPath, goFiles, imp, err := loadGoListPackage(fset, dir)
		if err != nil {
			t.Fatalf("load package %s: %v", dir, err)
		}
		var files []*ast.File
		var rels []string
		for _, base := range goFiles {
			if strings.HasSuffix(base, "_test.go") {
				continue
			}
			full := filepath.Join(dir, base)
			rel, err := filepath.Rel(repoRoot, full)
			if err != nil {
				t.Fatal(err)
			}
			file, err := parser.ParseFile(fset, full, nil, 0)
			if err != nil {
				t.Fatalf("parse %s: %v", full, err)
			}
			files = append(files, file)
			rels = append(rels, filepath.ToSlash(rel))
		}
		info, err := typeCheckFiles(fset, pkgPath, files, imp)
		if err != nil {
			t.Fatalf("type-check %s: %v", dir, err)
		}
		for i, file := range files {
			violations = append(violations, inspectKernelCacheWriteFileWithTypes(fset, rels[i], file, info, kernelCachePkgPath)...)
		}
	}
	if len(violations) > 0 {
		sort.Strings(violations)
		t.Fatalf("kernel cache write entrypoint guard violations:\n%s", strings.Join(violations, "\n"))
	}
}

func TestKernelCacheWriteEntrypointGuardSelfTest(t *testing.T) {
	const stub = `package center
import "os"
type Cache struct{ Dir string }
func (Cache) Put(string, string, string, []byte) (string, error) { return "", nil }
func ValidateLinuxBinary([]byte, string) error { return nil }
type Server struct{}
func (s *Server) kernelCache() Cache { return Cache{} }
func _keepOS() { _ = os.WriteFile }
`
	run := func(t *testing.T, rel, src string) []string {
		t.Helper()
		fset := token.NewFileSet()
		_, _, imp, err := loadGoListPackage(fset, ".")
		if err != nil {
			t.Fatalf("load stdlib importer: %v", err)
		}
		fStub, err := parser.ParseFile(fset, "stub.go", stub, 0)
		if err != nil {
			t.Fatal(err)
		}
		fSrc, err := parser.ParseFile(fset, rel, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		info, err := typeCheckFiles(fset, "selftest/center", []*ast.File{fStub, fSrc}, imp)
		if err != nil {
			t.Fatalf("type-check selftest %s: %v", rel, err)
		}
		return inspectKernelCacheWriteFileWithTypes(fset, rel, fSrc, info, "selftest/center")
	}

	t.Run("rejects_unauthorized_put_caller", func(t *testing.T) {
		got := run(t, "internal/center/other.go", `package center
func bad(s *Server) { _, _ = s.kernelCache().Put("xray", "1.0.0", "amd64", nil) }`)
		if len(got) == 0 {
			t.Fatal("expected guard to reject unauthorized Cache.Put caller")
		}
	})
	t.Run("rejects_allowed_caller_without_elf_validation", func(t *testing.T) {
		got := run(t, "internal/center/kernel_import.go", `package center
func bad(dir string, data []byte) { _, _ = Cache{Dir: dir}.Put("xray", "1.0.0", "amd64", data) }`)
		if len(got) == 0 {
			t.Fatal("expected guard to reject allowed caller missing ValidateLinuxBinary")
		}
	})
	t.Run("rejects_direct_fs_write_with_cache_dir", func(t *testing.T) {
		got := run(t, "internal/center/sneaky_kernel_writer.go", `package center
import "os"
func bad() { c := Cache{Dir: "x"}; _ = c; _ = os.WriteFile("x", nil, 0o755) }`)
		if len(got) == 0 {
			t.Fatal("expected guard to reject direct filesystem write referencing Cache")
		}
	})
	t.Run("allows_validated_import_caller", func(t *testing.T) {
		got := run(t, "internal/center/kernel_import.go", `package center
func ok(dir string, data []byte) { _ = ValidateLinuxBinary(data, "amd64"); _, _ = Cache{Dir: dir}.Put("xray", "1.0.0", "amd64", data) }`)
		if len(got) != 0 {
			t.Fatalf("unexpected violation: %v", got)
		}
	})
	t.Run("rejects_cross_function_validator_and_put", func(t *testing.T) {
		got := run(t, "internal/center/kernel_import.go", `package center
func validate(data []byte) { _ = ValidateLinuxBinary(data, "amd64") }
func put(dir string, data []byte) { _, _ = Cache{Dir: dir}.Put("xray", "1.0.0", "amd64", data) }`)
		if len(got) == 0 {
			t.Fatal("expected guard to reject cross-function validation separated from Cache.Put")
		}
	})
	t.Run("rejects_put_before_validator", func(t *testing.T) {
		got := run(t, "internal/center/kernel_import.go", `package center
func bad(dir string, data []byte) { _, _ = Cache{Dir: dir}.Put("xray", "1.0.0", "amd64", data); _ = ValidateLinuxBinary(data, "amd64") }`)
		if len(got) == 0 {
			t.Fatal("expected guard to reject Cache.Put before ValidateLinuxBinary")
		}
	})
	t.Run("rejects_nested_closure_put_without_own_validator", func(t *testing.T) {
		got := run(t, "internal/center/kernel_import.go", `package center
func bad(dir string, data []byte) {
	_ = ValidateLinuxBinary(data, "amd64")
	fn := func() { _, _ = Cache{Dir: dir}.Put("xray", "1.0.0", "amd64", data) }
	fn()
}`)
		if len(got) == 0 {
			t.Fatal("expected guard to reject nested closure calling Cache.Put without its own validator")
		}
	})
	t.Run("allows_non_cache_var_named_c_put", func(t *testing.T) {
		got := run(t, "internal/center/other.go", `package center
type otherClient struct{}
func (otherClient) Put(a, b, c string, d []byte) {}
func ok() { var c otherClient; c.Put("x", "1", "amd64", nil) }`)
		if len(got) != 0 {
			t.Fatalf("unexpected violation for non-Cache var named c: %v", got)
		}
	})
	t.Run("rejects_arbitrary_named_cache_var_put", func(t *testing.T) {
		got := run(t, "internal/center/other.go", `package center
func bad(box Cache) { _, _ = box.Put("xray", "1.0.0", "amd64", nil) }`)
		if len(got) == 0 {
			t.Fatal("expected guard to reject Cache.Put on arbitrarily named Cache variable")
		}
	})
}
