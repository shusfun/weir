package center

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/publiclayers"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/setting"
	"github.com/shusfun/weir/internal/store/ent/user"
	"github.com/shusfun/weir/packages/contracts"
)

const (
	publicLayersSettingKey = "public-layers"

	publicLayerFetchDirect = "direct"
	publicLayerFetchGate   = "gate"
)

// PublicLayersSettings stores the persisted configuration under Setting key "public-layers".
type PublicLayersSettings struct {
	Enabled          bool            `json:"enabled"`
	Layers           map[string]bool `json:"layers"`
	FetchMode        string          `json:"fetch_mode"`
	FetchGateID      int             `json:"fetch_gate_id"`
	FetchGateDeleted bool            `json:"fetch_gate_deleted,omitempty"`
	RadarTokenEnc    string          `json:"radar_token_enc,omitempty"`
}

func defaultPublicLayersSettings() PublicLayersSettings {
	return PublicLayersSettings{
		Enabled:   true,
		Layers:    publiclayers.DefaultLayerStates(),
		FetchMode: publicLayerFetchDirect,
	}
}

func normalizePublicLayersSettings(cfg PublicLayersSettings) PublicLayersSettings {
	if cfg.Layers == nil {
		cfg.Layers = publiclayers.DefaultLayerStates()
	} else {
		defaults := publiclayers.DefaultLayerStates()
		for id, def := range defaults {
			if _, ok := cfg.Layers[id]; !ok {
				cfg.Layers[id] = def
			}
		}
	}
	if cfg.FetchMode == "" {
		cfg.FetchMode = publicLayerFetchDirect
	}
	if cfg.FetchMode == publicLayerFetchDirect {
		cfg.FetchGateID = 0
		cfg.FetchGateDeleted = false
	}
	return cfg
}

func parsePublicLayersSettingRow(row *ent.Setting) (PublicLayersSettings, error) {
	cfg := defaultPublicLayersSettings()
	if row == nil || len(row.Value) == 0 {
		return cfg, nil
	}
	raw, err := json.Marshal(row.Value)
	if err != nil {
		return cfg, err
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return cfg, err
	}
	return normalizePublicLayersSettings(cfg), nil
}

func (s *Server) readPublicLayersSettings(ctx context.Context) (PublicLayersSettings, error) {
	row, err := s.Store.Ent.Setting.Query().Where(setting.KeyEQ(publicLayersSettingKey)).Only(ctx)
	if ent.IsNotFound(err) {
		return defaultPublicLayersSettings(), nil
	}
	if err != nil {
		return defaultPublicLayersSettings(), err
	}
	return parsePublicLayersSettingRow(row)
}

func (s *Server) savePublicLayersSettings(ctx context.Context, cfg PublicLayersSettings) error {
	cfg = normalizePublicLayersSettings(cfg)
	raw, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	var value map[string]any
	if err := json.Unmarshal(raw, &value); err != nil {
		return err
	}
	return s.Store.Ent.Setting.Create().
		SetKey(publicLayersSettingKey).
		SetValue(value).
		OnConflictColumns(setting.FieldKey).
		UpdateNewValues().
		Exec(ctx)
}

func (cfg PublicLayersSettings) layerEnabled(id string) bool {
	if !cfg.Enabled {
		return false
	}
	spec, ok := publiclayers.Lookup(id)
	if !ok {
		return false
	}
	if spec.Builtin {
		return true
	}
	enabled, exists := cfg.Layers[id]
	if !exists {
		return spec.DefaultEnabled
	}
	return enabled
}

func (cfg PublicLayersSettings) fetchGateDeletedState() bool {
	return cfg.FetchMode == publicLayerFetchGate && (cfg.FetchGateDeleted || cfg.FetchGateID <= 0)
}

type publicLayerCacheEntry struct {
	json      []byte
	meta      publiclayers.Meta
	hasData   bool
	touchedAt time.Time
}

type publicLayersRuntime struct {
	initMu   sync.Mutex
	ctx      context.Context
	cancel   context.CancelFunc
	stopping bool
	wg       sync.WaitGroup
	sem      chan struct{}
	mu       sync.RWMutex
	loaded   bool
	cache    map[string]*publicLayerCacheEntry
	memBytes int64
	inFlight map[string]bool
}

func (s *Server) initPublicLayersRuntime() {
	r := &s.publicLayers
	r.initMu.Lock()
	defer r.initMu.Unlock()
	if r.ctx == nil && !r.stopping {
		r.ctx, r.cancel = context.WithCancel(context.Background())
	}
	if r.sem == nil {
		r.sem = make(chan struct{}, 1)
	}
	r.mu.Lock()
	if r.cache == nil {
		r.cache = make(map[string]*publicLayerCacheEntry)
	}
	if r.inFlight == nil {
		r.inFlight = make(map[string]bool)
	}
	r.mu.Unlock()
}

