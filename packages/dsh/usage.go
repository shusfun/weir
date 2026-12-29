package dsh

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/klauspost/compress/zstd"
	"gopkg.in/yaml.v3"
)

const (
	headlessSessionsFile = "headless-sessions.json"
	webUsageStatusFile   = "usage.json"
	defaultDSHModel      = "deepseek-flash"
)

// ModelTokenCounters 为单模型聚合约定字段，不含原文与凭据。
// InputTokens 仅统计未命中缓存且不含缓存写入的纯输入，与 CacheReadTokens、CacheWriteTokens、OutputTokens 互不重叠。
type ModelTokenCounters struct {
	InputTokens      int64 `json:"input_tokens"`
	OutputTokens     int64 `json:"output_tokens"`
	TotalTokens      int64 `json:"total_tokens"`
	CacheReadTokens  int64 `json:"cache_read_tokens"`
	CacheWriteTokens int64 `json:"cache_write_tokens"`
	ReasoningTokens  int64 `json:"reasoning_tokens"`
	Calls            int64 `json:"calls"`
}

// WebUsageDay 为按业务时区切分的单日 Web 对话用量聚合。
type WebUsageDay struct {
	Day     string                        `json:"day"`
	ByModel map[string]ModelTokenCounters `json:"by_model"`
}

// WebUsageSummary 是管理进程写入 status/usage.json 的脱敏聚合视图。
type WebUsageSummary struct {
	SchemaVersion  int                    `json:"schema_version"`
	WebUsageStatus string                 `json:"web_usage_status"` // ready / unknown
	Error          string                 `json:"error,omitempty"`
	Timezone       string                 `json:"timezone"`
	DefaultModel   string                 `json:"default_model"`
	UpdatedAt      time.Time              `json:"updated_at"`
	Days           map[string]WebUsageDay `json:"days"`
}

type headlessSessionIndex struct {
	Sessions map[string]time.Time `json:"sessions"`
}

func (a *agent) recordHeadlessSession(sessionID string, now time.Time) {
	if sessionID == "" || a.l.Root == "" {
		return
	}
	a.usageMu.Lock()
	defer a.usageMu.Unlock()
	if err := os.MkdirAll(a.l.State(), 0o700); err != nil {
		return
	}
	path := filepath.Join(a.l.State(), headlessSessionsFile)
	idx := headlessSessionIndex{Sessions: map[string]time.Time{}}
	_ = ReadJSON(path, &idx)
	if idx.Sessions == nil {
		idx.Sessions = map[string]time.Time{}
	}
	cutoff := now.Add(-90 * 24 * time.Hour)
	for id, at := range idx.Sessions {
		if at.Before(cutoff) {
			delete(idx.Sessions, id)
		}
	}
	idx.Sessions[sessionID] = now.UTC()
	b, err := json.Marshal(idx)
	if err != nil { // json-err-tolerated: best-effort local headless session index write; does not affect agent result
		slog.Warn("dsh: marshal headless sessions index failed", "err", err)
		return
	}
	tmp := path + ".tmp"
	if os.WriteFile(tmp, b, 0o600) == nil {
		_ = os.Rename(tmp, path)
	}
}

func (a *agent) loadHeadlessSessions() map[string]bool {
	path := filepath.Join(a.l.State(), headlessSessionsFile)
	var idx headlessSessionIndex
	if ReadJSON(path, &idx) != nil || len(idx.Sessions) == 0 {
		return nil
	}
	out := make(map[string]bool, len(idx.Sessions))
	for id := range idx.Sessions {
		out[id] = true
	}
	return out
}

func (a *agent) refreshWebUsage(tzName string, now time.Time) {
	if a.l.Root == "" {
		return
	}
	a.usageMu.Lock()
	defer a.usageMu.Unlock()
	if _, err := os.Stat(a.l.Status()); err != nil {
		return
	}
	summary := collectWebUsage(a.l.State(), tzName, a.loadHeadlessSessions(), now)
	_ = WriteShared(filepath.Join(a.l.Status(), webUsageStatusFile), summary)
}

