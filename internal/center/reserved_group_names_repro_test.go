package center

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/shusfun/weir/internal/subout"
	"github.com/shusfun/weir/packages/contracts"
)

func TestNoReservedGroupNameLiteralsInCenter(t *testing.T) {
	forbidden := map[string]bool{
		subout.GroupProxy:        true,
		subout.GroupAuto:         true,
		subout.GroupAirportAuto:  true,
		subout.GroupCenterDirect: true,
		"DIRECT":                 true,
		"REJECT":                 true,
	}
	centerFiles, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	if len(centerFiles) == 0 {
		t.Fatal("no go files found in internal/center")
	}
	suboutFiles, err := filepath.Glob(filepath.Join("..", "subout", "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	if len(suboutFiles) == 0 {
		t.Fatal("no go files found in internal/subout")
	}
	files := append(centerFiles, suboutFiles...)
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		if filepath.Dir(name) == filepath.Join("..", "subout") && filepath.Base(name) == "reserved.go" {
			continue
		}
		file, parseErr := parser.ParseFile(fset, name, nil, parser.SkipObjectResolution)
		if parseErr != nil {
			t.Fatalf("parse %s: %v", name, parseErr)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			val, err := strconv.Unquote(lit.Value)
			if err != nil {
				return true
			}
			if forbidden[val] {
				t.Errorf("%s: reserved group name literal %q found; use subout constants/helpers", fset.Position(lit.Pos()), val)
			}
			return true
		})
	}
}

func TestReservedGroupCenterDirectConflict(t *testing.T) {
	targets := map[string]bool{"node:1": true}
	for _, name := range []string{
		subout.GroupProxy,
		strings.ToLower(subout.GroupProxy),
		subout.GroupAuto,
		subout.GroupAirportAuto,
		subout.GroupCenterDirect,
		"DIRECT",
		"REJECT",
	} {
		field, msg := validateProxyGroup(contracts.ProxyGroup{
			ID:      1,
			Name:    name,
			Kind:    "select",
			Members: []string{"node:1"},
		}, contracts.ProxyPolicy{}, targets)
		if field != "name" || msg == "" {
			t.Errorf("validateProxyGroup(%q) = (%q, %q), want field \"name\" rejection", name, field, msg)
		}
	}

	p := planned{
		Entries: []Entry{
			{Ref: "node:1", Name: subout.GroupCenterDirect},
		},
	}
	plan := &subout.Plan{}
	items := []subout.Item{{Ref: "node:1", Direct: true, Auto: true}}
	nodes, _ := subImpactLayout(p, plan, items)
	if nodes[subout.GroupCenterDirect] {
		t.Fatalf("subImpactLayout allowed node name colliding with %q: %v", subout.GroupCenterDirect, nodes)
	}
	want := subout.GroupCenterDirect + " (2)"
	if !nodes[want] {
		t.Fatalf("subImpactLayout nodes = %v, want %q", nodes, want)
	}
}