func (s *Server) stopPublicLayers() {
	r := &s.publicLayers
	r.initMu.Lock()
	r.stopping = true
	cancel := r.cancel
	r.initMu.Unlock()
	if cancel != nil {
		cancel()
	}
	r.wg.Wait()
}

func (s *Server) publicLayersDir() string {
	return filepath.Join(s.dataDir(), "public-layers")
}

func (s *Server) ensurePublicLayersLoaded() {
	s.initPublicLayersRuntime()
	r := &s.publicLayers
	r.mu.RLock()
	loaded := r.loaded
	r.mu.RUnlock()
	if loaded {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.loaded {
		return
	}
	dir := s.publicLayersDir()
	for _, spec := range publiclayers.Catalog() {
		if spec.Builtin {
			continue
		}
		body, meta, err := publiclayers.ReadSnapshot(dir, spec.ID)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				slog.Warn("public_layer.load_failed", "layer", spec.ID, "error", redact(err.Error()))
			}
			continue
		}
		s.storePublicLayerCacheLocked(spec.ID, body, meta, true)
	}
	r.loaded = true
}

func (s *Server) storePublicLayerCacheLocked(id string, body []byte, meta publiclayers.Meta, hasData bool) {
	r := &s.publicLayers
	if old, ok := r.cache[id]; ok {
		r.memBytes -= int64(len(old.json))
		delete(r.cache, id)
	}
	if hasData && len(body) > publiclayers.MaxSnapshotBytes {
		hasData = false
		body = nil
	}
	// Evict least-recently-touched cached payloads so memory stays strictly bounded at 8 MiB.
	for hasData && r.memBytes+int64(len(body)) > publiclayers.MaxMemoryBytes {
		var victimID string
		var victimAt time.Time
		for k, v := range r.cache {
			if !v.hasData || len(v.json) == 0 {
				continue
			}
			if victimID == "" || v.touchedAt.Before(victimAt) {
				victimID = k
				victimAt = v.touchedAt
			}
		}
		if victimID == "" {
			break
		}
		victim := r.cache[victimID]
		r.memBytes -= int64(len(victim.json))
		victim.json = nil
		victim.hasData = false
	}
	entry := &publicLayerCacheEntry{
		json:      body,
		meta:      meta,
		hasData:   hasData && len(body) > 0,
		touchedAt: time.Now().UTC(),
	}
	r.cache[id] = entry
	if entry.hasData {
		r.memBytes += int64(len(entry.json))
	}
}

func (s *Server) getPublicLayerEntry(id string) (*publicLayerCacheEntry, bool) {
	s.ensurePublicLayersLoaded()
	r := &s.publicLayers
	r.mu.Lock()
	entry, ok := r.cache[id]
	if !ok {
		r.mu.Unlock()
		return nil, false
	}
	if entry.hasData {
		entry.touchedAt = time.Now().UTC()
	}
	copied := *entry
	r.mu.Unlock()
	if copied.hasData {
		return &copied, true
	}
	// Re-hydrate from disk if evicted by memory cap.
	body, meta, err := publiclayers.ReadSnapshot(s.publicLayersDir(), id)
	if err != nil {
		return &copied, true
	}
	r.mu.Lock()
	// Preserve fresher in-memory metadata (e.g. checkedAt/lastError).
	if cur, ok := r.cache[id]; ok {
		meta = cur.meta
	}
	s.storePublicLayerCacheLocked(id, body, meta, true)
	out := *r.cache[id]
	r.mu.Unlock()
	return &out, true
}

func (s *Server) publicLayerFetcher() publiclayers.Fetcher {
	return publiclayers.Fetcher{
		HTTP:      s.publicLayersHTTP,
		Endpoints: s.publicLayersEndpoints,
	}
}

func (s *Server) publicLayerRoutes(auth, admin *gin.RouterGroup) {
	auth.GET("/public-layers", s.listPublicLayers)
	auth.GET("/public-layers/:id", s.getPublicLayerData)

	admin.GET("/settings/public-layers", s.getPublicLayersSettings)
	admin.PUT("/settings/public-layers", s.putPublicLayersSettings)
	admin.POST("/public-layers/:id/refresh", s.refreshPublicLayer)
}