func resolveTimezone(tzName string) (*time.Location, string) {
	tzName = strings.TrimSpace(tzName)
	if tzName == "" || tzName == "Local" {
		return time.UTC, "UTC"
	}
	loc, err := time.LoadLocation(tzName)
	if err != nil {
		return time.UTC, "UTC"
	}
	return loc, tzName
}

// ReadDefaultWebModel 读取 Web profile 生效的默认模型，只提取模型 ID，不读取任何凭据。
func ReadDefaultWebModel(stateDir string) string {
	for _, name := range []string{"cordis.patch.yml", "cordis.yml"} {
		path := filepath.Join(stateDir, "home", "profiles", "web", name)
		b, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		if model := parseDefaultModelYAML(b); model != "" {
			return model
		}
	}
	return defaultDSHModel
}

func parseDefaultModelYAML(b []byte) string {
	var doc yaml.Node
	if yaml.Unmarshal(b, &doc) != nil || len(doc.Content) == 0 {
		return ""
	}
	return findDefaultModelNode(doc.Content[0])
}

func findDefaultModelNode(n *yaml.Node) string {
	if n == nil {
		return ""
	}
	var last string
	switch n.Kind {
	case yaml.SequenceNode:
		for _, item := range n.Content {
			if m := findDefaultModelNode(item); m != "" {
				last = m
			}
		}
	case yaml.MappingNode:
		var id string
		var cfg *yaml.Node
		for i := 0; i+1 < len(n.Content); i += 2 {
			k, v := n.Content[i], n.Content[i+1]
			switch k.Value {
			case "id":
				if v.Kind == yaml.ScalarNode {
					id = v.Value
				}
			case "config":
				cfg = v
			case "insert":
				if m := findDefaultModelNode(v); m != "" {
					last = m
				}
			}
		}
		if id == "agent-default-model" && cfg != nil && cfg.Kind == yaml.MappingNode {
			for i := 0; i+1 < len(cfg.Content); i += 2 {
				if cfg.Content[i].Value == "model" && cfg.Content[i+1].Kind == yaml.ScalarNode && cfg.Content[i+1].Value != "" {
					last = strings.TrimSpace(cfg.Content[i+1].Value)
				}
			}
		}
	}
	return last
}

// collectWebUsage 汇总 $DSH_HOME/sessions 下除 headless 外的所有 Web 会话用量。
func collectWebUsage(stateDir, tzName string, headless map[string]bool, now time.Time) WebUsageSummary {
	loc, effectiveTZ := resolveTimezone(tzName)
	defaultModel := ReadDefaultWebModel(stateDir)
	summary := WebUsageSummary{
		SchemaVersion:  1,
		WebUsageStatus: "ready",
		Timezone:       effectiveTZ,
		DefaultModel:   defaultModel,
		UpdatedAt:      now.UTC(),
		Days:           map[string]WebUsageDay{},
	}
	sessionsRoot := filepath.Join(stateDir, "home", "sessions")
	projects, err := os.ReadDir(sessionsRoot)
	if errors.Is(err, os.ErrNotExist) {
		return summary
	}
	if err != nil {
		summary.WebUsageStatus = "unknown"
		summary.Error = "读取会话目录失败"
		return summary
	}
	for _, proj := range projects {
		if !proj.IsDir() {
			continue
		}
		projDir := filepath.Join(sessionsRoot, proj.Name())
		sessionDirs, err := os.ReadDir(projDir)
		if err != nil {
			summary.WebUsageStatus = "unknown"
			summary.Error = "读取项目会话目录失败"
			return summary
		}
		for _, sdir := range sessionDirs {
			if !sdir.IsDir() {
				continue
			}
			fullDir := filepath.Join(projDir, sdir.Name())
			logFile, compressed, err := latestGenerationLogFile(fullDir)
			if err != nil {
				summary.WebUsageStatus = "unknown"
				summary.Error = "读取会话日志列表失败"
				return summary
			}
			if logFile == "" {
				continue
			}
			if err := accumulateSessionFile(logFile, compressed, loc, defaultModel, headless, summary.Days); err != nil {
				summary.WebUsageStatus = "unknown"
				summary.Error = "解析会话用量失败"
				return summary
			}
		}
	}
	return summary
}

