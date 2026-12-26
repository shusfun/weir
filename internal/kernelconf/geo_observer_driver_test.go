package kernelconf

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shusfun/weir/packages/contracts"
)

func TestObserverPlanNoSniff(t *testing.T) {
	cfg := bridgeConfig(t, "sing-box")
	// NoSniff: true keeps clash_api without injecting action=sniff.
	plan := contracts.ConnectionObserver{Port: 28001, Secret: strings.Repeat("s", 32), NoSniff: true}
	cfg.Observers = map[string]contracts.ConnectionObserver{"sing-box": plan}
	out, err := Build(cfg, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out.Singbox), "127.0.0.1:28001") {
		t.Fatal("clash_api omitted when NoSniff=true")
	}
	var doc struct {
		Route struct {
			Rules []map[string]any `json:"rules"`
		} `json:"route"`
	}
	if err := json.Unmarshal(out.Singbox, &doc); err != nil {
		t.Fatal(err)
	}
	for _, r := range doc.Route.Rules {
		if r["action"] == "sniff" {
			t.Fatal("sniff rule injected despite NoSniff=true")
		}
	}
	if err := validateObserverPlan(out.Singbox, "sing-box", plan); err != nil {
		t.Fatalf("expected valid no-sniff plan: %v", err)
	}

	// Tampering by injecting a sniff rule when NoSniff=true must be rejected.
	var tampered map[string]any
	if err := json.Unmarshal(out.Singbox, &tampered); err != nil {
		t.Fatal(err)
	}
	route := map[string]any{"rules": []any{observerSniffRule()}}
	tampered["route"] = route
	tb, _ := json.Marshal(tampered)
	if err := validateObserverPlan(tb, "sing-box", plan); err == nil {
		t.Fatal("expected unrequested sniff rule to be rejected")
	}

	// Zero value NoSniff=false still requires action=sniff.
	planSniff := contracts.ConnectionObserver{Port: 28001, Secret: strings.Repeat("s", 32)}
	cfg.Observers = map[string]contracts.ConnectionObserver{"sing-box": planSniff}
	outSniff, err := Build(cfg, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := validateObserverPlan(outSniff.Singbox, "sing-box", planSniff); err != nil {
		t.Fatalf("expected valid sniff plan: %v", err)
	}
}

func TestXrayDriverExtendsStatsUserOnline(t *testing.T) {
	dir := filepath.Join("..", "kernels", "drivers")
	src := func(n string) (string, bool) {
		b, err := os.ReadFile(filepath.Join(dir, n+".yaml"))
		return string(b), err == nil
	}

	read := func(name string) (Driver, string) {
		t.Helper()
		raw, ok := src(name)
		if !ok {
			t.Fatalf("missing driver %s", name)
		}
		d, full, err := Resolve(raw, src)
		if err != nil {
			t.Fatalf("resolve %s: %v", name, err)
		}
		return d, full
	}

	d18, full18 := read("xray-1.8")
	if d18.MaxVersion != "25.8.29" {
		t.Fatalf("xray-1.8 max_version = %q, want 25.8.29", d18.MaxVersion)
	}
	if strings.Contains(full18, "statsUserOnline") {
		t.Fatal("xray-1.8 must not enable statsUserOnline")
	}

	d258, full258 := read("xray-25.8")
	if d258.MinVersion != "25.8.29" || d258.MaxVersion != "26.3.27" {
		t.Fatalf("xray-25.8 range = [%s, %s), want [25.8.29, 26.3.27)", d258.MinVersion, d258.MaxVersion)
	}
	if !strings.Contains(full258, "statsUserOnline: true") {
		t.Fatal("xray-25.8 must enable statsUserOnline")
	}
	if !d258.Covers("25.8.29") || d258.Covers("25.8.3") {
		t.Fatal("xray-25.8 version coverage mismatch")
	}

	_, full263 := read("xray-26.3")
	if !strings.Contains(full263, "statsUserOnline: true") {
		t.Fatal("xray-26.3 must inherit statsUserOnline from xray-25.8")
	}

	_, full2610 := read("xray-26.10")
	if !strings.Contains(full2610, "statsUserOnline: true") {
		t.Fatal("xray-26.10 must inherit statsUserOnline from xray-26.3 -> xray-25.8")
	}

	_, full2612 := read("xray-26.12")
	if !strings.Contains(full2612, "statsUserOnline: true") {
		t.Fatal("xray-26.12 must inherit statsUserOnline from xray-26.10 -> xray-26.3 -> xray-25.8")
	}
}
