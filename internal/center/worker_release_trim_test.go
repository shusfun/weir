package center

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/shusfun/weir/internal/ghrelease"
	"github.com/shusfun/weir/packages/contracts"
)

func TestReleaseQueryResultTrimmedBeforePersist(t *testing.T) {
	parallelTest(t)
	s, admin := newInstalledServer(t)
	g := pairFakeGate(t, admin)
	heartbeat(t, g, contracts.Heartbeat{Version: "test", Arch: "amd64"})
	now := time.Now().UTC()
	caps := contracts.CapabilityDocument{
		Sources:  map[string]bool{"github": true},
		Protocol: contracts.AgentProtocol,
		Version:  "test",
		Arch:     "amd64",
		Tasks: map[string]int{
			contracts.TaskCoreInstall:  contracts.TaskVersion,
			contracts.TaskReleaseQuery: contracts.TaskSchemaVersion(contracts.TaskReleaseQuery),
		},
	}
	code, body := g.call("POST", "/api/v1/agent/poll", contracts.AgentPoll{
		Protocol:     contracts.AgentProtocol,
		Capabilities: &caps,
		Resources:    contracts.WorkerResources{Concurrency: 1, SourcesObservedAt: &now},
	})
	var first contracts.AgentPollReply
	if err := json.Unmarshal(body, &first); err != nil || code != 200 || first.Config == nil {
		t.Fatalf("initial poll: %d %s %v", code, body, err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	type response struct {
		releases []ghrelease.Release
		err      error
	}
	done := make(chan response, 1)
	go func() {
		rs, err := s.weirGitHub().ListPage(ctx, "owner/repo", 10, 1)
		done <- response{rs, err}
	}()

	code, body = g.call("POST", "/api/v1/agent/poll", contracts.AgentPoll{
		Protocol:       contracts.AgentProtocol,
		ConfigRevision: first.Config.Revision,
		Resources:      contracts.WorkerResources{Concurrency: 1, SourcesObservedAt: &now},
	})
	var next contracts.AgentPollReply
	if err := json.Unmarshal(body, &next); err != nil || code != 200 || len(next.Tasks) != 1 {
		t.Fatalf("poll: %d %s %v", code, body, err)
	}
	task := next.Tasks[0]

	longBody := "# Release notes <b>v1.0 & more</b>\n" + strings.Repeat("更新说明", 15000)
	pub := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	result := contracts.ReleaseQueryResult{
		Repository: "owner/repo",
		Releases: []contracts.ReleaseRecord{{
			Tag:       "v1.0.0",
			Name:      "v1.0.0",
			Published: pub,
			Body:      longBody,
			HTMLURL:   "https://github.com/owner/repo/releases/tag/v1.0.0",
			Assets: []contracts.ReleaseAsset{
				{
					Name:      "app-linux-amd64.tar.gz",
					State:     "uploaded",
					URL:       "https://github.com/owner/repo/releases/download/v1.0.0/app-linux-amd64.tar.gz",
					Digest:    "sha256:" + strings.Repeat("a", 64),
					Size:      1024,
					Downloads: 4200,
				},
				{
					Name: "app-no-stats.tar.gz",
					URL:  "https://github.com/owner/repo/releases/download/v1.0.0/app-no-stats.tar.gz",
					Size: 512,
				},
			},
		}},
	}
	rawBody, _ := json.Marshal(result)
	sum := sha256.Sum256(rawBody)
	wireEnv, _ := json.Marshal(contracts.SubscriptionFetchResult{Body: rawBody, SHA256: hex.EncodeToString(sum[:])})

	status, respBody := g.call("POST", "/api/v1/agent/tasks/"+task.ID+"/result", contracts.TaskUpdate{
		Attempt:    task.Attempt,
		LeaseToken: task.LeaseToken,
		Result:     wireEnv,
	})
	if status != 204 {
		t.Fatalf("submit release result: %d %s", status, respBody)
	}

	// Verify waiter still receives valid decoded releases with digest & downloads intact.
	select {
	case got := <-done:
		if got.err != nil || len(got.releases) != 1 {
			t.Fatalf("queryReleases failed: %+v", got)
		}
		rel := got.releases[0]
		if rel.Tag != "v1.0.0" || rel.HTMLURL == "" || len(rel.Assets) != 2 {
			t.Fatalf("unexpected release: %+v", rel)
		}
		if rel.Assets[0].Downloads != 4200 {
			t.Fatalf("asset download_count lost: %+v", rel.Assets[0])
		}
		if !utf8.ValidString(rel.Body) || len(rel.Body) > maxReleaseBodyBytes {
			t.Fatalf("release body not trimmed safely: valid=%v len=%d max=%d", utf8.ValidString(rel.Body), len(rel.Body), maxReleaseBodyBytes)
		}
		if !strings.Contains(rel.Body, "<b>v1.0 & more</b>") {
			t.Fatalf("release body header lost: %q", rel.Body[:min(len(rel.Body), 80)])
		}
	case <-ctx.Done():
		t.Fatal("queryReleases timed out")
	}

	// Inspect persisted plaintext envelope in worker_tasks.
	stored, err := s.Store.Tasks.Get(t.Context(), task.ID)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := s.workerResult(stored.Result)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("[MEASURE] single-release wire_body=%d wire_env=%d stored_plain_env=%d", len(rawBody), len(wireEnv), len(plain))
	if len(plain) > 32<<10 {
		t.Fatalf("stored single-release plaintext envelope too large: %d > %d", len(plain), 32<<10)
	}
	var env contracts.SubscriptionFetchResult
	if err := contracts.DecodeStrict(plain, &env, contracts.MaxTaskResult); err != nil {
		t.Fatalf("stored envelope decode failed: %v", err)
	}
	gotSum := sha256.Sum256(env.Body)
	if hex.EncodeToString(gotSum[:]) != env.SHA256 {
		t.Fatalf("stored SHA256 mismatch: got %s want %x", env.SHA256, gotSum)
	}
	if strings.Contains(string(env.Body), `\u003c`) {
		t.Errorf("stored body unnecessarily HTML-escaped")
	}
	var decoded contracts.ReleaseQueryResult
	if err := contracts.DecodeStrict(env.Body, &decoded, 8<<20); err != nil {
		t.Fatalf("stored body DecodeStrict failed: %v", err)
	}
	query := contracts.ReleaseQueryTask{Repository: "owner/repo", PerPage: 10, Page: 1, MaxBytes: 8 << 20}
	if err := decoded.Validate(query); err != nil {
		t.Fatalf("stored body Validate failed: %v", err)
	}
	t.Logf("[MEASURE] single-release stored_body=%d", len(env.Body))
}

func TestTrimReleaseQueryResult100ReleasesUnder2MiB(t *testing.T) {
	pub := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	oneMiB := strings.Repeat("a", 1<<20)
	releases := make([]contracts.ReleaseRecord, 100)
	for i := range releases {
		tag := fmt.Sprintf("v1.0.%d", i)
		releases[i] = contracts.ReleaseRecord{
			Tag:       tag,
			Name:      tag,
			Published: pub,
			Body:      oneMiB,
			HTMLURL:   "https://github.com/owner/repo/releases/tag/" + tag,
			Assets: []contracts.ReleaseAsset{{
				Name:      "bin.tar.gz",
				State:     "uploaded",
				URL:       "https://github.com/owner/repo/releases/download/" + tag + "/bin.tar.gz",
				Digest:    "sha256:" + strings.Repeat("b", 64),
				Size:      2048,
				Downloads: 100,
			}},
		}
	}
	rawBody, err := json.Marshal(contracts.ReleaseQueryResult{Repository: "owner/repo", Releases: releases})
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(rawBody)
	wireEnv, err := json.Marshal(contracts.SubscriptionFetchResult{Body: rawBody, SHA256: hex.EncodeToString(sum[:])})
	if err != nil {
		t.Fatal(err)
	}

	trimmedEnv, err := trimReleaseQueryResult(wireEnv)
	if err != nil {
		t.Fatalf("trimReleaseQueryResult failed: %v", err)
	}
	t.Logf("[MEASURE] 100x1MiB wire_body=%d wire_env=%d trimmed_env=%d", len(rawBody), len(wireEnv), len(trimmedEnv))
	if len(trimmedEnv) > 2<<20 {
		t.Fatalf("trimmed 100-release envelope exceeds 2 MiB: %d", len(trimmedEnv))
	}
	var env contracts.SubscriptionFetchResult
	if err := json.Unmarshal(trimmedEnv, &env); err != nil {
		t.Fatal(err)
	}
	gotSum := sha256.Sum256(env.Body)
	if hex.EncodeToString(gotSum[:]) != env.SHA256 {
		t.Fatalf("SHA256 mismatch after trim")
	}
	t.Logf("[MEASURE] 100x1MiB trimmed_body=%d", len(env.Body))
	var parsed contracts.ReleaseQueryResult
	if err := contracts.DecodeStrict(env.Body, &parsed, 8<<20); err != nil {
		t.Fatalf("DecodeStrict after trim failed: %v", err)
	}
	query := contracts.ReleaseQueryTask{Repository: "owner/repo", PerPage: 100, Page: 1, MaxBytes: 8 << 20}
	if err := parsed.Validate(query); err != nil {
		t.Fatalf("Validate after trim failed: %v", err)
	}
	if len(parsed.Releases) != 100 {
		t.Fatalf("expected 100 releases, got %d", len(parsed.Releases))
	}
	for i, r := range parsed.Releases {
		if !utf8.ValidString(r.Body) || len(r.Body) > maxReleaseBodyBytes {
			t.Fatalf("release %d body invalid/too long: valid=%v len=%d", i, utf8.ValidString(r.Body), len(r.Body))
		}
	}
}

func TestTruncateUTF8Boundaries(t *testing.T) {
	if got := truncateUTF8("hello", 0); got != "" {
		t.Fatalf("max=0: got %q", got)
	}
	if got := truncateUTF8("hello", 10); got != "hello" {
		t.Fatalf("short string changed: %q", got)
	}
	// '中' is 3 bytes. Prefix 'a' puts rune boundaries at 1, 4, 7, 10...
	src := "a" + strings.Repeat("中", 5000)
	got := truncateUTF8(src, maxReleaseBodyBytes)
	if !utf8.ValidString(got) {
		t.Fatal("truncated string is not valid UTF-8")
	}
	if len(got) > maxReleaseBodyBytes {
		t.Fatalf("len=%d > max=%d", len(got), maxReleaseBodyBytes)
	}
	// maxReleaseBodyBytes=12288; (12288-1)%3 == 2, so last complete rune ends at 12286.
	if want := maxReleaseBodyBytes - (maxReleaseBodyBytes-1)%3; len(got) != want {
		t.Fatalf("len=%d, want %d", len(got), want)
	}
}