func latestGenerationLogFile(dir string) (path string, compressed bool, err error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", false, err
	}
	bestVer := -1
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		ver, isZstd, ok := parseGenerationLogName(e.Name())
		if !ok {
			continue
		}
		if ver > bestVer {
			bestVer = ver
			path = filepath.Join(dir, e.Name())
			compressed = isZstd
		}
	}
	return path, compressed, nil
}

func parseGenerationLogName(name string) (version int, compressed, ok bool) {
	base := name
	if strings.HasSuffix(base, ".zstd") {
		compressed = true
		base = strings.TrimSuffix(base, ".zstd")
	}
	if !strings.HasSuffix(base, ".jsonl") {
		return 0, false, false
	}
	stem := strings.TrimSuffix(base, ".jsonl")
	if stem == "session" {
		return 0, compressed, true
	}
	verStr, hasPrefix := strings.CutPrefix(stem, "session.v")
	if !hasPrefix || verStr == "" || strings.HasPrefix(verStr, "0") {
		return 0, false, false
	}
	n, err := strconv.Atoi(verStr)
	if err != nil || n < 1 {
		return 0, false, false
	}
	return n, compressed, true
}

type sessionLine struct {
	Type      string `json:"type"`
	ID        string `json:"id"`
	CreatedAt int64  `json:"createdAt"`
	Time      int64  `json:"time"`
	Data      struct {
		Usage   *rawStepUsage `json:"usage"`
		Message *struct {
			Source struct {
				Model string `json:"model"`
			} `json:"source"`
		} `json:"message"`
		Stream []struct {
			Type  string `json:"type"`
			Chunk *struct {
				Type  string        `json:"type"`
				Usage *rawStepUsage `json:"usage"`
			} `json:"chunk"`
		} `json:"stream"`
	} `json:"data"`
}

func streamTailUsage(stream []struct {
	Type  string `json:"type"`
	Chunk *struct {
		Type  string        `json:"type"`
		Usage *rawStepUsage `json:"usage"`
	} `json:"chunk"`
}) *rawStepUsage {
	var last *rawStepUsage
	for _, rec := range stream {
		if rec.Type == "chunk" && rec.Chunk != nil && rec.Chunk.Type == "usage" && rec.Chunk.Usage != nil {
			last = rec.Chunk.Usage
		}
	}
	return last
}

func accumulateSessionFile(path string, compressed bool, loc *time.Location, defaultModel string, headless map[string]bool, days map[string]WebUsageDay) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	var r io.Reader = f
	if compressed {
		zr, err := zstd.NewReader(f)
		if err != nil {
			return err
		}
		defer zr.Close()
		r = zr
	}
	br := bufio.NewReaderSize(r, 64<<10)
	firstLine := true
	sessionModel := defaultModel
	var fallbackAt int64
	for {
		line, readErr := br.ReadBytes('\n')
		if len(line) > 0 {
			trimmed := strings.TrimSpace(string(line))
			if trimmed != "" {
				var ev sessionLine
				if err := json.Unmarshal([]byte(trimmed), &ev); err != nil {
					return err
				}
				if firstLine {
					firstLine = false
					if ev.Type != "session" || ev.ID == "" {
						return errors.New("invalid session header")
					}
					if headless[ev.ID] {
						return nil
					}
					fallbackAt = ev.CreatedAt
					continue
				}
				switch ev.Type {
				case "assistant/message":
					if ev.Data.Message != nil && strings.TrimSpace(ev.Data.Message.Source.Model) != "" {
						sessionModel = strings.TrimSpace(ev.Data.Message.Source.Model)
					}
					u := ev.Data.Usage
					if u == nil {
						u = streamTailUsage(ev.Data.Stream)
					}
					if err := addSessionUsageEvent(ev.Time, fallbackAt, sessionModel, u, loc, days); err != nil {
						return err
					}
				case "assistant/attempt":
					u := streamTailUsage(ev.Data.Stream)
					if err := addSessionUsageEvent(ev.Time, fallbackAt, sessionModel, u, loc, days); err != nil {
						return err
					}
				}
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return readErr
		}
	}
	if firstLine {
		return errors.New("empty session log")
	}
	return nil
}