func (s *Server) scheduleDuePublicLayers(parentCtx context.Context, now time.Time) {
	if s == nil {
		return
	}
	if _, ready := s.storeSnapshot(); !ready {
		return
	}
	s.initPublicLayersRuntime()
	s.ensurePublicLayersLoaded()

	readCtx, cancel := context.WithTimeout(parentCtx, 5*time.Second)
	cfg, err := s.readPublicLayersSettings(readCtx)
	cancel()
	if err != nil || !cfg.Enabled {
		return
	}
	if cfg.fetchGateDeletedState() {
		return
	}

	var dueID string
	for _, spec := range publiclayers.Catalog() {
		if spec.Builtin || !cfg.layerEnabled(spec.ID) {
			continue
		}
		if spec.RequiresToken && cfg.RadarTokenEnc == "" {
			continue
		}
		if cfg.FetchMode == publicLayerFetchGate && !spec.AllowGateFetch {
			continue
		}
		if s.publicLayerDue(spec, now) {
			dueID = spec.ID
			break
		}
	}
	if dueID == "" {
		return
	}

	r := &s.publicLayers
	select {
	case r.sem <- struct{}{}:
	default:
		return
	}
	r.mu.Lock()
	if r.inFlight[dueID] {
		r.mu.Unlock()
		<-r.sem
		return
	}
	r.inFlight[dueID] = true
	r.mu.Unlock()

	r.initMu.Lock()
	bgCtx := r.ctx
	if r.stopping || bgCtx == nil || bgCtx.Err() != nil {
		r.initMu.Unlock()
		r.mu.Lock()
		delete(r.inFlight, dueID)
		r.mu.Unlock()
		<-r.sem
		return
	}
	r.wg.Add(1)
	r.initMu.Unlock()

	go func(layerID string) {
		defer r.wg.Done()
		defer func() {
			r.mu.Lock()
			delete(r.inFlight, layerID)
			r.mu.Unlock()
			<-r.sem
		}()
		_, _ = s.refreshOnePublicLayer(bgCtx, layerID, time.Now().UTC(), false)
	}(dueID)
}

func (s *Server) publicLayerDue(spec publiclayers.LayerSpec, now time.Time) bool {
	if spec.Builtin || spec.TTL <= 0 {
		return false
	}
	r := &s.publicLayers
	r.mu.RLock()
	entry, ok := r.cache[spec.ID]
	inFlight := r.inFlight[spec.ID]
	r.mu.RUnlock()
	if inFlight {
		return false
	}
	if !ok {
		return true
	}
	if entry.meta.NextAttemptAt != nil && now.Before(*entry.meta.NextAttemptAt) {
		return false
	}
	if !entry.meta.CheckedAt.IsZero() && now.Sub(entry.meta.CheckedAt) < spec.TTL {
		return false
	}
	return true
}

