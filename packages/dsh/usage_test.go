package dsh

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"
)

func TestParseEventsExtractsSessionAndUsage(t *testing.T) {
	stream := strings.Join([]string{
		`{"type":"session","sessionId":"sess-alpha","cwd":"/tmp"}`,
		`{"type":"status","phase":"step_start","turn":1,"step":1}`,
		`{"type":"status","phase":"step_end","turn":1,"step":1,"usage":{"inputTokens":120,"outputTokens":40,"totalTokens":480,"cacheReadTokens":300,"cacheWriteTokens":20,"reasoningTokens":15}}`,
		`{"type":"tool_call","tool":"mcp__weir__edge_pools","args":{"id":1}}`,
		`{"type":"status","phase":"step_end","turn":1,"step":2,"usage":{"inputTokens":80,"outputTokens":25,"totalTokens":205,"cacheReadTokens":100}}`,
		`{"type":"status","phase":"turn_end","turn":1,"reason":{"kind":"completed"}}`,
		`{"type":"final","sessionId":"sess-alpha","reason":{"kind":"completed"},"text":"已完成分析"}`,
	}, "\n")

	res := parseEvents(strings.NewReader(stream))
	if res.SessionID != "sess-alpha" || !res.Completed || res.Final != "已完成分析" {
		t.Fatalf("unexpected result: %+v", res)
	}
	if res.Usage == nil {
		t.Fatal("expected usage to be populated")
	}
	if !res.Usage.Complete || res.Usage.Steps != 2 {
		t.Fatalf("usage steps/complete mismatch: %+v", res.Usage)
	}
	if res.Usage.InputTokens != 200 || res.Usage.OutputTokens != 65 || res.Usage.TotalTokens != 685 {
		t.Fatalf("raw usage totals mismatch: %+v", res.Usage)
	}
	if res.Usage.CacheReadTokens != 400 || res.Usage.CacheWriteTokens != 20 || res.Usage.ReasoningTokens != 15 {
		t.Fatalf("extra usage counters mismatch: %+v", res.Usage)
	}
	// 上游 dsh-llm 为 disjoint 口径：UncachedInputTokens=200，PromptTokens = 200 + 400 + 20 = 620
	if got := res.Usage.UncachedInputTokens(); got != 200 {
		t.Fatalf("UncachedInputTokens() = %d, want 200", got)
	}
	if got := res.Usage.PromptTokens(); got != 620 {
		t.Fatalf("PromptTokens() = %d, want 620", got)
	}
	if got := res.Usage.EffectiveTotalTokens(); got != 685 {
		t.Fatalf("EffectiveTotalTokens() = %d, want 685", got)
	}

	inclusive := Usage{InputTokens: 500, CacheReadTokens: 300, CacheWriteTokens: 50, OutputTokens: 40, TotalTokens: 540}
	if got := inclusive.UncachedInputTokens(); got != 150 {
		t.Fatalf("inclusive UncachedInputTokens() = %d, want 150", got)
	}
	if got := inclusive.PromptTokens(); got != 500 {
		t.Fatalf("inclusive PromptTokens() = %d, want 500", got)
	}

	fullCachedInclusive := Usage{InputTokens: 350, CacheReadTokens: 300, CacheWriteTokens: 50, OutputTokens: 40, TotalTokens: 390}
	if got := fullCachedInclusive.UncachedInputTokens(); got != 0 {
		t.Fatalf("fullCachedInclusive UncachedInputTokens() = %d, want 0", got)
	}
	if got := fullCachedInclusive.PromptTokens(); got != 350 {
		t.Fatalf("fullCachedInclusive PromptTokens() = %d, want 350", got)
	}

	dirtyNeg := Usage{InputTokens: -10, CacheReadTokens: -5, CacheWriteTokens: 20, OutputTokens: 30}
	if got := dirtyNeg.UncachedInputTokens(); got != 0 {
		t.Fatalf("dirtyNeg UncachedInputTokens() = %d, want 0", got)
	}
	if got := dirtyNeg.PromptTokens(); got != 20 {
		t.Fatalf("dirtyNeg PromptTokens() = %d, want 20", got)
	}

	dirtyOverflow := Usage{InputTokens: 100, CacheReadTokens: 150, TotalTokens: 150}
	if got := dirtyOverflow.UncachedInputTokens(); got != 100 {
		t.Fatalf("dirtyOverflow UncachedInputTokens() = %d, want 100", got)
	}
}

