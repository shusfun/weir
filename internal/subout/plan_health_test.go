package subout

import (
	"slices"
	"testing"
)

func TestPlanAutoGroupDemotesByHealthStably(t *testing.T) {
	items := []Item{
		{Ref: "node:1", Direct: true, Auto: true, Health: "down"},
		{Ref: "node:2", Direct: true, Auto: true, Health: "unknown"},
		{Ref: "node:3", Direct: true, Auto: true, Health: ""},
		{Ref: "node:4", Direct: true, Auto: true, Health: "ok"},
		{Ref: "node:5", Direct: true, Auto: true, Health: "down"},
		{Ref: "node:6", Direct: true, Auto: true, Health: "ok"},
	}
	names := []string{"n1-down", "n2-unk", "n3-empty", "n4-ok", "n5-down", "n6-ok"}
	p := &Plan{}
	groups, _ := p.Layout(names, items)
	var autoMembers []string
	for _, g := range groups {
		if g.Name == GroupAuto {
			autoMembers = g.Members
			break
		}
	}
	want := []string{"n4-ok", "n6-ok", "n2-unk", "n3-empty", "n1-down", "n5-down"}
	if !slices.Equal(autoMembers, want) {
		t.Fatalf("auto members = %v, want %v", autoMembers, want)
	}
}