func (s *Server) refreshOnePublicLayer(ctx context.Context, id string, now time.Time, force bool) (publiclayers.Meta, error) {
	spec, ok := publiclayers.Lookup(id)
	if !ok {
		return publiclayers.Meta{}, publiclayers.ErrUnknownLayer
	}
	if spec.Builtin {
		return publiclayers.Meta{}, publiclayers.ErrBuiltinLayer
	}

	var resultMeta publiclayers.Meta
	var fetchErr error
	lockKey := "public-layer:" + id
	acquired, err := s.Store.Lock.TryDo(ctx, lockKey, 0, func(lockCtx context.Context) error {
		cfg, err := s.readPublicLayersSettings(lockCtx)
		if err != nil {
			fetchErr = err
			return err
		}
		if !cfg.Enabled || !cfg.layerEnabled(id) {
			fetchErr = errors.New("public_layer_disabled")
			return fetchErr
		}
		if cfg.fetchGateDeletedState() {
			fetchErr = errors.New("fetch_gate_deleted")
			s.recordPublicLayerFailure(id, now, "fetch_gate_deleted", "代拉 VPS 已删除，请重新选择代拉 VPS 或切回中心直连")
			return fetchErr
		}
		if cfg.FetchMode == publicLayerFetchGate && !spec.AllowGateFetch {
			fetchErr = publiclayers.ErrRadarGateUnsupported
			s.recordPublicLayerFailure(id, now, "radar_gate_unsupported", "Cloudflare Radar 不允许经 VPS 代拉（Token 仅限中心直连使用）")
			return fetchErr
		}

		s.ensurePublicLayersLoaded()
		r := &s.publicLayers
		r.mu.RLock()
		prevEntry := r.cache[id]
		var prevMeta publiclayers.Meta
		var hasPrev bool
		if prevEntry != nil {
			prevMeta = prevEntry.meta
			hasPrev = prevEntry.hasData || prevMeta.SHA256 != ""
		}
		r.mu.RUnlock()

		if !force && hasPrev {
			if prevMeta.NextAttemptAt != nil && now.Before(*prevMeta.NextAttemptAt) {
				resultMeta = prevMeta
				return nil
			}
			if !prevMeta.CheckedAt.IsZero() && now.Sub(prevMeta.CheckedAt) < spec.TTL {
				resultMeta = prevMeta
				return nil
			}
		}

		mode := cfg.FetchMode
		finish := operationStage(lockCtx, "public_layer.fetch", "layer", id, "mode", mode)
		defer func() { finish(fetchErr) }()

		req := publiclayers.FetchRequest{
			Layer:    id,
			Now:      now,
			GateMode: mode == publicLayerFetchGate,
		}
		if hasPrev && mode == publicLayerFetchDirect {
			if prevMeta.UpstreamETag != "" {
				req.IfNoneMatch = prevMeta.UpstreamETag
			}
			if prevMeta.LastModified != "" {
				req.IfModifiedSince = prevMeta.LastModified
			}
		}
		if id == publiclayers.LayerRadar {
			if cfg.RadarTokenEnc == "" {
				fetchErr = publiclayers.ErrRadarTokenMissing
				s.recordPublicLayerFailure(id, now, "token_missing", "未配置 Cloudflare Radar Token")
				logPublicLayerFailure(lockCtx, id, mode, "token_missing", "未配置 Cloudflare Radar Token")
				return fetchErr
			}
			tok, decErr := s.Crypto.Decrypt(cfg.RadarTokenEnc)
			if decErr != nil || strings.TrimSpace(tok) == "" {
				fetchErr = publiclayers.ErrRadarTokenMissing
				s.recordPublicLayerFailure(id, now, "token_invalid", "Cloudflare Radar Token 解密失败，请重新保存")
				logPublicLayerFailure(lockCtx, id, mode, "token_invalid", "Cloudflare Radar Token 解密失败，请重新保存")
				return fetchErr
			}
			req.RadarToken = strings.TrimSpace(tok)
		}
		if req.GateMode {
			gateID := cfg.FetchGateID
			req.GateFetch = func(gCtx context.Context, rawURL string, maxBytes int64) ([]byte, error) {
				return s.fetchPublicLayerViaGate(gCtx, gateID, rawURL, maxBytes)
			}
		}

		res, err := s.publicLayerFetcher().Fetch(lockCtx, req)
		if err != nil {
			fetchErr = err
			code := publiclayers.ErrorCode(err)
			if err.Error() == "public_layer_fetch_gate_offline" || err.Error() == "public_layer_fetch_gate_unsupported" {
				code = err.Error()
			}
			msg := redact(err.Error())
			resultMeta = s.recordPublicLayerFailure(id, now, code, msg)
			logCode := publicLayerLogCode(err, code)
			logPublicLayerFailure(lockCtx, id, mode, logCode, msg)
			return err
		}

		if res.NotModified {
			// Zero disk writes when upstream confirms content is unchanged.
			r.mu.Lock()
			if cur, ok := r.cache[id]; ok {
				cur.meta.CheckedAt = now
				cur.meta.Failures = 0
				cur.meta.NextAttemptAt = nil
				cur.meta.LastError = ""
				cur.meta.LastErrorCode = ""
				if res.UpstreamETag != "" {
					cur.meta.UpstreamETag = res.UpstreamETag
				}
				if res.LastModified != "" {
					cur.meta.LastModified = res.LastModified
				}
				cur.touchedAt = now
				resultMeta = cur.meta
			}
			r.mu.Unlock()
			return nil
		}

		shaHex, etag := publiclayers.ContentETag(res.JSON)
		sameContent := hasPrev && ((prevMeta.ContentSHA256 != "" && res.ContentSHA256 != "" && prevMeta.ContentSHA256 == res.ContentSHA256) || prevMeta.SHA256 == shaHex)
		if sameContent {
			// Content SHA-256 unchanged: update checkedAt in memory only (zero disk writes).
			r.mu.Lock()
			if cur, ok := r.cache[id]; ok {
				cur.meta.CheckedAt = now
				cur.meta.Failures = 0
				cur.meta.NextAttemptAt = nil
				cur.meta.LastError = ""
				cur.meta.LastErrorCode = ""
				if res.UpstreamETag != "" {
					cur.meta.UpstreamETag = res.UpstreamETag
				}
				if res.LastModified != "" {
					cur.meta.LastModified = res.LastModified
				}
				cur.touchedAt = now
				resultMeta = cur.meta
			}
			r.mu.Unlock()
			return nil
		}

		newMeta := publiclayers.Meta{
			Layer:         id,
			Schema:        publiclayers.SchemaVersion,
			UpdatedAt:     now,
			CheckedAt:     now,
			SHA256:        shaHex,
			ContentSHA256: res.ContentSHA256,
			ETag:          etag,
			UpstreamETag:  res.UpstreamETag,
			LastModified:  res.LastModified,
			Size:          len(res.JSON),
			Partial:       res.Snapshot.Partial,
			Truncated:     res.Snapshot.Truncated,
		}
		if err := publiclayers.WriteSnapshot(s.publicLayersDir(), id, res.JSON, newMeta); err != nil {
			fetchErr = err
			code := publiclayers.ErrorCode(err)
			msg := redact(err.Error())
			resultMeta = s.recordPublicLayerFailure(id, now, code, msg)
			logPublicLayerFailure(lockCtx, id, mode, publicLayerLogCode(err, code), msg)
			return err
		}

		r.mu.Lock()
		s.storePublicLayerCacheLocked(id, res.JSON, newMeta, true)
		r.mu.Unlock()
		resultMeta = newMeta
		return nil
	})
	if !acquired && err == nil {
		if entry, ok := s.getPublicLayerEntry(id); ok {
			return entry.meta, nil
		}
		return resultMeta, nil
	}
	if err != nil && fetchErr == nil {
		fetchErr = err
	}
	return resultMeta, fetchErr
}

