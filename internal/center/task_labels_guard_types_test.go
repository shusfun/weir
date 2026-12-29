package center

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/constant"
	"go/importer"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func findParentGoMod(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	for {
		cand := filepath.Join(abs, "go.mod")
		if _, err := os.Stat(cand); err == nil {
			return cand, nil
		}
		parent := filepath.Dir(abs)
		if parent == abs {
			return "", os.ErrNotExist
		}
		abs = parent
	}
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

func isNamedTypeName(t types.Type, name string) bool {
	if ptr, ok := t.(*types.Pointer); ok {
		t = ptr.Elem()
	}
	named, ok := t.(*types.Named)
	return ok && named.Obj() != nil && named.Obj().Name() == name
}

// inspectTaskLogNoteCallsWithImporter 类型感知地扫描给定包内全部 (*taskLog).note 调用。
// 仅允许维护步骤转发器 maintenanceSteps.note 与 dshLogger.note 自身透传形参，
// 并转而检查它们的所有调用点；dshHost.log 不进 notices()，故只要求字面量/常量键而不要求登记 taskLabels。
// 豁免按接收者与所属类型判断（dshHost 的 log 字段，而非任何叫 log 的 taskLog 字段）。
func inspectTaskLogNoteCallsWithImporter(fset *token.FileSet, pkgPath string, files []*ast.File, names []string, labels, periodicLabels map[string]string, imp types.Importer) (missing, nonLiteral []string, err error) {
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
	if _, checkErr := cfg.Check(pkgPath, fset, files, info); checkErr != nil {
		if firstErr != nil {
			return nil, nil, firstErr
		}
		return nil, nil, checkErr
	}

	// 识别指向 (*taskLog).note、maintenanceSteps.note、dshLogger.note 的局部变量/闭包别名。
	type noteTarget struct {
		kind      string // "tasks" | "dsh" | "steps"
		keyArgIdx int
	}
	aliasTargets := map[types.Object]noteTarget{}
	localClosureTargets := map[types.Object]noteTarget{}
	localClosureDecls := map[*ast.FuncLit]bool{}

	isTaskLogNoteMethod := func(sel *ast.SelectorExpr) (noteTarget, bool) {
		if sel.Sel.Name != "note" {
			return noteTarget{}, false
		}
		selection := info.Selections[sel]
		if selection == nil {
			return noteTarget{}, false
		}
		recv := selection.Recv()
		if ptr, ok := recv.(*types.Pointer); ok {
			recv = ptr.Elem()
		}
		named, ok := recv.(*types.Named)
		if !ok {
			return noteTarget{}, false
		}
		idx := 0
		if selection.Kind() == types.MethodExpr {
			idx = 1
		}
		switch named.Obj().Name() {
		case "taskLog":
			if xSel, ok := sel.X.(*ast.SelectorExpr); ok {
				if fieldSel := info.Selections[xSel]; fieldSel != nil && fieldSel.Kind() == types.FieldVal && isNamedTypeName(fieldSel.Recv(), "dshHost") && xSel.Sel.Name == "log" {
					return noteTarget{kind: "dsh", keyArgIdx: idx}, true
				}
			}
			return noteTarget{kind: "tasks", keyArgIdx: idx}, true
		case "maintenanceSteps":
			return noteTarget{kind: "steps", keyArgIdx: idx}, true
		case "dshLogger":
			return noteTarget{kind: "dsh", keyArgIdx: idx}, true
		}
		return noteTarget{}, false
	}

	// Pass 1: 收集方法值别名（fn := s.tasks.note / note := steps.note）与局部转发闭包。
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			assign, ok := n.(*ast.AssignStmt)
			if !ok {
				return true
			}
			for i := 0; i < len(assign.Lhs) && i < len(assign.Rhs); i++ {
				lhs, ok := assign.Lhs[i].(*ast.Ident)
				if !ok {
					continue
				}
				obj := info.ObjectOf(lhs)
				if obj == nil {
					continue
				}
				switch rhs := assign.Rhs[i].(type) {
				case *ast.SelectorExpr:
					if tgt, ok := isTaskLogNoteMethod(rhs); ok {
						aliasTargets[obj] = tgt
					}
				case *ast.FuncLit:
					paramObjs := map[types.Object]int{}
					paramIdx := 0
					for _, field := range rhs.Type.Params.List {
						if len(field.Names) == 0 {
							paramIdx++
							continue
						}
						for _, pname := range field.Names {
							if obj := info.ObjectOf(pname); obj != nil {
								paramObjs[obj] = paramIdx
							}
							paramIdx++
						}
					}
					if len(paramObjs) == 0 {
						continue
					}
					ast.Inspect(rhs.Body, func(inner ast.Node) bool {
						call, ok := inner.(*ast.CallExpr)
						if !ok || len(call.Args) == 0 {
							return true
						}
						sel, ok := call.Fun.(*ast.SelectorExpr)
						if !ok {
							return true
						}
						tgt, ok := isTaskLogNoteMethod(sel)
						if !ok || tgt.keyArgIdx >= len(call.Args) {
							return true
						}
						if argID, ok := call.Args[tgt.keyArgIdx].(*ast.Ident); ok {
							if pIdx, matched := paramObjs[info.ObjectOf(argID)]; matched {
								localClosureTargets[obj] = noteTarget{kind: tgt.kind, keyArgIdx: pIdx}
								localClosureDecls[rhs] = true
								return false
							}
						}
						return true
					})
				}
			}
			return true
		})
	}

	checkKey := func(call *ast.CallExpr, tgt noteTarget) {
		if tgt.keyArgIdx >= len(call.Args) {
			return
		}
		arg := call.Args[tgt.keyArgIdx]
		pos := fset.Position(call.Pos())
		if tv, ok := info.Types[arg]; ok && tv.Value != nil && tv.Value.Kind() == constant.String {
			key := constant.StringVal(tv.Value)
			if tgt.kind == "dsh" {
				return
			}
			if label, exists := labels[key]; exists && strings.TrimSpace(label) != "" {
				return
			}
			if label, exists := periodicLabels[key]; exists && strings.TrimSpace(label) != "" {
				return
			}
			missing = append(missing, pos.String()+": "+key)
			return
		}
		nonLiteral = append(nonLiteral, pos.String()+": non-literal/non-const task key")
	}

	// Pass 2: 检查所有调用点。
	for i, f := range files {
		fname := names[i]
		ast.Inspect(f, func(n ast.Node) bool {
			if decl, ok := n.(*ast.FuncDecl); ok && decl.Recv != nil && decl.Name.Name == "note" {
				// 跳过 forwarding 封装函数体本身，它们的调用点会被独立检查。
				if len(decl.Recv.List) == 1 {
					rt := decl.Recv.List[0].Type
					if star, ok := rt.(*ast.StarExpr); ok {
						rt = star.X
					}
					if id, ok := rt.(*ast.Ident); ok && (id.Name == "maintenanceSteps" || id.Name == "dshLogger") {
						return false
					}
				}
			}
			if fl, ok := n.(*ast.FuncLit); ok && localClosureDecls[fl] {
				return false
			}
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			switch fun := call.Fun.(type) {
			case *ast.SelectorExpr:
				if tgt, ok := isTaskLogNoteMethod(fun); ok {
					_ = fname
					checkKey(call, tgt)
				}
			case *ast.Ident:
				if obj := info.ObjectOf(fun); obj != nil {
					if tgt, ok := aliasTargets[obj]; ok {
						checkKey(call, tgt)
					} else if tgt, ok := localClosureTargets[obj]; ok {
						checkKey(call, tgt)
					}
				}
			}
			return true
		})
	}
	return missing, nonLiteral, nil
}
