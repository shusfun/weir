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

// TestSlogErrRedactGuard 防止 internal/center/*.go 非测试文件在 slog 调用里把原始 error 直接作为 "err" 键值输出。
func TestSlogErrRedactGuard(t *testing.T) {
	entries, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatalf("glob *.go: %v", err)
	}
	fset := token.NewFileSet()
	var violations []string
	for _, name := range entries {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		violations = append(violations, findSlogErrRedactViolations(fset, file)...)
	}
	if len(violations) > 0 {
		t.Fatalf("unredacted error passed to slog \"err\":\n%s", strings.Join(violations, "\n"))
	}
}

func cloneSanitized(src map[string]bool) map[string]bool {
	dst := make(map[string]bool, len(src))
	for k, v := range src {
		if v {
			dst[k] = true
		}
	}
	return dst
}

func findSlogErrRedactViolations(fset *token.FileSet, file *ast.File) []string {
	var violations []string
	var checkExpr func(expr ast.Expr, sanitized map[string]bool)
	var checkBlock func(stmts []ast.Stmt, sanitized map[string]bool)
	var checkStmt func(stmt ast.Stmt, sanitized map[string]bool)

	checkExpr = func(expr ast.Expr, sanitized map[string]bool) {
		if expr == nil {
			return
		}
		ast.Inspect(expr, func(n ast.Node) bool {
			if n == nil {
				return false
			}
			if lit, ok := n.(*ast.FuncLit); ok {
				if lit.Body != nil {
					checkBlock(lit.Body.List, map[string]bool{})
				}
				return false
			}
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			pkgIdent, ok := sel.X.(*ast.Ident)
			if !ok || pkgIdent.Name != "slog" {
				return true
			}
			attrStart := -1
			switch sel.Sel.Name {
			case "Debug", "Info", "Warn", "Error":
				attrStart = 1
			case "DebugContext", "InfoContext", "WarnContext", "ErrorContext":
				attrStart = 2
			default:
				return true
			}
			for i := attrStart; i+1 < len(call.Args); i += 2 {
				keyLit, ok := call.Args[i].(*ast.BasicLit)
				if !ok || keyLit.Kind != token.STRING {
					continue
				}
				key, err := strconv.Unquote(keyLit.Value)
				if err != nil || key != "err" {
					continue
				}
				val := call.Args[i+1]
				if ident, isIdent := val.(*ast.Ident); isIdent {
					if sanitized[ident.Name] {
						continue
					}
					pos := fset.Position(val.Pos())
					violations = append(violations, pos.String()+": raw error ident "+ident.Name+" passed to slog \"err\"")
					continue
				}
				if errCall, isCall := val.(*ast.CallExpr); isCall {
					if errSel, isSel := errCall.Fun.(*ast.SelectorExpr); isSel && errSel.Sel.Name == "Error" && len(errCall.Args) == 0 {
						pos := fset.Position(val.Pos())
						violations = append(violations, pos.String()+": raw .Error() passed to slog \"err\"")
					}
				}
			}
			return true
		})
	}

	clearIdent := func(expr ast.Expr, sanitized map[string]bool) {
		if id, ok := expr.(*ast.Ident); ok && id.Name != "_" {
			delete(sanitized, id.Name)
		}
	}

	checkStmt = func(stmt ast.Stmt, sanitized map[string]bool) {
		if stmt == nil {
			return
		}
		switch s := stmt.(type) {
		case *ast.BlockStmt:
			checkBlock(s.List, cloneSanitized(sanitized))
		case *ast.ExprStmt:
			checkExpr(s.X, sanitized)
		case *ast.ReturnStmt:
			for _, res := range s.Results {
				checkExpr(res, sanitized)
			}
		case *ast.DeferStmt:
			checkExpr(s.Call, sanitized)
		case *ast.GoStmt:
			checkExpr(s.Call, sanitized)
		case *ast.SendStmt:
			checkExpr(s.Chan, sanitized)
			checkExpr(s.Value, sanitized)
		case *ast.AssignStmt:
			for _, rhs := range s.Rhs {
				checkExpr(rhs, sanitized)
			}
			for _, lhs := range s.Lhs {
				if _, isIdent := lhs.(*ast.Ident); !isIdent {
					checkExpr(lhs, sanitized)
				}
			}
			if len(s.Lhs) == len(s.Rhs) {
				for i, lhs := range s.Lhs {
					id, ok := lhs.(*ast.Ident)
					if !ok || id.Name == "_" {
						continue
					}
					if s.Tok != token.DEFINE && s.Tok != token.ASSIGN {
						delete(sanitized, id.Name)
						continue
					}
					if isSanitizedErrExpr(s.Rhs[i]) {
						sanitized[id.Name] = true
					} else {
						delete(sanitized, id.Name)
					}
				}
			} else {
				for _, lhs := range s.Lhs {
					clearIdent(lhs, sanitized)
				}
			}
		case *ast.DeclStmt:
			gd, ok := s.Decl.(*ast.GenDecl)
			if !ok {
				return
			}
			for _, spec := range gd.Specs {
				vs, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				for _, val := range vs.Values {
					checkExpr(val, sanitized)
				}
				for i, name := range vs.Names {
					if name.Name == "_" {
						continue
					}
					if len(vs.Values) == len(vs.Names) && isSanitizedErrExpr(vs.Values[i]) {
						sanitized[name.Name] = true
					} else {
						delete(sanitized, name.Name)
					}
				}
			}
		case *ast.IfStmt:
			ifScope := cloneSanitized(sanitized)
			if s.Init != nil {
				checkStmt(s.Init, ifScope)
			}
			checkExpr(s.Cond, ifScope)
			if s.Body != nil {
				checkBlock(s.Body.List, cloneSanitized(ifScope))
			}
			if s.Else != nil {
				checkStmt(s.Else, cloneSanitized(ifScope))
			}
		case *ast.ForStmt:
			loopScope := cloneSanitized(sanitized)
			if s.Init != nil {
				checkStmt(s.Init, loopScope)
			}
			checkExpr(s.Cond, loopScope)
			if s.Body != nil {
				checkBlock(s.Body.List, cloneSanitized(loopScope))
			}
			if s.Post != nil {
				checkStmt(s.Post, loopScope)
			}
		case *ast.RangeStmt:
			loopScope := cloneSanitized(sanitized)
			checkExpr(s.X, loopScope)
			clearIdent(s.Key, loopScope)
			clearIdent(s.Value, loopScope)
			if s.Body != nil {
				checkBlock(s.Body.List, cloneSanitized(loopScope))
			}
		case *ast.SwitchStmt:
			swScope := cloneSanitized(sanitized)
			if s.Init != nil {
				checkStmt(s.Init, swScope)
			}
			checkExpr(s.Tag, swScope)
			if s.Body != nil {
				for _, st := range s.Body.List {
					if cc, ok := st.(*ast.CaseClause); ok {
						for _, expr := range cc.List {
							checkExpr(expr, swScope)
						}
						checkBlock(cc.Body, cloneSanitized(swScope))
					}
				}
			}
		case *ast.TypeSwitchStmt:
			swScope := cloneSanitized(sanitized)
			if s.Init != nil {
				checkStmt(s.Init, swScope)
			}
			if s.Assign != nil {
				checkStmt(s.Assign, swScope)
			}
			if s.Body != nil {
				for _, st := range s.Body.List {
					if cc, ok := st.(*ast.CaseClause); ok {
						checkBlock(cc.Body, cloneSanitized(swScope))
					}
				}
			}
		case *ast.SelectStmt:
			if s.Body != nil {
				for _, st := range s.Body.List {
					if cc, ok := st.(*ast.CommClause); ok {
						commScope := cloneSanitized(sanitized)
						if cc.Comm != nil {
							checkStmt(cc.Comm, commScope)
						}
						checkBlock(cc.Body, commScope)
					}
				}
			}
		case *ast.LabeledStmt:
			checkStmt(s.Stmt, sanitized)
		case *ast.IncDecStmt:
			checkExpr(s.X, sanitized)
			clearIdent(s.X, sanitized)
		}
	}

	checkBlock = func(stmts []ast.Stmt, sanitized map[string]bool) {
		for _, stmt := range stmts {
			checkStmt(stmt, sanitized)
		}
	}

	ast.Inspect(file, func(n ast.Node) bool {
		fn, ok := n.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			return true
		}
		checkBlock(fn.Body.List, map[string]bool{})
		return false
	})
	return violations
}