func (s *Server) recordPublicLayerFailure(id string, now time.Time, code, safeMsg string) publiclayers.Meta {
	r := &s.publicLayers
	r.mu.Lock()
	defer r.mu.Unlock()
	cur, ok := r.cache[id]
	if !ok {
		cur = &publicLayerCacheEntry{meta: publiclayers.Meta{Layer: id, Schema: publiclayers.SchemaVersion}}
		r.cache[id] = cur
	}
	hadErr := ok && cur.meta.LastErrorCode != ""
	prevCode := cur.meta.LastErrorCode
	prevErr := cur.meta.LastError
	cur.meta.CheckedAt = now
	cur.meta.Failures++
	cur.meta.LastErrorCode = code
	cur.meta.LastError = safeMsg
	next := now.Add(publiclayers.RetryDelay(cur.meta.Failures))
	cur.meta.NextAttemptAt = &next
	cur.touchedAt = now

	// Persist only the sidecar metadata when a snapshot exists on disk so the
	// old snapshot file is never overwritten (ADR 0008), and skip redundant writes
	// when the failure code and message have not changed.
	if (cur.hasData || cur.meta.SHA256 != "") && (!hadErr || prevCode != code || prevErr != safeMsg) {
		if metaPath, err := publiclayers.MetaPath(s.publicLayersDir(), id); err == nil {
			if raw, mErr := json.Marshal(cur.meta); mErr == nil {
				_ = publiclayers.WriteAtomic(metaPath, raw)
			}
		}
	}
	return cur.meta
}

func publicLayerLogCode(err error, fallback string) string {
	switch {
	case errors.Is(err, publiclayers.ErrUpstreamStatus):
		return "upstream_status"
	case errors.Is(err, publiclayers.ErrInvalidResponse):
		return "decode"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	}
	if err != nil {
		raw := err.Error()
		switch {
		case strings.Contains(raw, "public_address_private"):
			return "public_address_private"
		case strings.Contains(raw, "public_address_unresolvable"):
			return "public_address_unresolvable"
		}
	}
	if fallback != "" && fallback != "source_unavailable" {
		return fallback
	}
	return "source_unavailable"
}

func logPublicLayerFailure(ctx context.Context, layer, mode, code, safeMsg string) {
	reason := strings.ReplaceAll(strings.ReplaceAll(redact(safeMsg), "\r", " "), "\n", " ")
	runes := []rune(strings.TrimSpace(reason))
	if len(runes) > 180 {
		reason = string(runes[:180]) + "…"
	} else {
		reason = string(runes)
	}
	slog.WarnContext(ctx, "public_layer.fetch_failed",
		"trace", taskTrace(ctx),
		"layer", layer,
		"mode", mode,
		"code", code,
		"reason", reason,
	)
}

func (s *Server) fetchPublicLayerViaGate(ctx context.Context, gateID int, rawURL string, maxBytes int64) ([]byte, error) {
	if gateID <= 0 {
		return nil, errors.New("fetch_gate_deleted")
	}
	g, err := s.Store.Ent.Gate.Get(ctx, gateID)
	if err != nil || g.Status != gate.StatusActive || !gateOnline(g) {
		return nil, errors.New("public_layer_fetch_gate_offline")
	}
	supported, err := s.gateSupportsTask(ctx, g, contracts.TaskSubscriptionFetch)
	if err != nil || !supported {
		return nil, errors.New("public_layer_fetch_gate_unsupported")
	}
	if maxBytes > publiclayers.MaxGateFetchBytes {
		maxBytes = publiclayers.MaxGateFetchBytes
	}
	raw, _, err := s.dispatchWorkerTask(
		ctx,
		contracts.TaskSubscriptionFetch,
		contracts.SubscriptionFetchTask{
			Credentials: contracts.FetchSecrets{URL: rawURL},
			UserAgent:   publiclayers.UserAgent,
			MaxBytes:    maxBytes,
		},
		contracts.TaskRequirements{TargetGateID: gateID},
		[]int{gateID},
	)
	if err != nil {
		return nil, err
	}
	var res contracts.SubscriptionFetchResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, err
	}
	if int64(len(res.Body)) > maxBytes {
		return nil, publiclayers.ErrInvalidResponse
	}
	return res.Body, nil
}