func addSessionUsageEvent(eventTimeMs, fallbackMs int64, model string, raw *rawStepUsage, loc *time.Location, days map[string]WebUsageDay) error {
	if raw == nil {
		return nil
	}
	if raw.InputTokens == nil || raw.OutputTokens == nil || *raw.InputTokens < 0 || *raw.OutputTokens < 0 {
		return errors.New("incomplete usage sample in session log")
	}
	if model == "" {
		model = defaultDSHModel
	}
	ms := eventTimeMs
	if ms <= 0 {
		ms = fallbackMs
	}
	var ts time.Time
	if ms > 0 {
		ts = time.UnixMilli(ms).In(loc)
	} else {
		ts = time.Now().In(loc)
	}
	dayKey := ts.Format("2006-01-02")
	u := Usage{
		InputTokens:  *raw.InputTokens,
		OutputTokens: *raw.OutputTokens,
	}
	if raw.TotalTokens != nil && *raw.TotalTokens >= 0 {
		u.TotalTokens = *raw.TotalTokens
	}
	if raw.CacheReadTokens != nil && *raw.CacheReadTokens >= 0 {
		u.CacheReadTokens = *raw.CacheReadTokens
	}
	if raw.CacheWriteTokens != nil && *raw.CacheWriteTokens >= 0 {
		u.CacheWriteTokens = *raw.CacheWriteTokens
	}
	if raw.ReasoningTokens != nil && *raw.ReasoningTokens >= 0 {
		u.ReasoningTokens = *raw.ReasoningTokens
	}
	day := days[dayKey]
	if day.Day == "" {
		day.Day = dayKey
	}
	if day.ByModel == nil {
		day.ByModel = map[string]ModelTokenCounters{}
	}
	c := day.ByModel[model]
	c.InputTokens += u.UncachedInputTokens()
	c.OutputTokens += u.OutputTokens
	c.TotalTokens += u.EffectiveTotalTokens()
	c.CacheReadTokens += u.CacheReadTokens
	c.CacheWriteTokens += u.CacheWriteTokens
	c.ReasoningTokens += u.ReasoningTokens
	c.Calls++
	day.ByModel[model] = c
	days[dayKey] = day
	return nil
}

func findHeadlessSessionModel(stateDir, sessionID string) string {
	if sessionID == "" {
		return ""
	}
	sessionsRoot := filepath.Join(stateDir, "home", "sessions")
	projects, err := os.ReadDir(sessionsRoot)
	if err != nil {
		return ""
	}
	for _, proj := range projects {
		if !proj.IsDir() {
			continue
		}
		sdirs, err := os.ReadDir(filepath.Join(sessionsRoot, proj.Name()))
		if err != nil {
			continue
		}
		for _, sd := range sdirs {
			if !sd.IsDir() {
				continue
			}
			logFile, compressed, err := latestGenerationLogFile(filepath.Join(sessionsRoot, proj.Name(), sd.Name()))
			if err != nil || logFile == "" {
				continue
			}
			id, model, err := readSessionHeaderAndLastModel(logFile, compressed)
			if err == nil && id == sessionID && model != "" {
				return model
			}
		}
	}
	return ""
}

func readSessionHeaderAndLastModel(path string, compressed bool) (sessionID, model string, err error) {
	f, err := os.Open(path)
	if err != nil {
		return "", "", err
	}
	defer f.Close()
	var r io.Reader = f
	if compressed {
		zr, err := zstd.NewReader(f)
		if err != nil {
			return "", "", err
		}
		defer zr.Close()
		r = zr
	}
	br := bufio.NewReaderSize(r, 64<<10)
	first := true
	for {
		line, readErr := br.ReadBytes('\n')
		if len(line) > 0 {
			trimmed := strings.TrimSpace(string(line))
			if trimmed != "" {
				var ev sessionLine
				if jsonErr := json.Unmarshal([]byte(trimmed), &ev); jsonErr != nil {
					return "", "", jsonErr
				}
				if first {
					first = false
					if ev.Type != "session" || ev.ID == "" {
						return "", "", fmt.Errorf("invalid header")
					}
					sessionID = ev.ID
				} else if ev.Type == "assistant/message" && ev.Data.Message != nil && strings.TrimSpace(ev.Data.Message.Source.Model) != "" {
					model = strings.TrimSpace(ev.Data.Message.Source.Model)
				}
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return "", "", readErr
		}
	}
	return sessionID, model, nil
}
