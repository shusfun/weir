package center

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/constant"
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

// TestTaskLabelsCoverAllNotes 递归保证 internal/center 及其子包（跳过 ent 等生成目录）中
// 所有对 (*taskLog).note 的调用（含变量别名、字段链、方法值、方法表达式以及 forwarding 封装
// maintenanceSteps.note / dshLogger.note / 局部闭包）都使用常量或字符串字面量键，且进入
// Server.tasks 的键已在 taskLabels 中登记非空中文标签。
func TestTaskLabelsCoverAllNotes(t *testing.T) {
	missing, nonLiteral, err := scanTaskLabelsInDir(".", taskLabels, periodicAlertLabels)
	if err != nil {
		t.Fatal(err)
	}
	if len(nonLiteral) > 0 {
		sort.Strings(nonLiteral)
		t.Fatalf("(*taskLog).note calls with non-literal/non-const key:\n%s", strings.Join(nonLiteral, "\n"))
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		t.Fatalf("(*taskLog).note keys missing from taskLabels:\n%s", strings.Join(missing, "\n"))
	}
}

func scanTaskLabelsInDir(root string, labels, periodicLabels map[string]string) (missing, nonLiteral []string, err error) {
	dirSet := map[string]bool{}
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			switch d.Name() {
			case "ent", "node_modules", "static":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}
		dirSet[filepath.Dir(path)] = true
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	if len(dirSet) == 0 {
		return nil, nil, fmt.Errorf("no production go files found under %s", root)
	}

	var dirs []string
	for dir := range dirSet {
		dirs = append(dirs, dir)
	}
	sort.Strings(dirs)

	for _, dir := range dirs {
		fset := token.NewFileSet()
		pkgPath, goFiles, imp, goListErr := loadGoListPackage(fset, dir)
		if goListErr != nil {
			// Fallback only when scanning a standalone synthetic directory without go.mod (e.g. unit self-tests).
			if _, statErr := os.Stat(filepath.Join(dir, "go.mod")); statErr == nil {
				return nil, nil, goListErr
			}
			if _, modErr := findParentGoMod(dir); modErr == nil {
				return nil, nil, goListErr
			}
			matches, globErr := filepath.Glob(filepath.Join(dir, "*.go"))
			if globErr != nil {
				return nil, nil, globErr
			}
			sort.Strings(matches)
			for _, m := range matches {
				if !strings.HasSuffix(m, "_test.go") {
					goFiles = append(goFiles, filepath.Base(m))
				}
			}
			pkgPath = filepath.Base(dir)
			imp = importer.Default()
		}
		if len(goFiles) == 0 {
			continue
		}
		var parsed []*ast.File
		var names []string
		for _, base := range goFiles {
			if strings.HasSuffix(base, "_test.go") {
				continue
			}
			full := filepath.Join(dir, base)
			file, parseErr := parser.ParseFile(fset, full, nil, 0)
			if parseErr != nil {
				return nil, nil, fmt.Errorf("parse %s: %w", full, parseErr)
			}
			parsed = append(parsed, file)
			names = append(names, full)
		}
		if len(parsed) == 0 {
			continue
		}
		m, nl, checkErr := inspectTaskLogNoteCallsWithImporter(fset, pkgPath, parsed, names, labels, periodicLabels, imp)
		if checkErr != nil {
			return nil, nil, fmt.Errorf("type-check %s: %w", dir, checkErr)
		}
		missing = append(missing, m...)
		nonLiteral = append(nonLiteral, nl...)
	}
	return missing, nonLiteral, nil
}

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