type publicLayerView struct {
	ID               string     `json:"id"`
	Enabled          bool       `json:"enabled"`
	Status           string     `json:"status"`
	UpdatedAt        *time.Time `json:"updated_at"`
	CheckedAt        *time.Time `json:"checked_at"`
	Attribution      string     `json:"attribution"`
	License          string     `json:"license"`
	LicenseURL       string     `json:"license_url"`
	LowCoverageTests []string   `json:"low_coverage_tests,omitempty"`
	Partial          bool       `json:"partial,omitempty"`
	Truncated        bool       `json:"truncated,omitempty"`
	ReasonCode       string     `json:"reason_code,omitempty"`
	LastError        string     `json:"last_error,omitempty"`
}

func (s *Server) buildPublicLayerView(spec publiclayers.LayerSpec, cfg PublicLayersSettings, isAdmin bool) publicLayerView {
	view := publicLayerView{
		ID:               spec.ID,
		Enabled:          cfg.layerEnabled(spec.ID),
		Attribution:      spec.Attribution,
		License:          spec.License,
		LicenseURL:       spec.LicenseURL,
		LowCoverageTests: spec.LowCoverageTests,
	}
	if spec.Builtin {
		view.Enabled = true
		view.Status = "builtin"
		return view
	}
	if !cfg.Enabled || !view.Enabled {
		view.Status = "disabled"
		view.ReasonCode = "disabled"
		return view
	}
	entry, ok := s.getPublicLayerEntry(spec.ID)
	hasSnapshot := ok && (entry.hasData || entry.meta.SHA256 != "")
	if ok {
		if !entry.meta.UpdatedAt.IsZero() {
			t := entry.meta.UpdatedAt
			view.UpdatedAt = &t
		}
		if !entry.meta.CheckedAt.IsZero() {
			t := entry.meta.CheckedAt
			view.CheckedAt = &t
		}
		view.Partial = entry.meta.Partial
		view.Truncated = entry.meta.Truncated
	}

	// Configuration-level blockers take priority in status reporting.
	if cfg.fetchGateDeletedState() {
		if hasSnapshot {
			view.Status = "stale"
		} else {
			view.Status = "error"
		}
		view.ReasonCode = "fetch_gate_deleted"
		if isAdmin {
			view.LastError = "代拉 VPS 已删除"
		}
		return view
	}
	if spec.RequiresToken && cfg.RadarTokenEnc == "" {
		view.Status = "error"
		view.ReasonCode = "token_missing"
		if isAdmin {
			view.LastError = "未配置 Cloudflare Radar Token"
		}
		return view
	}
	if cfg.FetchMode == publicLayerFetchGate && !spec.AllowGateFetch {
		if hasSnapshot {
			view.Status = "stale"
		} else {
			view.Status = "error"
		}
		view.ReasonCode = "radar_gate_unsupported"
		if isAdmin {
			view.LastError = "Cloudflare Radar 不允许经 VPS 代拉"
		}
		return view
	}

	if hasSnapshot {
		if entry.meta.LastError != "" || entry.meta.LastErrorCode != "" {
			view.Status = "stale"
			view.ReasonCode = publicLayerGenericReason(entry.meta.LastErrorCode)
			if isAdmin {
				view.LastError = redact(entry.meta.LastError)
			}
		} else {
			view.Status = "ready"
		}
		return view
	}

	view.Status = "error"
	if ok && (entry.meta.LastError != "" || entry.meta.LastErrorCode != "") {
		view.ReasonCode = publicLayerGenericReason(entry.meta.LastErrorCode)
		if isAdmin {
			view.LastError = redact(entry.meta.LastError)
		}
	} else {
		view.ReasonCode = "source_unavailable"
	}
	return view
}

func publicLayerGenericReason(code string) string {
	switch code {
	case "fetch_gate_deleted", "token_missing", "token_invalid", "radar_gate_unsupported",
		"disabled", "empty_snapshot", "snapshot_too_large", "upstream_unauthorized",
		"public_layer_fetch_gate_offline", "public_layer_fetch_gate_unsupported":
		return code
	default:
		return "source_unavailable"
	}
}