func TestSlogErrRedactGuardSelfTest(t *testing.T) {
	cases := []struct {
		name     string
		src      string
		wantHits int
	}{
		{
			name: "sanitize_before_log_allowed",
			src: `package p
import "log/slog"
func sanitizeReasonError(err error) string { return "" }
func f(err error) {
	reason := sanitizeReasonError(err)
	slog.Warn("failed", "err", reason)
}`,
			wantHits: 0,
		},
		{
			name: "log_before_sanitize_rejected",
			src: `package p
import "log/slog"
func sanitizeReasonError(err error) string { return "" }
func f(err error) {
	slog.Warn("failed", "err", err)
	err = sanitizeReasonError(err)
	_ = err
}`,
			wantHits: 1,
		},
		{
			name: "reassign_raw_err_after_sanitize_rejected",
			src: `package p
import "log/slog"
func sanitizeReasonError(err error) string { return "" }
func f(err, raw error) {
	err = sanitizeReasonError(err)
	err = raw
	slog.Warn("failed", "err", err)
}`,
			wantHits: 1,
		},
		{
			name: "sanitize_in_if_branch_does_not_leak",
			src: `package p
import "log/slog"
func sanitizeReasonError(err error) string { return "" }
func f(cond bool, err error) {
	if cond {
		err = sanitizeReasonError(err)
		_ = err
	}
	slog.Warn("failed", "err", err)
}`,
			wantHits: 1,
		},
	}
	fset := token.NewFileSet()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, err := parser.ParseFile(fset, tc.name+".go", tc.src, 0)
			if err != nil {
				t.Fatalf("parse %s: %v", tc.name, err)
			}
			hits := findSlogErrRedactViolations(fset, f)
			if len(hits) != tc.wantHits {
				t.Fatalf("got %d hits (%v), want %d", len(hits), hits, tc.wantHits)
			}
		})
	}
}

func isSanitizedErrExpr(expr ast.Expr) bool {
	call, ok := expr.(*ast.CallExpr)
	if !ok {
		return false
	}
	fnID, ok := call.Fun.(*ast.Ident)
	if !ok {
		return false
	}
	if fnID.Name == "sanitizeReasonError" {
		return true
	}
	if fnID.Name == "mask" && len(call.Args) == 1 {
		return isSanitizedErrExpr(call.Args[0])
	}
	return false
}
