package subgroup

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestSourceMalformedContentPreservesCacheAndKnownEmpty(t *testing.T) {
	good := trojan(1, "good")
	var body string
	f := Fetcher{Fetch: func(context.Context, string, string) (Response, error) {
		return Response{Body: []byte(body)}, nil
	}}
	for _, bad := range []string{
		`{"outbounds": [`,
		`{"outbounds": "wrong"}`,
		`{"outbounds":null}`,
		"proxies: [broken\n" + good,
		"proxies: {}",
		"proxies: []\n---\nproxies: []",
		"<html>upstream temporarily unavailable</html>",
		"proxies:\n  - {name: unknown, type: unsupported, server: example.com, port: 443}",
	} {
		for _, protected := range []bool{true, false} {
			body = bad
			cache := &memCache{m: map[int][]string{1: {good}}}
			nodes, result := fetchSource(t.Context(), f, cache, Source{ID: 1, URL: "https://source.example", NodeCache: protected}, Options{})
			if result.Error == "" || result.FromCache != protected || (protected && (len(nodes) != 1 || nodes[0] != good)) || (!protected && len(nodes) != 0) {
				t.Fatalf("invalid content accepted: protected=%v body=%q result=%+v", protected, bad, result)
			}
			if saved, _ := cache.Load(t.Context(), 1); len(saved) != 1 || saved[0] != good {
				t.Fatal("malformed content overwrote raw cache")
			}
		}
	}
	for _, empty := range []string{"", " \n", "proxies: []", "Proxy: []", `{"outbounds":[]}`, base64.StdEncoding.EncodeToString([]byte("proxies: []\n"))} {
		body = empty
		cache := &memCache{m: map[int][]string{1: {good}}}
		nodes, result := fetchSource(t.Context(), f, cache, Source{ID: 1, URL: "https://source.example", NodeCache: true}, Options{})
		if result.Error != "source_empty_rejected" || !result.FromCache || len(nodes) != 1 {
			t.Fatalf("empty response replaced good data: %q %+v", empty, result)
		}
		if saved, ok := cache.Load(t.Context(), 1); !ok || len(saved) != 1 {
			t.Fatal("empty response erased the old cache")
		}
	}
}

func TestRawCacheReappliesRulesAndAcceptsEmpty(t *testing.T) {
	body := ""
	for i := 1; i <= 12; i++ {
		body += trojan(i, fmt.Sprintf("node-%02d", i)) + "\n"
	}
	fail := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail {
			w.WriteHeader(502)
			return
		}
		fmt.Fprint(w, body)
	}))
	defer srv.Close()
	cache := &memCache{m: map[int][]string{}}
	src := Source{ID: 1, URL: srv.URL, NodeCache: true}
	f := Fetcher{AllowPrivate: true}
	ctx := t.Context()
	_, r := fetchSource(ctx, f, cache, src, Options{})
	if r.Nodes != 12 {
		t.Fatal(r)
	}
	src.FilterInclude = "keep:node-01"
	nodes, r := fetchSource(ctx, f, cache, src, Options{})
	if len(nodes) != 1 || r.Nodes != 12 || r.FromCache || r.Error != "" {
		t.Fatalf("filter: %v %+v", nodes, r)
	}
	fail = true
	nodes, r = fetchSource(ctx, f, cache, src, Options{})
	if len(nodes) != 1 || !r.FromCache || !strings.Contains(nodes[0], "node-01") {
		t.Fatalf("fallback: %v %+v", nodes, r)
	}
	fail = false
	body = ""
	nodes, r = fetchSource(ctx, f, cache, src, Options{})
	if len(nodes) != 1 || !r.FromCache || r.Error != "source_empty_rejected" {
		t.Fatalf("empty: %v %+v", nodes, r)
	}
	src.AcceptEmpty = true
	nodes, r = fetchSource(ctx, f, cache, src, Options{})
	if len(nodes) != 0 || r.Error != "" {
		t.Fatalf("confirmed empty: %+v", r)
	}
	src.NodeCache = false
	body = trojan(1, "small")
	nodes, r = fetchSource(ctx, f, cache, src, Options{})
	if r.Nodes != 1 || r.Error != "" {
		t.Fatalf("uncached: %v %+v", nodes, r)
	}
}

func TestRenderRejectsUnsupportedAndInvalidTemplate(t *testing.T) {
	if _, _, _, err := Render(trojan(1, "test"), "invalid", RenderOptions{}, Template{}); err == nil {
		t.Fatal("unsupported format accepted")
	}
	if _, _, _, err := Render(trojan(1, "test"), "clash", RenderOptions{}, Template{Kind: "custom", Text: "[invalid"}); err == nil {
		t.Fatal("invalid YAML silently replaced")
	}
}

func TestSourceTransportErrorMapping(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"unresolvable", &url.Error{Op: "Get", URL: "https://x.invalid", Err: errors.New("public_address_unresolvable")}, "source_unresolvable"},
		{"private", &url.Error{Op: "Get", URL: "https://127.0.0.1", Err: errors.New("public_address_private")}, "source_url_private"},
		{"nil-inner", &url.Error{Op: "Get", URL: "https://x.example"}, "source_request_failed"},
		{"redirect-limit", &url.Error{Op: "Get", URL: "https://x.example", Err: errors.New("public_redirect_limit")}, "too_many_redirects"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := sourceTransportError(tc.err); got == nil || got.Error() != tc.want {
				t.Fatalf("got %v, want %q", got, tc.want)
			}
		})
	}
}