func (s *Server) listPublicLayers(c *gin.Context) {
	ctx := c.Request.Context()
	cfg, err := s.readPublicLayersSettings(ctx)
	if err != nil {
		failInternal(c, 503, "public_layer_unavailable", err)
		return
	}
	isAdmin := c.GetString("role") == string(user.RoleAdmin)
	catalog := publiclayers.Catalog()
	layers := make([]publicLayerView, 0, len(catalog))
	for _, spec := range catalog {
		layers = append(layers, s.buildPublicLayerView(spec, cfg, isAdmin))
	}
	c.JSON(http.StatusOK, gin.H{
		"enabled":            cfg.Enabled,
		"fetch_mode":         cfg.FetchMode,
		"fetch_gate_deleted": cfg.fetchGateDeletedState(),
		"layers":             layers,
	})
}

func (s *Server) getPublicLayerData(c *gin.Context) {
	id := strings.TrimSpace(c.Param("id"))
	spec, ok := publiclayers.Lookup(id)
	if !ok || spec.Builtin {
		failure(c, http.StatusNotFound, "public_layer_not_found")
		return
	}
	cfg, err := s.readPublicLayersSettings(c.Request.Context())
	if err != nil {
		failInternal(c, 503, "public_layer_unavailable", err)
		return
	}
	if !cfg.Enabled || !cfg.layerEnabled(id) {
		failure(c, http.StatusConflict, "public_layer_disabled")
		return
	}
	entry, found := s.getPublicLayerEntry(id)
	if !found || !entry.hasData || len(entry.json) == 0 {
		failure(c, http.StatusServiceUnavailable, "public_layer_unavailable")
		return
	}
	etag := entry.meta.ETag
	c.Header("Cache-Control", "private, no-cache")
	if etag != "" {
		c.Header("ETag", etag)
	}
	if entry.meta.LastError != "" || entry.meta.LastErrorCode != "" || cfg.fetchGateDeletedState() {
		c.Header("X-Weir-Layer-Status", "stale")
	}
	if publiclayers.MatchETag(c.GetHeader("If-None-Match"), etag) {
		c.Status(http.StatusNotModified)
		return
	}
	c.Data(http.StatusOK, "application/json; charset=utf-8", entry.json)
}

func (s *Server) publicLayersSettingsView(cfg PublicLayersSettings) gin.H {
	layers := make(map[string]bool, len(publiclayers.Catalog())-1)
	for _, spec := range publiclayers.Catalog() {
		if spec.Builtin {
			continue
		}
		layers[spec.ID] = cfg.Layers[spec.ID]
	}
	return gin.H{
		"enabled":            cfg.Enabled,
		"layers":             layers,
		"fetch_mode":         cfg.FetchMode,
		"fetch_gate_id":      cfg.FetchGateID,
		"fetch_gate_deleted": cfg.fetchGateDeletedState(),
		"radar_token_set":    cfg.RadarTokenEnc != "",
	}
}

func (s *Server) getPublicLayersSettings(c *gin.Context) {
	cfg, err := s.readPublicLayersSettings(c.Request.Context())
	if err != nil {
		failInternal(c, 503, "public_layer_unavailable", err)
		return
	}
	c.JSON(http.StatusOK, s.publicLayersSettingsView(cfg))
}

