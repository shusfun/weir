package subgroup

import (
	"context"
	"strings"
	"testing"
)

type emptyReproCache map[int][]string

func (m emptyReproCache) Load(_ context.Context, id int) ([]string, bool) {
	v, ok := m[id]
	return v, ok
}
func (m emptyReproCache) Store(_ context.Context, id int, nodes []string) { m[id] = nodes }

func TestSub06EmptySourceSemantics(t *testing.T) {
	ctx := context.Background()
	noticeLine := "trojan://secret@127.0.0.1:1#套餐已到期-请续费"
	realLine := "trojan://p@198.51.100.1:443?sni=example.com#HK-Real"
	body := noticeLine
	f := Fetcher{Fetch: func(_ context.Context, _, _ string) (Response, error) {
		return Response{Body: []byte(body)}, nil
	}}

	// 1. First fetch returning 0 real nodes must NOT be marked source_empty_rejected (ADR 0008).
	cache := emptyReproCache{}
	src := Source{ID: 1, URL: "https://example.test/sub", NodeCache: true}
	_, results := Combine(ctx, f, cache, []Source{src}, nil, Options{})
	if results[0].Error == "source_empty_rejected" {
		t.Fatalf("first fetch with empty upstream must not be rejected: %+v", results[0])
	}

	// 2. Subsequent empty fetch when non-empty cache exists MUST keep old cache and report sanitized notice summary.
	body = realLine
	_, results = Combine(ctx, f, cache, []Source{src}, nil, Options{})
	if results[0].Error != "" || results[0].Nodes != 1 {
		t.Fatalf("real fetch failed: %+v", results[0])
	}
	body = noticeLine
	_, results = Combine(ctx, f, cache, []Source{src}, nil, Options{})
	if results[0].Error != "source_empty_rejected" || !results[0].FromCache {
		t.Fatalf("expected source_empty_rejected with cache fallback, got %+v", results[0])
	}
	if !strings.Contains(results[0].EmptyNotice, "套餐已到期") || strings.Contains(results[0].EmptyNotice, "secret") {
		t.Fatalf("expected sanitized EmptyNotice, got %q", results[0].EmptyNotice)
	}
}
