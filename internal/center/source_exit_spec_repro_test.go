package center

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"
)

func TestSourceExitSpecNoSwallowedJSONErrors(t *testing.T) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "source_exit_spec.go", nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatalf("parse source_exit_spec.go: %v", err)
	}
	ast.Inspect(file, func(n ast.Node) bool {
		assign, ok := n.(*ast.AssignStmt)
		if !ok {
			return true
		}
		for _, rhs := range assign.Rhs {
			call, ok := rhs.(*ast.CallExpr)
			if !ok {
				continue
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				continue
			}
			pkg, ok := sel.X.(*ast.Ident)
			if !ok || pkg.Name != "json" || (sel.Sel.Name != "Marshal" && sel.Sel.Name != "Unmarshal") {
				continue
			}
			if len(assign.Lhs) == 0 {
				continue
			}
			errLHS := assign.Lhs[len(assign.Lhs)-1]
			if ident, ok := errLHS.(*ast.Ident); ok && ident.Name == "_" {
				t.Errorf("%s: json.%s error discarded with _", fset.Position(call.Pos()), sel.Sel.Name)
			}
		}
		return true
	})
}

func TestSourceExitSpecCodecErrors(t *testing.T) {
	if sp, err := specOf(nil); err != nil || sp.SourceID != 0 || sp.legacyProfile {
		t.Fatalf("specOf(nil) = (%+v, %v), want zero nil", sp, err)
	}
	if _, err := specOf(map[string]any{"bad": make(chan int)}); err == nil {
		t.Fatal("specOf unmarshalable map should fail")
	}
	if _, err := specOf(map[string]any{"source_id": "not-an-int"}); err == nil {
		t.Fatal("specOf wrong source_id type should fail")
	}
	if _, err := specOf(map[string]any{"profile_id": "not-an-int"}); err == nil {
		t.Fatal("specOf wrong legacy profile_id type should fail")
	}
	sp, err := specOf(map[string]any{"profile_id": 7, "mode": "node", "match": "HK-01"})
	if err != nil || !sp.legacyProfile || sp.Mode != "node" || sp.Match != "HK-01" {
		t.Fatalf("specOf legacy valid = (%+v, %v)", sp, err)
	}
	m, err := sp.toMap()
	if err != nil {
		t.Fatalf("toMap failed: %v", err)
	}
	if _, exists := m["profile_id"]; exists {
		t.Fatalf("toMap leaked profile_id: %#v", m)
	}
	if m["mode"] != "node" || m["match"] != "HK-01" {
		t.Fatalf("toMap unexpected fields: %#v", m)
	}
}