func (s *Server) putPublicLayersSettings(c *gin.Context) {
	var req struct {
		Enabled         *bool           `json:"enabled"`
		Layers          map[string]bool `json:"layers"`
		FetchMode       *string         `json:"fetch_mode"`
		FetchGateID     *int            `json:"fetch_gate_id"`
		RadarToken      *string         `json:"radar_token"`
		ClearRadarToken bool            `json:"clear_radar_token"`
	}
	if !bind(c, &req) {
		return
	}
	ctx := c.Request.Context()
	var saved PublicLayersSettings
	var validationErr string
	var internalErr error

	err := s.Store.Lock.Do(ctx, publicLayersSettingKey, func(lockCtx context.Context) error {
		cur, err := s.readPublicLayersSettings(lockCtx)
		if err != nil {
			internalErr = err
			return err
		}
		next := cur
		if next.Layers == nil {
			next.Layers = publiclayers.DefaultLayerStates()
		} else {
			copied := make(map[string]bool, len(next.Layers))
			for k, v := range next.Layers {
				copied[k] = v
			}
			next.Layers = copied
		}

		if req.Enabled != nil {
			next.Enabled = *req.Enabled
		}
		if req.Layers != nil {
			for id, val := range req.Layers {
				spec, ok := publiclayers.Lookup(id)
				if !ok || spec.Builtin {
					validationErr = fmt.Sprintf("未知或不支持开关的图层: %s", id)
					return errors.New("invalid_public_layer_settings")
				}
				next.Layers[id] = val
			}
		}
		if req.FetchMode != nil {
			mode := strings.TrimSpace(*req.FetchMode)
			if mode != publicLayerFetchDirect && mode != publicLayerFetchGate {
				validationErr = "拉取方式只能是 direct 或 gate"
				return errors.New("invalid_public_layer_settings")
			}
			next.FetchMode = mode
		}
		if req.FetchGateID != nil {
			next.FetchGateID = *req.FetchGateID
		}
		if next.FetchMode == publicLayerFetchDirect {
			next.FetchGateID = 0
			next.FetchGateDeleted = false
		} else {
			keepDeletedOff := !next.Enabled && req.FetchMode == nil && req.FetchGateID == nil && cur.fetchGateDeletedState()
			if !keepDeletedOff {
				if next.FetchGateID <= 0 {
					validationErr = "VPS 代拉模式必须选择有效的代拉 VPS"
					return errors.New("invalid_public_layer_settings")
				}
				exists, qErr := s.Store.Ent.Gate.Query().Where(gate.IDEQ(next.FetchGateID)).Exist(lockCtx)
				if qErr != nil {
					internalErr = qErr
					return qErr
				}
				if !exists {
					validationErr = "所选代拉 VPS 不存在"
					return errors.New("invalid_public_layer_settings")
				}
				next.FetchGateDeleted = false
			}
		}

		if req.ClearRadarToken {
			if req.RadarToken != nil && strings.TrimSpace(*req.RadarToken) != "" {
				validationErr = "不能同时设置并清空 Radar Token"
				return errors.New("invalid_public_layer_settings")
			}
			next.RadarTokenEnc = ""
		} else if req.RadarToken != nil {
			trimmed := strings.TrimSpace(*req.RadarToken)
			if trimmed != "" {
				if len(trimmed) > 4096 || strings.ContainsAny(trimmed, "\r\n") {
					validationErr = "Radar Token 格式无效"
					return errors.New("invalid_public_layer_settings")
				}
				enc, encErr := s.Crypto.Encrypt(trimmed)
				if encErr != nil {
					internalErr = encErr
					return encErr
				}
				next.RadarTokenEnc = enc
			}
		}

		if next.Layers[publiclayers.LayerRadar] && next.RadarTokenEnc == "" {
			validationErr = "启用 Cloudflare Radar 图层前请先填写 Radar Token"
			return errors.New("invalid_public_layer_settings")
		}
		if next.FetchMode == publicLayerFetchGate && next.Layers[publiclayers.LayerRadar] {
			validationErr = "Cloudflare Radar 不允许经 VPS 代拉，请先关闭 Radar 或切回中心直连"
			return errors.New("invalid_public_layer_settings")
		}

		if err := s.savePublicLayersSettings(lockCtx, next); err != nil {
			internalErr = err
			return err
		}
		saved = normalizePublicLayersSettings(next)
		return nil
	})
	if err != nil {
		if validationErr != "" {
			failDetail(c, http.StatusBadRequest, "invalid_public_layer_settings", validationErr, nil)
			return
		}
		if internalErr != nil {
			failInternal(c, 503, "public_layer_unavailable", internalErr)
			return
		}
		failInternal(c, 503, "public_layer_unavailable", err)
		return
	}
	s.audit(c, "public_layers.settings.update", publicLayersSettingKey, "ok")
	c.JSON(http.StatusOK, s.publicLayersSettingsView(saved))
}

func (s *Server) refreshPublicLayer(c *gin.Context) {
	id := strings.TrimSpace(c.Param("id"))
	spec, ok := publiclayers.Lookup(id)
	if !ok || spec.Builtin {
		failure(c, http.StatusNotFound, "public_layer_not_found")
		return
	}
	cfg, err := s.readPublicLayersSettings(c.Request.Context())
	if err != nil {
		failInternal(c, 503, "public_layer_unavailable", err)
		return
	}
	if !cfg.Enabled || !cfg.layerEnabled(id) {
		failure(c, http.StatusConflict, "public_layer_disabled")
		return
	}

	s.initPublicLayersRuntime()
	r := &s.publicLayers
	select {
	case r.sem <- struct{}{}:
	case <-c.Request.Context().Done():
		failure(c, http.StatusServiceUnavailable, "public_layer_unavailable")
		return
	}
	r.mu.Lock()
	r.inFlight[id] = true
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		delete(r.inFlight, id)
		r.mu.Unlock()
		<-r.sem
	}()

	_, err = s.refreshOnePublicLayer(c.Request.Context(), id, time.Now().UTC(), true)
	view := s.buildPublicLayerView(spec, cfg, true)
	if err != nil {
		s.audit(c, "public_layers.refresh", id, "failed")
		failDetail(c, http.StatusServiceUnavailable, "public_layer_unavailable", redact(err.Error()), gin.H{"layer": view})
		return
	}
	s.audit(c, "public_layers.refresh", id, "ok")
	c.JSON(http.StatusOK, gin.H{"layer": view})
}
