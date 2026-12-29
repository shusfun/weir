package center

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestCFRangesLogsFailureAndUsesShortBackoff(t *testing.T) {
	s, _ := newInstalledServer(t)
	ctx := t.Context()

	validPrefixes := []string{
		"192.0.2.0/24", "198.18.0.0/24", "198.18.1.0/24", "198.18.2.0/24", "198.18.3.0/24",
		"198.18.4.0/24", "198.18.5.0/24", "198.18.6.0/24", "198.18.7.0/24", "2001:db8:cf::/48",
	}
	validRaw, err := json.Marshal(cfRangesRecord{
		Prefixes:  validPrefixes,
		Source:    cfRangesSourceRemote,
		ETag:      "etag-ok",
		FetchedAt: time.Now().UTC(),
	})
	if err != nil {
		t.Fatal(err)
	}
	prevParsed, _, err := parseCFRangePrefixes(validPrefixes)
	if err != nil {
		t.Fatal(err)
	}

	origKV := s.Store.KV
	t.Cleanup(func() {
		s.Store.KV = origKV
		setGlobalCFRanges(nil)
	})

	// Seed an existing valid range set whose cache TTL has already expired.
	s.storeCFRanges(&cfRangeSet{
		prefixes:  prevParsed,
		source:    cfRangesSourceRemote,
		etag:      "etag-prev",
		fetchedAt: time.Now().UTC().Add(-time.Hour),
		loadedAt:  time.Now().Add(-cfRangesKVCacheTTL - time.Second),
	})

	// 1. KV read error: must log cf.edge.ranges.load with failed outcome, keep previous ranges, and back off for ~30s (not 5m).
	kvErr := errors.New("kv read boom")
	failKV := true
	getCalls := 0
	s.Store.KV = &hookKV{
		KV: origKV,
		onGet: func(_ context.Context, key string) (string, bool, error, bool) {
			if key != cfRangesKVKey {
				return "", false, nil, false
			}
			getCalls++
			if failKV {
				return "", false, kvErr, true
			}
			return string(validRaw), true, nil, true
		},
	}

	logs := captureLog(t)
	got := s.cfRanges(ctx)
	if !got.contains(netip.MustParseAddr("192.0.2.42")) {
		t.Fatal("cfRanges lost previous valid range set on KV read error")
	}
	logText := logs.String()
	if !strings.Contains(logText, "cf.edge.ranges.load") || !strings.Contains(logText, "failed") {
		t.Fatalf("expected cf.edge.ranges.load failed log on KV error, got: %s", logText)
	}

	// Simulate 31s elapsed (> 30s error backoff, << 5m normal cache TTL).
	failKV = false
	cur := s.cfEdge.ranges.Load()
	next := *cur
	next.loadedAt = time.Now().Add(-31 * time.Second)
	s.storeCFRanges(&next)
	beforeCalls := getCalls
	got = s.cfRanges(ctx)
	if getCalls <= beforeCalls {
		t.Fatalf("expected cfRanges to retry KV after 31s error backoff, calls stayed at %d", getCalls)
	}
	if got.etag != "etag-ok" {
		t.Fatalf("expected recovered etag-ok after retry, got %q", got.etag)
	}

	// 2. Prefix parse error: must log cf.edge.ranges.load with failed outcome, keep previous ranges, and back off for ~30s.
	corruptRaw, err := json.Marshal(cfRangesRecord{
		Prefixes: []string{"192.0.2.0/24"}, // < cfRangesMinPrefixes
		Source:   cfRangesSourceRemote,
		ETag:     "etag-bad",
	})
	if err != nil {
		t.Fatal(err)
	}
	serveCorrupt := true
	s.Store.KV = &hookKV{
		KV: origKV,
		onGet: func(_ context.Context, key string) (string, bool, error, bool) {
			if key != cfRangesKVKey {
				return "", false, nil, false
			}
			getCalls++
			if serveCorrupt {
				return string(corruptRaw), true, nil, true
			}
			return string(validRaw), true, nil, true
		},
	}
	s.storeCFRanges(&cfRangeSet{
		prefixes:  prevParsed,
		source:    cfRangesSourceRemote,
		etag:      "etag-prev",
		fetchedAt: time.Now().UTC().Add(-time.Hour),
		loadedAt:  time.Now().Add(-cfRangesKVCacheTTL - time.Second),
	})

	logs = captureLog(t)
	got = s.cfRanges(ctx)
	if !got.contains(netip.MustParseAddr("192.0.2.42")) {
		t.Fatal("cfRanges lost previous valid range set on parse error")
	}
	logText = logs.String()
	if !strings.Contains(logText, "cf.edge.ranges.load") || !strings.Contains(logText, "failed") {
		t.Fatalf("expected cf.edge.ranges.load failed log on parse error, got: %s", logText)
	}

	serveCorrupt = false
	cur = s.cfEdge.ranges.Load()
	next = *cur
	next.loadedAt = time.Now().Add(-31 * time.Second)
	s.storeCFRanges(&next)
	beforeCalls = getCalls
	got = s.cfRanges(ctx)
	if getCalls <= beforeCalls {
		t.Fatalf("expected cfRanges to retry KV after 31s parse-error backoff, calls stayed at %d", getCalls)
	}
	if got.etag != "etag-ok" {
		t.Fatalf("expected recovered etag-ok after parse-error retry, got %q", got.etag)
	}
}