func TestParseEventsMarksIncompleteWhenAnyStepLacksUsage(t *testing.T) {
	stream := strings.Join([]string{
		`{"type":"session","sessionId":"sess-partial"}`,
		`{"type":"status","phase":"step_end","turn":1,"step":1,"usage":{"inputTokens":50,"outputTokens":10,"totalTokens":60}}`,
		`{"type":"status","phase":"step_end","turn":1,"step":2}`,
		`{"type":"status","phase":"turn_end","turn":1,"reason":{"kind":"completed"}}`,
		`{"type":"final","text":"done"}`,
	}, "\n")

	res := parseEvents(strings.NewReader(stream))
	if res.Usage == nil {
		t.Fatal("expected usage struct when steps ran")
	}
	if res.Usage.Complete {
		t.Fatalf("expected Complete=false when step 2 has no usage: %+v", res.Usage)
	}
	if res.Usage.Steps != 2 || res.Usage.InputTokens != 50 {
		t.Fatalf("unexpected partial usage: %+v", res.Usage)
	}
}

func TestWebUsageCollectionPlainAndZstdExcludesHeadlessAndSplitsTimezone(t *testing.T) {
	root := t.TempDir()
	l := Layout{Root: root}
	if err := os.MkdirAll(l.State(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(l.Status(), 0o755); err != nil {
		t.Fatal(err)
	}
	webProfDir := filepath.Join(l.State(), "home", "profiles", "web")
	if err := os.MkdirAll(webProfDir, 0o700); err != nil {
		t.Fatal(err)
	}
	patchYML := "insert:\n  - id: agent-default-model\n    config:\n      model: deepseek-reasoner\n      apiKey: SUPER_SECRET_SHOULD_NOT_LEAK\n"
	if err := os.WriteFile(filepath.Join(webProfDir, "cordis.patch.yml"), []byte(patchYML), 0o600); err != nil {
		t.Fatal(err)
	}

	a := &agent{l: l}
	a.recordHeadlessSession("sess-headless-1", time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC))

	// UTC 2026-05-01 23:30:00Z -> Asia/Shanghai 2026-05-02 07:30:00+08:00
	tsUTC := time.Date(2026, 5, 1, 23, 30, 0, 0, time.UTC).UnixMilli()
	tsBeforeMidnightSH := time.Date(2026, 5, 1, 15, 0, 0, 0, time.UTC).UnixMilli() // 2026-05-01 23:00+08:00

	// 1. 明文 headless 会话：必须被过滤掉，不计入 Web 用量，且含绝密文本不能出现在 status/usage.json
	headlessDir := filepath.Join(l.State(), "home", "sessions", "proj", "s1")
	if err := os.MkdirAll(headlessDir, 0o700); err != nil {
		t.Fatal(err)
	}
	headlessLines := strings.Join([]string{
		`{"type":"session","id":"sess-headless-1","createdAt":` + jsonInt(tsUTC) + `}`,
		`{"type":"assistant/message","time":` + jsonInt(tsUTC) + `,"data":{"text":"SECRET_HEADLESS_PROMPT","message":{"source":{"model":"deepseek-chat"}},"usage":{"inputTokens":999,"outputTokens":888,"totalTokens":1887}}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(headlessDir, "session.jsonl"), []byte(headlessLines), 0o600); err != nil {
		t.Fatal(err)
	}

	// 2. Web 会话（旧代 session.jsonl + 最新代 session.v2.jsonl.zstd，包含跨代只读 latestGenerationLogFile）
	webDir := filepath.Join(l.State(), "home", "sessions", "proj", "s2")
	if err := os.MkdirAll(webDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(webDir, "session.jsonl"), []byte(`{"type":"session","id":"sess-web-old","createdAt":1}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	zstdLines := strings.Join([]string{
		`{"type":"session","id":"sess-web-1","createdAt":` + jsonInt(tsBeforeMidnightSH) + `}`,
		`{"type":"assistant/message","time":` + jsonInt(tsBeforeMidnightSH) + `,"data":{"text":"RAW_USER_PROMPT_SECRET","message":{"source":{"model":"deepseek-chat"}},"stream":[{"type":"chunk","chunk":{"type":"usage","usage":{"inputTokens":100,"outputTokens":20,"totalTokens":190,"cacheReadTokens":50,"cacheWriteTokens":20}}}]}}`,
		`{"type":"assistant/message","time":` + jsonInt(tsUTC) + `,"data":{"text":"SECOND_PROMPT","usage":{"inputTokens":200,"outputTokens":40,"totalTokens":240,"cacheReadTokens":30,"cacheWriteTokens":10}}}`,
	}, "\n") + "\n"
	writeZstdFile(t, filepath.Join(webDir, "session.v2.jsonl.zstd"), []byte(zstdLines))

	a.refreshWebUsage("Asia/Shanghai", time.Date(2026, 5, 2, 1, 0, 0, 0, time.UTC))

	raw, err := os.ReadFile(filepath.Join(l.Status(), webUsageStatusFile))
	if err != nil {
		t.Fatal(err)
	}
	sRaw := string(raw)
	for _, forbidden := range []string{"SUPER_SECRET_SHOULD_NOT_LEAK", "SECRET_HEADLESS_PROMPT", "RAW_USER_PROMPT_SECRET", "SECOND_PROMPT", "999"} {
		if strings.Contains(sRaw, forbidden) {
			t.Fatalf("usage.json leaked forbidden string %q: %s", forbidden, sRaw)
		}
	}
	var summary WebUsageSummary
	if err := json.Unmarshal(raw, &summary); err != nil {
		t.Fatal(err)
	}
	if summary.WebUsageStatus != "ready" || summary.Timezone != "Asia/Shanghai" || summary.DefaultModel != "deepseek-reasoner" {
		t.Fatalf("unexpected web summary header: %+v", summary)
	}
	if len(summary.Days) != 2 {
		t.Fatalf("expected 2 timezone-split days, got %+v", summary.Days)
	}
	d1 := summary.Days["2026-05-01"].ByModel["deepseek-chat"]
	if d1.InputTokens != 100 || d1.CacheReadTokens != 50 || d1.CacheWriteTokens != 20 || d1.OutputTokens != 20 || d1.TotalTokens != 190 || d1.Calls != 1 {
		t.Fatalf("day1 counters mismatch: %+v", d1)
	}
	d2 := summary.Days["2026-05-02"].ByModel["deepseek-chat"]
	// inclusive 口径：inputTokens(200) + outputTokens(40) == totalTokens(240)，因此 uncached=200-30-10=160
	if d2.InputTokens != 160 || d2.CacheReadTokens != 30 || d2.CacheWriteTokens != 10 || d2.OutputTokens != 40 || d2.TotalTokens != 240 || d2.Calls != 1 {
		t.Fatalf("day2 counters mismatch: %+v", d2)
	}
}

func TestWebUsageMarksUnknownOnCorruptedSessionLog(t *testing.T) {
	root := t.TempDir()
	l := Layout{Root: root}
	sdir := filepath.Join(l.State(), "home", "sessions", "proj", "bad")
	if err := os.MkdirAll(sdir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sdir, "session.jsonl.zstd"), []byte("not-zstd"), 0o600); err != nil {
		t.Fatal(err)
	}
	summary := collectWebUsage(l.State(), "UTC", nil, time.Now())
	if summary.WebUsageStatus != "unknown" || summary.Error == "" {
		t.Fatalf("expected web_usage_status=unknown on corrupt file, got %+v", summary)
	}
}

func jsonInt(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func writeZstdFile(t *testing.T, path string, data []byte) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zw, err := zstd.NewWriter(f)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := zw.Write(data); err != nil {
		_ = zw.Close()
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
}
