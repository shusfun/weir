package subout

import (
	"strings"
	"testing"
)

// P1-8: applyUDPBody 对类型不符的 YAML/JSON 字段必须返回错误而不是 panic。
func TestBatch2AApplyUDPBodyMalformedTypesNoPanic(t *testing.T) {
	udp := true
	items := []Item{{Link: "ss://YWVzLTEyOC1nY206dGVzdA@198.51.100.5:8388#Demo", UDP: &udp}}

	t.Run("clash non-map proxy entry", func(t *testing.T) {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("applyUDPBody(clash) panicked: %v", r)
			}
		}()
		_, err := applyUDPBody([]byte("proxies:\n  - not-a-map\n"), items, "clash")
		if err == nil {
			t.Fatal("applyUDPBody(clash) with non-map proxy returned nil error, want error")
		}
	})

	t.Run("singbox non-slice outbounds", func(t *testing.T) {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("applyUDPBody(singbox) panicked: %v", r)
			}
		}()
		_, err := applyUDPBody([]byte(`{"outbounds":"not-a-slice"}`), items, "singbox")
		if err == nil {
			t.Fatal("applyUDPBody(singbox) with non-slice outbounds returned nil error, want error")
		}
	})

	t.Run("singbox non-map outbound entry", func(t *testing.T) {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("applyUDPBody(singbox) panicked: %v", r)
			}
		}()
		_, err := applyUDPBody([]byte(`{"outbounds":["not-a-map"]}`), items, "singbox")
		if err == nil {
			t.Fatal("applyUDPBody(singbox) with non-map outbound returned nil error, want error")
		}
	})
}

// P1-8: 各输出入口统一复用 ReservedGroupSet，节点与任意保留组名冲突时均需去重。
func TestBatch2AReservedGroupNamesUnified(t *testing.T) {
	link := "ss://YWVzLTEyOC1nY206dGVzdA@198.51.100.5:8388#block"

	clashBody, err := clashOutput([]string{link})
	if err != nil {
		t.Fatalf("clashOutput error: %v", err)
	}
	if !strings.Contains(string(clashBody), "block (2)") {
		t.Fatalf("clashOutput did not deduplicate reserved name %q:\n%s", "block", clashBody)
	}

	singboxBody, err := singboxOutput([]string{link})
	if err != nil {
		t.Fatalf("singboxOutput error: %v", err)
	}
	if !strings.Contains(string(singboxBody), "block (2)") {
		t.Fatalf("singboxOutput did not deduplicate reserved name %q:\n%s", "block", singboxBody)
	}

	iniBody, err := iniOutput([]string{link}, "surge")
	if err != nil {
		t.Fatalf("iniOutput error: %v", err)
	}
	if !strings.Contains(string(iniBody), "block (2)") {
		t.Fatalf("iniOutput did not deduplicate reserved name %q:\n%s", "block", iniBody)
	}

	egernBody, err := egernOutput([]string{link})
	if err != nil {
		t.Fatalf("egernOutput error: %v", err)
	}
	if !strings.Contains(string(egernBody), "block (2)") {
		t.Fatalf("egernOutput did not deduplicate reserved name %q:\n%s", "block", egernBody)
	}

	udp := true
	items := []Item{{Link: link, UDP: &udp}}
	patched, err := applyUDPBody(iniBody, items, "surge")
	if err != nil {
		t.Fatalf("applyUDPBody(surge) error: %v", err)
	}
	if !strings.Contains(string(patched), "block (2)") {
		t.Fatalf("applyUDPBody(surge) did not deduplicate reserved name %q:\n%s", "block", patched)
	}
}