func TestTaskLabelsGuardSelfTest(t *testing.T) {
	stub := `package center
type taskLog struct{}
func (t *taskLog) note(task string, err error) {}
type maintenanceSteps struct{ report *taskLog }
func (s *maintenanceSteps) note(name string, err error) { s.report.note(name, err) }
type dshHost struct{ log taskLog }
type otherHost struct{ log taskLog }
type Server struct{ tasks taskLog; dsh dshHost }
type dshLogger struct{ s *Server }
func (l dshLogger) note(task string, err error) { l.s.dsh.log.note(task, err) }
func (s *Server) dshLogNote() dshLogger { return dshLogger{s} }
`
	labels := map[string]string{"known-task": "已知任务"}
	cases := []struct {
		name        string
		src         string
		wantMissing int
		wantNonLit  int
	}{
		{
			name: "valid_literal_and_const",
			src: `package center
const knownConst = "known-task"
func ok(s *Server, err error) {
	s.tasks.note("known-task", err)
	s.tasks.note(knownConst, err)
	r := &s.tasks
	r.note("known-task", err)
	fn := s.tasks.note
	fn(knownConst, err)
	(*taskLog).note(&s.tasks, "known-task", err)
	steps := maintenanceSteps{report: &s.tasks}
	steps.note("known-task", err)
	s.dshLogNote().note("dsh-literal", err)
	note := func(name string, err error) { s.tasks.note(name, err) }
	note("known-task", err)
}`,
			wantMissing: 0,
			wantNonLit:  0,
		},
		{
			name: "missing_label_via_alias_and_const",
			src: `package center
const missingConst = "unregistered"
func bad(s *Server, err error) {
	tl := &s.tasks
	tl.note(missingConst, err)
	(*taskLog).note(&s.tasks, "unregistered-2", err)
	fn := s.tasks.note
	fn("unregistered-3", err)
}`,
			wantMissing: 3,
			wantNonLit:  0,
		},
		{
			name: "non_literal_direct_and_wrappers",
			src: `package center
func bad(s *Server, k string, err error) {
	s.tasks.note("prefix-"+k, err)
	tl := &s.tasks
	tl.note(k, err)
	fn := s.tasks.note
	fn(k, err)
	(*taskLog).note(&s.tasks, k, err)
	steps := maintenanceSteps{report: &s.tasks}
	steps.note(k, err)
	s.dshLogNote().note(k, err)
	note := func(name string, err error) { s.tasks.note(name, err) }
	note(k, err)
}`,
			wantMissing: 0,
			wantNonLit:  7,
		},
		{
			name: "other_struct_log_field_not_exempted",
			src: `package center
func bad(o *otherHost, err error) {
	o.log.note("unregistered-other-log", err)
}`,
			wantMissing: 1,
			wantNonLit:  0,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fset := token.NewFileSet()
			fStub, err := parser.ParseFile(fset, "stub.go", stub, 0)
			if err != nil {
				t.Fatal(err)
			}
			fSrc, err := parser.ParseFile(fset, "sample.go", tc.src, 0)
			if err != nil {
				t.Fatal(err)
			}
			missing, nonLit, err := inspectTaskLogNoteCallsWithImporter(fset, "center", []*ast.File{fStub, fSrc}, []string{"stub.go", "sample.go"}, labels, nil, importer.Default())
			if err != nil {
				t.Fatalf("unexpected type-check error: %v", err)
			}
			if len(missing) != tc.wantMissing || len(nonLit) != tc.wantNonLit {
				t.Fatalf("missing=%v (want %d), nonLit=%v (want %d)", missing, tc.wantMissing, nonLit, tc.wantNonLit)
			}
		})
	}

	t.Run("subpackage_walk_detects_missing_label", func(t *testing.T) {
		dir := t.TempDir()
		files := map[string]string{
			"sub/stub.go": `package sub
type taskLog struct{}
func (t *taskLog) note(task string, err error) {}
type Server struct{ tasks taskLog }
`,
			"sub/bad.go": `package sub
func bad(s *Server, err error) { s.tasks.note("sub-missing", err) }
`,
			"ent/ignored.go": `package ent
type taskLog struct{}
func (t *taskLog) note(task string, err error) {}
func ignored(tl *taskLog, err error) { tl.note("ent-ignored", err) }
`,
		}
		for rel, body := range files {
			full := filepath.Join(dir, filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
		}
		missing, nonLit, err := scanTaskLabelsInDir(dir, labels, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(nonLit) != 0 || len(missing) != 1 || !strings.Contains(missing[0], "sub-missing") {
			t.Fatalf("subpackage scan got missing=%v nonLit=%v, want [sub-missing]", missing, nonLit)
		}
	})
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
