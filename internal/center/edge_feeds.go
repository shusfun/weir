package center

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/edgecandidate"
	"github.com/shusfun/weir/internal/store/ent/edgefeed"
	"github.com/shusfun/weir/internal/store/ent/edgepool"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/internal/subgroup"
	"github.com/shusfun/weir/packages/contracts"
)

const (
	edgeFeedDefaultIntervalMinutes = 60
	edgeFeedMinIntervalMinutes     = 5
	edgeFeedMaxIntervalMinutes     = 10080
	edgeFeedDefaultPruneHours      = 24
	edgeFeedMaxPruneHours          = 720
	edgeFeedSyncCheckInterval      = 5 * time.Minute
	edgeFeedSyncTimeout            = 30 * time.Second
)

var (
	errEdgeFeedNotFound   = errors.New("edge_feed_not_found")
	errEdgeFeedNameExists = errors.New("edge_feed_name_exists")
	errEdgeFeedChanged    = errors.New("edge_feed_changed")
	errEdgePoolSyncFailed = errors.New("edge_pool_sync_failed")
)

type edgeFeedSaveReq struct {
	Name            *string `json:"name"`
	URL             *string `json:"url"`
	Format          *string `json:"format"`
	Enabled         *bool   `json:"enabled"`
	IntervalMinutes *int    `json:"interval_minutes"`
	MaxCandidates   *int    `json:"max_candidates"`
	DefaultPort     *int    `json:"default_port"`
	TargetState     *string `json:"target_state"`
	FetchGateID     *int    `json:"fetch_gate_id"`
	AutoRetireStale *bool   `json:"auto_retire_stale"`
	PruneAfterHours *int    `json:"prune_after_hours"`
}

type edgeCandidateImportReq struct {
	Text          string `json:"text"`
	Format        string `json:"format"`
	DefaultPort   int    `json:"default_port"`
	TargetState   string `json:"target_state"`
	Source        string `json:"source"`
	MaxCandidates int    `json:"max_candidates"`
	DryRun        bool   `json:"dry_run"`
}

type edgeFeedSyncSummary struct {
	ResolvedFormat    contracts.EdgeFeedFormat `json:"resolved_format"`
	TotalRecords      int                      `json:"total_records"`
	ValidCount        int                      `json:"valid_count"`
	InvalidCount      int                      `json:"invalid_count"`
	DuplicateCount    int                      `json:"duplicate_count"`
	Added             int                      `json:"added"`
	Updated           int                      `json:"updated"`
	Retired           int                      `json:"retired"`
	SkippedLastActive int                      `json:"skipped_last_active,omitempty"`
	PoolRevision      int                      `json:"pool_revision"`
}

func edgeFeedDTO(f *ent.EdgeFeed) contracts.EdgeFeedDTO {
	status := strings.TrimSpace(f.LastStatus)
	if status == "" {
		status = "unknown"
	}
	return contracts.EdgeFeedDTO{
		ID:              f.ID,
		PoolID:          f.PoolID,
		Name:            f.Name,
		URL:             f.URL,
		Format:          contracts.EdgeFeedFormat(f.Format),
		Enabled:         f.Enabled,
		IntervalMinutes: f.IntervalMinutes,
		MaxCandidates:   f.MaxCandidates,
		DefaultPort:     f.DefaultPort,
		TargetState:     string(f.TargetState),
		FetchGateID:     f.FetchGateID,
		AutoRetireStale: f.AutoRetireStale,
		PruneAfterHours: f.PruneAfterHours,
		LastSyncAt:      f.LastSyncAt,
		LastStatus:      status,
		LastError:       f.LastError,
		LastCount:       f.LastCount,
		CreatedAt:       f.CreatedAt,
		UpdatedAt:       f.UpdatedAt,
	}
}

var edgeFeedErrURLRE = regexp.MustCompile(`https?://[^\s"'<>]+`)

func parseEdgePoolRouteID(c *gin.Context) (int, bool) {
	return parsePositiveRouteInt(c, "id", "invalid_edge_pool_id")
}

func parsePositiveRouteInt(c *gin.Context, param, errCode string) (int, bool) {
	v, err := strconv.Atoi(strings.TrimSpace(c.Param(param)))
	if err != nil || v <= 0 {
		failure(c, 400, errCode)
		return 0, false
	}
	return v, true
}

func sanitizeEdgeFeedErr(err error) string {
	if err == nil {
		return ""
	}
	sanitized := edgeFeedErrURLRE.ReplaceAllStringFunc(err.Error(), func(raw string) string {
		u, parseErr := url.Parse(raw)
		if parseErr != nil {
			return "[redacted-url]"
		}
		if u.User != nil {
			u.User = url.User("redacted")
		}
		if u.RawQuery != "" {
			u.RawQuery = "redacted"
		}
		return u.String()
	})
	return truncateRunes(safeCheckOutput(sanitized), 480)
}

func (s *Server) validateEdgeFeedURL(raw string) (string, string) {
	uStr := strings.TrimSpace(raw)
	if uStr == "" || len(uStr) > 1000 {
		return "", "invalid_edge_feed_url"
	}
	if _, err := subgroup.CheckURL(uStr); err != nil {
		if s.AllowPrivateSources && err.Error() == "source_url_private" {
			u, pErr := url.Parse(uStr)
			if pErr == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && u.User == nil {
				return uStr, ""
			}
		}
		return "", "invalid_edge_feed_url"
	}
	return uStr, ""
}

func normalizeEdgeFeedTargetState(raw string) (edgefeed.TargetState, bool) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return edgefeed.TargetStateProposed, true
	}
	switch s {
	case string(contracts.EdgeCandidateProposed):
		return edgefeed.TargetStateProposed, true
	case string(contracts.EdgeCandidateShadow):
		return edgefeed.TargetStateShadow, true
	default:
		return "", false
	}
}

func (s *Server) validateEdgeFeedGateID(ctx context.Context, gateID int) (string, bool) {
	g, err := s.Store.Ent.Gate.Get(ctx, gateID)
	if err != nil {
		return "invalid_fetch_gate_id", false
	}
	if g.Status != gate.StatusActive {
		return "invalid_fetch_gate_id", false
	}
	return "", true
}

func (s *Server) listEdgeFeeds(c *gin.Context) {
	poolID, ok := parseEdgePoolRouteID(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	if _, err := s.Store.Ent.EdgePool.Get(ctx, poolID); err != nil {
		if ent.IsNotFound(err) {
			failure(c, 404, "edge_pool_not_found")
			return
		}
		failInternal(c, 500, "list_edge_feeds_failed", err)
		return
	}
	rows, err := s.Store.Ent.EdgeFeed.Query().
		Where(edgefeed.PoolIDEQ(poolID)).
		Order(edgefeed.ByID()).
		All(ctx)
	if err != nil {
		failInternal(c, 500, "list_edge_feeds_failed", err)
		return
	}
	out := make([]contracts.EdgeFeedDTO, 0, len(rows))
	for _, row := range rows {
		out = append(out, edgeFeedDTO(row))
	}
	c.JSON(200, gin.H{"feeds": out})
}

func sameIntPtr(a, b *int) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func edgeFeedConfigChanged(before, after *ent.EdgeFeed) bool {
	if before == nil || after == nil {
		return true
	}
	return before.URL != after.URL ||
		!sameIntPtr(before.FetchGateID, after.FetchGateID) ||
		before.Format != after.Format ||
		before.DefaultPort != after.DefaultPort ||
		before.MaxCandidates != after.MaxCandidates ||
		before.TargetState != after.TargetState ||
		before.AutoRetireStale != after.AutoRetireStale ||
		before.PruneAfterHours != after.PruneAfterHours ||
		before.Enabled != after.Enabled
}

func (s *Server) createEdgeFeed(c *gin.Context) {
	poolID, ok := parseEdgePoolRouteID(c)
	if !ok {
		return
	}
	var req edgeFeedSaveReq
	if !bind(c, &req) {
		return
	}
	name := ""
	if req.Name != nil {
		name = strings.TrimSpace(*req.Name)
	}
	if name == "" || len([]rune(name)) > 100 {
		failure(c, 400, "invalid_edge_feed_name")
		return
	}
	rawURL := ""
	if req.URL != nil {
		rawURL = *req.URL
	}
	cleanURL, urlErrCode := s.validateEdgeFeedURL(rawURL)
	if urlErrCode != "" {
		failure(c, 400, urlErrCode)
		return
	}

	format := contracts.EdgeFeedFormatAuto
	if req.Format != nil && strings.TrimSpace(*req.Format) != "" {
		format = contracts.EdgeFeedFormat(strings.ToLower(strings.TrimSpace(*req.Format)))
		if !contracts.ValidEdgeFeedFormat(format) {
			failure(c, 400, "invalid_edge_feed_format")
			return
		}
	}

	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}

	interval := edgeFeedDefaultIntervalMinutes
	if req.IntervalMinutes != nil {
		interval = *req.IntervalMinutes
	}
	if interval < edgeFeedMinIntervalMinutes || interval > edgeFeedMaxIntervalMinutes {
		failure(c, 400, "invalid_edge_feed_interval")
		return
	}

	maxCands := edgeFeedDefaultLimit
	if req.MaxCandidates != nil {
		maxCands = *req.MaxCandidates
	}
	if maxCands < 1 || maxCands > edgeFeedMaxEntries {
		failure(c, 400, "invalid_edge_feed_limit")
		return
	}

	defaultPort := 0
	if req.DefaultPort != nil {
		defaultPort = *req.DefaultPort
	}
	if !contracts.ValidEdgeCandidatePort(defaultPort) {
		failure(c, 400, "invalid_edge_candidate_port")
		return
	}

	rawTarget := ""
	if req.TargetState != nil {
		rawTarget = *req.TargetState
	}
	targetState, targetOK := normalizeEdgeFeedTargetState(rawTarget)
	if !targetOK {
		failure(c, 400, "invalid_candidate_state")
		return
	}

	ctx := c.Request.Context()
	var fetchGateID *int
	if req.FetchGateID != nil && *req.FetchGateID != 0 {
		if *req.FetchGateID < 0 {
			failure(c, 400, "invalid_fetch_gate_id")
			return
		}
		if code, valid := s.validateEdgeFeedGateID(ctx, *req.FetchGateID); !valid {
			failure(c, 400, code)
			return
		}
		gid := *req.FetchGateID
		fetchGateID = &gid
	}

	autoRetire := false
	if req.AutoRetireStale != nil {
		autoRetire = *req.AutoRetireStale
	}
	pruneHours := edgeFeedDefaultPruneHours
	if req.PruneAfterHours != nil {
		pruneHours = *req.PruneAfterHours
	}
	if pruneHours < 1 || pruneHours > edgeFeedMaxPruneHours {
		failure(c, 400, "invalid_edge_feed_prune_hours")
		return
	}

	var created *ent.EdgeFeed
	// 与删池/同步共用池级锁，防止删池刚提交的同时写入指向已删 pool_id 的孤儿源。
	err := s.Store.Lock.Do(ctx, "edge-feed-pool:"+itoa(poolID), func(lockCtx context.Context) error {
		return s.withEntTx(lockCtx, func(tx *ent.Tx) error {
			if exists, err := tx.EdgePool.Query().Where(edgepool.IDEQ(poolID)).Exist(lockCtx); err != nil {
				return err
			} else if !exists {
				return errEdgePoolNotFound
			}
			dup, err := tx.EdgeFeed.Query().
				Where(edgefeed.PoolIDEQ(poolID), edgefeed.NameEQ(name)).
				Exist(lockCtx)
			if err != nil {
				return err
			}
			if dup {
				return errEdgeFeedNameExists
			}
			saved, err := tx.EdgeFeed.Create().
				SetPoolID(poolID).
				SetName(name).
				SetURL(cleanURL).
				SetFormat(edgefeed.Format(format)).
				SetEnabled(enabled).
				SetIntervalMinutes(interval).
				SetMaxCandidates(maxCands).
				SetDefaultPort(defaultPort).
				SetTargetState(targetState).
				SetNillableFetchGateID(fetchGateID).
				SetAutoRetireStale(autoRetire).
				SetPruneAfterHours(pruneHours).
				SetLastStatus("unknown").
				Save(lockCtx)
			if err != nil {
				return err
			}
			created = saved
			return nil
		})
	})
	if err != nil {
		if errors.Is(err, errEdgePoolNotFound) {
			failure(c, 404, "edge_pool_not_found")
			return
		}
		if errors.Is(err, errEdgeFeedNameExists) || ent.IsConstraintError(err) {
			failure(c, 409, "edge_feed_name_exists")
			return
		}
		failInternal(c, 500, "save_edge_feed_failed", err)
		return
	}
	s.audit(c, "edge_feed.create", fmt.Sprintf("edge_pool:%d:feed:%d", poolID, created.ID), "ok")
	c.JSON(201, gin.H{"feed": edgeFeedDTO(created)})
}

func (s *Server) updateEdgeFeed(c *gin.Context) {
	poolID, ok := parseEdgePoolRouteID(c)
	if !ok {
		return
	}
	feedID, ok := parsePositiveRouteInt(c, "feed_id", "invalid_edge_feed_id")
	if !ok {
		return
	}
	var req edgeFeedSaveReq
	if !bind(c, &req) {
		return
	}

	var cleanName string
	if req.Name != nil {
		cleanName = strings.TrimSpace(*req.Name)
		if cleanName == "" || len([]rune(cleanName)) > 100 {
			failure(c, 400, "invalid_edge_feed_name")
			return
		}
	}
	var cleanURL string
	if req.URL != nil {
		var urlErrCode string
		cleanURL, urlErrCode = s.validateEdgeFeedURL(*req.URL)
		if urlErrCode != "" {
			failure(c, 400, urlErrCode)
			return
		}
	}
	var cleanFormat contracts.EdgeFeedFormat
	if req.Format != nil {
		cleanFormat = contracts.EdgeFeedFormat(strings.ToLower(strings.TrimSpace(*req.Format)))
		if !contracts.ValidEdgeFeedFormat(cleanFormat) {
			failure(c, 400, "invalid_edge_feed_format")
			return
		}
	}
	if req.IntervalMinutes != nil {
		if *req.IntervalMinutes < edgeFeedMinIntervalMinutes || *req.IntervalMinutes > edgeFeedMaxIntervalMinutes {
			failure(c, 400, "invalid_edge_feed_interval")
			return
		}
	}
	if req.MaxCandidates != nil {
		if *req.MaxCandidates < 1 || *req.MaxCandidates > edgeFeedMaxEntries {
			failure(c, 400, "invalid_edge_feed_limit")
			return
		}
	}
	if req.DefaultPort != nil {
		if !contracts.ValidEdgeCandidatePort(*req.DefaultPort) {
			failure(c, 400, "invalid_edge_candidate_port")
			return
		}
	}
	var cleanTargetState edgefeed.TargetState
	if req.TargetState != nil {
		var targetOK bool
		cleanTargetState, targetOK = normalizeEdgeFeedTargetState(*req.TargetState)
		if !targetOK {
			failure(c, 400, "invalid_candidate_state")
			return
		}
	}
	ctx := c.Request.Context()
	if req.FetchGateID != nil {
		if *req.FetchGateID < 0 {
			failure(c, 400, "invalid_fetch_gate_id")
			return
		}
		if *req.FetchGateID > 0 {
			if code, valid := s.validateEdgeFeedGateID(ctx, *req.FetchGateID); !valid {
				failure(c, 400, code)
				return
			}
		}
	}
	if req.PruneAfterHours != nil {
		if *req.PruneAfterHours < 1 || *req.PruneAfterHours > edgeFeedMaxPruneHours {
			failure(c, 400, "invalid_edge_feed_prune_hours")
			return
		}
	}

	var updated *ent.EdgeFeed
	err := s.Store.Lock.Do(ctx, "edge-feed-pool:"+itoa(poolID), func(lockCtx context.Context) error {
		return s.withEntTx(lockCtx, func(tx *ent.Tx) error {
			f, err := tx.EdgeFeed.Query().
				Where(edgefeed.IDEQ(feedID), edgefeed.PoolIDEQ(poolID)).
				Only(lockCtx)
			if err != nil {
				if ent.IsNotFound(err) {
					return errEdgeFeedNotFound
				}
				return err
			}
			up := tx.EdgeFeed.UpdateOneID(f.ID)
			if req.Name != nil {
				if cleanName != f.Name {
					dup, err := tx.EdgeFeed.Query().
						Where(edgefeed.PoolIDEQ(poolID), edgefeed.NameEQ(cleanName), edgefeed.IDNEQ(f.ID)).
						Exist(lockCtx)
					if err != nil {
						return err
					}
					if dup {
						return errEdgeFeedNameExists
					}
				}
				up.SetName(cleanName)
			}
			if req.URL != nil {
				up.SetURL(cleanURL)
			}
			if req.Format != nil {
				up.SetFormat(edgefeed.Format(cleanFormat))
			}
			if req.Enabled != nil {
				up.SetEnabled(*req.Enabled)
			}
			if req.IntervalMinutes != nil {
				up.SetIntervalMinutes(*req.IntervalMinutes)
			}
			if req.MaxCandidates != nil {
				up.SetMaxCandidates(*req.MaxCandidates)
			}
			if req.DefaultPort != nil {
				up.SetDefaultPort(*req.DefaultPort)
			}
			if req.TargetState != nil {
				up.SetTargetState(cleanTargetState)
			}
			if req.FetchGateID != nil {
				if *req.FetchGateID == 0 {
					up.ClearFetchGateID()
				} else {
					up.SetFetchGateID(*req.FetchGateID)
				}
			}
			if req.AutoRetireStale != nil {
				up.SetAutoRetireStale(*req.AutoRetireStale)
			}
			if req.PruneAfterHours != nil {
				up.SetPruneAfterHours(*req.PruneAfterHours)
			}
			saved, err := up.Save(lockCtx)
			if err != nil {
				if ent.IsNotFound(err) {
					return errEdgeFeedNotFound
				}
				return err
			}
			updated = saved
			return nil
		})
	})
	if err != nil {
		if errors.Is(err, errEdgeFeedNotFound) || ent.IsNotFound(err) {
			failure(c, 404, "edge_feed_not_found")
			return
		}
		if errors.Is(err, errEdgeFeedNameExists) || ent.IsConstraintError(err) {
			failure(c, 409, "edge_feed_name_exists")
			return
		}
		failInternal(c, 500, "save_edge_feed_failed", err)
		return
	}
	s.audit(c, "edge_feed.update", fmt.Sprintf("edge_pool:%d:feed:%d", poolID, updated.ID), "ok")
	c.JSON(200, gin.H{"feed": edgeFeedDTO(updated)})
}

func (s *Server) deleteEdgeFeed(c *gin.Context) {
	poolID, ok := parseEdgePoolRouteID(c)
	if !ok {
		return
	}
	feedID, ok := parsePositiveRouteInt(c, "feed_id", "invalid_edge_feed_id")
	if !ok {
		return
	}
	ctx := c.Request.Context()
	// 与同池同步共用池级锁，防止外部抓取返回后把已删优选源的 feed_id 重新写回造成孤儿候选。
	err := s.Store.Lock.Do(ctx, "edge-feed-pool:"+itoa(poolID), func(lockCtx context.Context) error {
		return s.withEntTx(lockCtx, func(tx *ent.Tx) error {
			f, err := tx.EdgeFeed.Query().
				Where(edgefeed.IDEQ(feedID), edgefeed.PoolIDEQ(poolID)).
				Only(lockCtx)
			if err != nil {
				if ent.IsNotFound(err) {
					return errEdgeFeedNotFound
				}
				return err
			}
			if err := tx.EdgeCandidate.Update().
				Where(edgecandidate.PoolIDEQ(poolID), edgecandidate.FeedIDEQ(f.ID)).
				ClearFeedID().
				Exec(lockCtx); err != nil {
				return err
			}
			if err := tx.EdgeFeed.DeleteOneID(f.ID).Exec(lockCtx); err != nil {
				if ent.IsNotFound(err) {
					return errEdgeFeedNotFound
				}
				return err
			}
			return nil
		})
	})
	if err != nil {
		if errors.Is(err, errEdgeFeedNotFound) {
			failure(c, 404, "edge_feed_not_found")
			return
		}
		failInternal(c, 500, "delete_edge_feed_failed", err)
		return
	}
	s.audit(c, "edge_feed.delete", fmt.Sprintf("edge_pool:%d:feed:%d", poolID, feedID), "ok")
	c.JSON(200, gin.H{"deleted": true, "id": feedID})
}

func (s *Server) syncEdgeFeedNow(c *gin.Context) {
	poolID, ok := parseEdgePoolRouteID(c)
	if !ok {
		return
	}
	feedID, ok := parsePositiveRouteInt(c, "feed_id", "invalid_edge_feed_id")
	if !ok {
		return
	}
	ctx := c.Request.Context()
	f, err := s.Store.Ent.EdgeFeed.Query().
		Where(edgefeed.IDEQ(feedID), edgefeed.PoolIDEQ(poolID)).
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			failure(c, 404, "edge_feed_not_found")
			return
		}
		failInternal(c, 500, "sync_edge_feed_failed", err)
		return
	}
	updatedFeed, summary, syncErr := s.syncEdgeFeed(ctx, f, time.Now().UTC())
	if syncErr != nil {
		if errors.Is(syncErr, errEdgeFeedNotFound) {
			failure(c, 404, "edge_feed_not_found")
			return
		}
		if errors.Is(syncErr, errEdgeFeedChanged) {
			failure(c, 409, "edge_feed_changed")
			return
		}
		detail := ""
		if updatedFeed != nil && updatedFeed.LastError != "" {
			detail = updatedFeed.LastError
		} else {
			detail = sanitizeEdgeFeedErr(syncErr)
		}
		extra := gin.H{}
		if updatedFeed != nil {
			extra["feed"] = edgeFeedDTO(updatedFeed)
		}
		if errors.Is(syncErr, errEdgePoolSyncFailed) {
			extra["committed"] = true
			extra["summary"] = summary
			s.audit(c, "edge_feed.sync", fmt.Sprintf("edge_pool:%d:feed:%d", poolID, f.ID), "sync_failed")
			failDetail(c, 500, "edge_pool_sync_failed", detail, extra)
			return
		}
		s.audit(c, "edge_feed.sync", fmt.Sprintf("edge_pool:%d:feed:%d", poolID, f.ID), "failed")
		failDetail(c, 502, "edge_feed_sync_failed", detail, extra)
		return
	}
	s.audit(c, "edge_feed.sync", fmt.Sprintf("edge_pool:%d:feed:%d", poolID, f.ID), "ok")
	c.JSON(200, gin.H{
		"feed":    edgeFeedDTO(updatedFeed),
		"summary": summary,
	})
}

func (s *Server) fetchEdgeFeedBody(ctx context.Context, f *ent.EdgeFeed) ([]byte, error) {
	cleanURL, code := s.validateEdgeFeedURL(f.URL)
	if code != "" {
		return nil, errors.New(code)
	}
	fetchCtx, cancel := context.WithTimeout(ctx, edgeFeedSyncTimeout)
	defer cancel()

	if f.FetchGateID != nil && *f.FetchGateID > 0 {
		gid := *f.FetchGateID
		g, err := s.Store.Ent.Gate.Get(fetchCtx, gid)
		if err != nil || g.Status != gate.StatusActive || !gateOnline(g) {
			return nil, errors.New("edge_feed_fetch_gate_offline")
		}
		supported, err := s.gateSupportsTask(fetchCtx, g, contracts.TaskSubscriptionFetch)
		if err != nil || !supported {
			return nil, errors.New("edge_feed_fetch_gate_unsupported")
		}
		raw, _, err := s.dispatchWorkerTask(
			fetchCtx,
			contracts.TaskSubscriptionFetch,
			contracts.SubscriptionFetchTask{
				Credentials: contracts.FetchSecrets{URL: cleanURL},
				UserAgent:   "Weir-EdgeFeed/1.0",
				MaxBytes:    edgeFeedMaxBodyBytes,
			},
			contracts.TaskRequirements{TargetGateID: gid},
			[]int{gid},
		)
		if err != nil {
			return nil, err
		}
		var res contracts.SubscriptionFetchResult
		if err := json.Unmarshal(raw, &res); err != nil {
			return nil, err
		}
		if len(res.Body) > edgeFeedMaxBodyBytes {
			return nil, errEdgeFeedTooLarge
		}
		return res.Body, nil
	}

	resp, err := (subgroup.Fetcher{AllowPrivate: s.AllowPrivateSources}).Get(fetchCtx, cleanURL, "Weir-EdgeFeed/1.0")
	if err != nil {
		return nil, err
	}
	if len(resp.Body) > edgeFeedMaxBodyBytes {
		return nil, errEdgeFeedTooLarge
	}
	return resp.Body, nil
}

type applyEdgeEntriesOpts struct {
	PoolID          int
	FeedID          *int
	Source          string
	TargetState     contracts.EdgeCandidateState
	Entries         []parsedEdgeFeedEntry
	AutoRetireStale bool
	PruneAfterHours int
	ReasonPrefix    string
	Now             time.Time
}

type applyEdgeEntriesResult struct {
	Added             int
	Updated           int
	Retired           int
	SkippedLastActive int
	PoolRevision      int
	Changed           bool
}

func applyParsedEdgeFeedEntriesTx(ctx context.Context, tx *ent.Tx, opts applyEdgeEntriesOpts) (applyEdgeEntriesResult, error) {
	var res applyEdgeEntriesResult
	pool, err := tx.EdgePool.Get(ctx, opts.PoolID)
	if err != nil {
		if ent.IsNotFound(err) {
			return res, errEdgePoolNotFound
		}
		return res, err
	}
	existing, err := tx.EdgeCandidate.Query().
		Where(edgecandidate.PoolIDEQ(opts.PoolID)).
		Order(edgecandidate.ByPriority(), edgecandidate.ByID()).
		All(ctx)
	if err != nil {
		return res, err
	}

	byAddrPort := make(map[edgeAddrPortKey]*ent.EdgeCandidate, len(existing))
	maxPriority := 0
	activeCount := 0
	for _, c := range existing {
		byAddrPort[edgeAddrPortKey{addr: c.Addr, port: c.Port}] = c
		if c.Priority > maxPriority {
			maxPriority = c.Priority
		}
		if c.State == edgecandidate.StateActive {
			activeCount++
		}
	}

	seenInBatch := make(map[edgeAddrPortKey]bool, len(opts.Entries))
	now := opts.Now.UTC()
	sourceVal := strings.TrimSpace(opts.Source)
	if sourceVal == "" {
		sourceVal = "import"
	}

	for _, entry := range opts.Entries {
		key := edgeAddrPortKey{addr: entry.Addr, port: entry.Port}
		seenInBatch[key] = true
		if cur := byAddrPort[key]; cur != nil {
			up := tx.EdgeCandidate.UpdateOneID(cur.ID).SetLastSeenAt(now)
			// 仅接管来自订阅源且解除原源归属的孤立 feed 候选，严禁篡改手工/导入/草稿候选的归属以免开启过期淘汰后误删。
			if opts.FeedID != nil && cur.FeedID == nil && cur.Source == "feed" {
				up.SetFeedID(*opts.FeedID)
			}
			trimmedLabel := strings.TrimSpace(entry.Label)
			if cur.Label == "" && trimmedLabel != "" {
				up.SetLabel(truncateRunes(trimmedLabel, 100))
			}
			if cur.ColoHint == "" && entry.ColoHint != "" {
				up.SetColoHint(truncateRunes(entry.ColoHint, 32))
			}
			if _, err := up.Save(ctx); err != nil {
				return res, err
			}
			res.Updated++
			continue
		}
		code, err := generateEdgeCandidateCode(ctx, tx, opts.PoolID)
		if err != nil {
			return res, err
		}
		maxPriority += 10
		label := strings.TrimSpace(entry.Label)
		if label == "" {
			label = formatEdgeAddrPort(entry.Addr, entry.Port)
		}
		created, err := tx.EdgeCandidate.Create().
			SetPoolID(opts.PoolID).
			SetCode(code).
			SetAddr(entry.Addr).
			SetPort(entry.Port).
			SetLabel(truncateRunes(label, 100)).
			SetState(edgecandidate.State(opts.TargetState)).
			SetSource(truncateRunes(sourceVal, 64)).
			SetNillableFeedID(opts.FeedID).
			SetColoHint(truncateRunes(entry.ColoHint, 32)).
			SetPriority(maxPriority).
			SetLastStateAt(now).
			SetLastSeenAt(now).
			SetStateReason(truncateRunes(opts.ReasonPrefix, 255)).
			Save(ctx)
		if err != nil {
			return res, err
		}
		byAddrPort[key] = created
		res.Added++
		res.Changed = true
	}

	if opts.AutoRetireStale && opts.FeedID != nil && opts.PruneAfterHours > 0 {
		cutoff := now.Add(-time.Duration(opts.PruneAfterHours) * time.Hour)
		attachedNodes, err := tx.Node.Query().
			Where(node.EdgePoolIDEQ(opts.PoolID), node.EdgeModeNEQ(""), node.EdgeModeNEQ("off")).
			All(ctx)
		if err != nil {
			return res, err
		}
		attachedModes := make([]string, 0, len(attachedNodes))
		for _, n := range attachedNodes {
			attachedModes = append(attachedModes, effectiveAutoTransitionEdgeMode(n))
		}
		for _, c := range existing {
			if c.FeedID == nil || *c.FeedID != *opts.FeedID {
				continue
			}
			if c.State == edgecandidate.StateRetired {
				continue
			}
			if seenInBatch[edgeAddrPortKey{addr: c.Addr, port: c.Port}] {
				continue
			}
			lastSeen := c.CreatedAt
			if c.LastSeenAt != nil {
				lastSeen = *c.LastSeenAt
			}
			if !lastSeen.Before(cutoff) {
				continue
			}
			if c.State == edgecandidate.StateActive {
				if !contracts.HasSpareActiveForNodes(activeCount, attachedModes) {
					res.SkippedLastActive++
					continue
				}
				activeCount--
			}
			if _, err := transitionCandidateStateTx(ctx, tx, opts.PoolID, 0, c.Code, contracts.EdgeCandidateRetired, "feed_stale_retired", "auto:edge-feed"); err != nil {
				return res, err
			}
			res.Retired++
			res.Changed = true
		}
	}

	res.PoolRevision = pool.Revision
	if res.Changed {
		if res.Retired == 0 {
			n, err := tx.EdgePool.Update().
				Where(edgepool.IDEQ(opts.PoolID), edgepool.RevisionEQ(pool.Revision)).
				AddRevision(1).
				Save(ctx)
			if err != nil {
				return res, err
			}
			if n == 0 {
				return res, errEdgePoolConflict
			}
		}
		freshPool, err := tx.EdgePool.Get(ctx, opts.PoolID)
		if err != nil {
			return res, err
		}
		res.PoolRevision = freshPool.Revision
	}
	return res, nil
}

func (s *Server) recordEdgeFeedFailure(ctx context.Context, feedID int, now time.Time, err error) (*ent.EdgeFeed, bool) {
	msg := sanitizeEdgeFeedErr(err)
	cleanCtx := context.WithoutCancel(ctx)
	updated, saveErr := s.Store.Ent.EdgeFeed.UpdateOneID(feedID).
		SetLastSyncAt(now.UTC()).
		SetLastStatus("error").
		SetLastError(msg).
		Save(cleanCtx)
	if saveErr != nil {
		return nil, ent.IsNotFound(saveErr)
	}
	return updated, false
}

func (s *Server) syncEdgeFeed(ctx context.Context, f *ent.EdgeFeed, now time.Time) (*ent.EdgeFeed, edgeFeedSyncSummary, error) {
	var summary edgeFeedSyncSummary
	freshFeed, err := s.Store.Ent.EdgeFeed.Query().
		Where(edgefeed.IDEQ(f.ID), edgefeed.PoolIDEQ(f.PoolID)).
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, summary, errEdgeFeedNotFound
		}
		return nil, summary, err
	}

	// 网络抓取放在池级锁外执行以免阻塞同池管理操作；解析、失败标记与写库均在池级锁内复核配置快照后进行。
	body, fetchErr := s.fetchEdgeFeedBody(ctx, freshFeed)

	var applyRes applyEdgeEntriesResult
	var updatedFeed *ent.EdgeFeed
	err = s.Store.Lock.Do(ctx, "edge-feed-pool:"+itoa(freshFeed.PoolID), func(lockCtx context.Context) error {
		lockedFeed, err := s.Store.Ent.EdgeFeed.Query().
			Where(edgefeed.IDEQ(freshFeed.ID), edgefeed.PoolIDEQ(freshFeed.PoolID)).
			Only(lockCtx)
		if err != nil {
			if ent.IsNotFound(err) {
				return errEdgeFeedNotFound
			}
			return err
		}
		if edgeFeedConfigChanged(freshFeed, lockedFeed) {
			return errEdgeFeedChanged
		}
		if fetchErr != nil {
			updated, gone := s.recordEdgeFeedFailure(lockCtx, lockedFeed.ID, now, fetchErr)
			if gone {
				return errEdgeFeedNotFound
			}
			updatedFeed = updated
			return fetchErr
		}
		parsed, parseErr := ParseEdgeFeed(body, contracts.EdgeFeedFormat(lockedFeed.Format), lockedFeed.DefaultPort, lockedFeed.MaxCandidates)
		if parseErr != nil {
			updated, gone := s.recordEdgeFeedFailure(lockCtx, lockedFeed.ID, now, parseErr)
			if gone {
				return errEdgeFeedNotFound
			}
			updatedFeed = updated
			return parseErr
		}
		if len(parsed.Entries) == 0 {
			emptyErr := errors.New("edge_feed_empty_result")
			updated, gone := s.recordEdgeFeedFailure(lockCtx, lockedFeed.ID, now, emptyErr)
			if gone {
				return errEdgeFeedNotFound
			}
			updatedFeed = updated
			return emptyErr
		}

		txErr := s.withEntTx(lockCtx, func(tx *ent.Tx) error {
			txFeed, err := tx.EdgeFeed.Query().
				Where(edgefeed.IDEQ(freshFeed.ID), edgefeed.PoolIDEQ(freshFeed.PoolID)).
				Only(lockCtx)
			if err != nil {
				if ent.IsNotFound(err) {
					return errEdgeFeedNotFound
				}
				return err
			}
			if edgeFeedConfigChanged(freshFeed, txFeed) {
				return errEdgeFeedChanged
			}

			fid := txFeed.ID
			res, err := applyParsedEdgeFeedEntriesTx(lockCtx, tx, applyEdgeEntriesOpts{
				PoolID:          txFeed.PoolID,
				FeedID:          &fid,
				Source:          "feed",
				TargetState:     contracts.EdgeCandidateState(txFeed.TargetState),
				Entries:         parsed.Entries,
				AutoRetireStale: txFeed.AutoRetireStale,
				PruneAfterHours: txFeed.PruneAfterHours,
				ReasonPrefix:    "feed:" + txFeed.Name,
				Now:             now,
			})
			if err != nil {
				return err
			}
			updatedFeed, err = tx.EdgeFeed.UpdateOneID(txFeed.ID).
				SetLastSyncAt(now.UTC()).
				SetLastStatus("ok").
				SetLastError("").
				SetLastCount(len(parsed.Entries)).
				Save(lockCtx)
			if err != nil {
				return err
			}
			applyRes = res
			return nil
		})
		if txErr != nil {
			if errors.Is(txErr, errEdgeFeedNotFound) {
				return errEdgeFeedNotFound
			}
			if errors.Is(txErr, errEdgeFeedChanged) {
				return errEdgeFeedChanged
			}
			updated, gone := s.recordEdgeFeedFailure(lockCtx, freshFeed.ID, now, txErr)
			if gone {
				return errEdgeFeedNotFound
			}
			updatedFeed = updated
			return txErr
		}
		summary = edgeFeedSyncSummary{
			ResolvedFormat:    parsed.ResolvedFormat,
			TotalRecords:      parsed.TotalRecords,
			ValidCount:        len(parsed.Entries),
			InvalidCount:      parsed.InvalidCount,
			DuplicateCount:    parsed.DuplicateCount,
			Added:             applyRes.Added,
			Updated:           applyRes.Updated,
			Retired:           applyRes.Retired,
			SkippedLastActive: applyRes.SkippedLastActive,
			PoolRevision:      applyRes.PoolRevision,
		}
		return nil
	})
	if err != nil {
		return updatedFeed, summary, err
	}
	if applyRes.Changed {
		if syncErr := s.afterEdgePoolMutation(ctx, freshFeed.PoolID); syncErr != nil {
			msg := truncateRunes("候选已写入，但同步节点配置或缓存失败: "+sanitizeEdgeFeedErr(syncErr), 480)
			_ = s.Store.Lock.Do(context.WithoutCancel(ctx), "edge-feed-pool:"+itoa(freshFeed.PoolID), func(lockCtx context.Context) error {
				cur, err := s.Store.Ent.EdgeFeed.Query().
					Where(edgefeed.IDEQ(freshFeed.ID), edgefeed.PoolIDEQ(freshFeed.PoolID)).
					Only(lockCtx)
				if err != nil || edgeFeedConfigChanged(freshFeed, cur) {
					return nil
				}
				if errFeed, saveErr := s.Store.Ent.EdgeFeed.UpdateOneID(cur.ID).
					SetLastStatus("error").
					SetLastError(msg).
					Save(lockCtx); saveErr == nil && errFeed != nil {
					updatedFeed = errFeed
				}
				return nil
			})
			return updatedFeed, summary, fmt.Errorf("%w: %w", errEdgePoolSyncFailed, syncErr)
		}
	}
	return updatedFeed, summary, nil
}

// SyncDueEdgeFeeds 定时检查已启用且到期的优选源并逐个同步，失败时不破坏现有候选（ADR 0008）。
func (s *Server) SyncDueEdgeFeeds(ctx context.Context, now time.Time) error {
	if s == nil || s.Store == nil || s.Store.Ent == nil {
		return nil
	}
	feeds, err := s.Store.Ent.EdgeFeed.Query().
		Where(edgefeed.EnabledEQ(true)).
		Order(edgefeed.ByPoolID(), edgefeed.ByID()).
		All(ctx)
	if err != nil {
		return err
	}
	nowUTC := now.UTC()
	var syncErrs []error
	for _, f := range feeds {
		intervalMin := f.IntervalMinutes
		if intervalMin < edgeFeedMinIntervalMinutes {
			intervalMin = edgeFeedMinIntervalMinutes
		}
		if f.LastSyncAt != nil && nowUTC.Sub(*f.LastSyncAt) < time.Duration(intervalMin)*time.Minute {
			continue
		}
		if _, _, err := s.syncEdgeFeed(ctx, f, nowUTC); err != nil {
			if errors.Is(err, errEdgeFeedNotFound) || errors.Is(err, errEdgeFeedChanged) {
				continue
			}
			syncErrs = append(syncErrs, err)
		}
	}
	return errors.Join(syncErrs...)
}

func (s *Server) importEdgeCandidates(c *gin.Context) {
	poolID, ok := parseEdgePoolRouteID(c)
	if !ok {
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, edgeFeedMaxBodyBytes+64*1024)
	var req edgeCandidateImportReq
	if err := c.ShouldBindJSON(&req); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			failure(c, 400, "edge_feed_too_large")
			return
		}
		failure(c, 400, "invalid_request")
		return
	}
	if strings.TrimSpace(req.Text) == "" {
		failure(c, 400, "invalid_request")
		return
	}
	format := contracts.EdgeFeedFormat(strings.ToLower(strings.TrimSpace(req.Format)))
	if format == "" {
		format = contracts.EdgeFeedFormatAuto
	}
	if !contracts.ValidEdgeFeedFormat(format) {
		failure(c, 400, "invalid_edge_feed_format")
		return
	}
	if !contracts.ValidEdgeCandidatePort(req.DefaultPort) {
		failure(c, 400, "invalid_edge_candidate_port")
		return
	}
	targetState, targetOK := normalizeEdgeFeedTargetState(req.TargetState)
	if !targetOK {
		failure(c, 400, "invalid_candidate_state")
		return
	}
	maxCands := req.MaxCandidates
	if maxCands <= 0 {
		maxCands = edgeFeedMaxEntries
	}
	if maxCands > edgeFeedMaxEntries {
		failure(c, 400, "invalid_edge_feed_limit")
		return
	}
	parsed, err := ParseEdgeFeed([]byte(req.Text), format, req.DefaultPort, maxCands)
	if err != nil {
		switch {
		case errors.Is(err, errEdgeFeedTooLarge):
			failure(c, 400, "edge_feed_too_large")
		case errors.Is(err, errEdgeFeedBadJSON):
			failure(c, 400, "invalid_edge_feed_json")
		case errors.Is(err, errEdgeFeedBadCSVHeader):
			failure(c, 400, "invalid_cfst_csv_header")
		default:
			failure(c, 400, "invalid_edge_feed_format")
		}
		return
	}

	ctx := c.Request.Context()
	if _, err := s.Store.Ent.EdgePool.Get(ctx, poolID); err != nil {
		if ent.IsNotFound(err) {
			failure(c, 404, "edge_pool_not_found")
			return
		}
		failInternal(c, 500, "import_edge_candidates_failed", err)
		return
	}

	if req.DryRun {
		existing, err := s.Store.Ent.EdgeCandidate.Query().
			Where(edgecandidate.PoolIDEQ(poolID)).
			All(ctx)
		if err != nil {
			failInternal(c, 500, "import_edge_candidates_failed", err)
			return
		}
		byKey := make(map[edgeAddrPortKey]*ent.EdgeCandidate, len(existing))
		for _, cur := range existing {
			byKey[edgeAddrPortKey{addr: cur.Addr, port: cur.Port}] = cur
		}
		type previewEntry struct {
			Addr          string `json:"addr"`
			Port          int    `json:"port"`
			Label         string `json:"label,omitempty"`
			ColoHint      string `json:"colo_hint,omitempty"`
			Exists        bool   `json:"exists"`
			ExistingState string `json:"existing_state,omitempty"`
		}
		preview := make([]previewEntry, 0, len(parsed.Entries))
		newCount := 0
		existingCount := 0
		for _, entry := range parsed.Entries {
			item := previewEntry{
				Addr:     entry.Addr,
				Port:     entry.Port,
				Label:    entry.Label,
				ColoHint: entry.ColoHint,
			}
			if cur := byKey[edgeAddrPortKey{addr: entry.Addr, port: entry.Port}]; cur != nil {
				item.Exists = true
				item.ExistingState = string(cur.State)
				existingCount++
			} else {
				newCount++
			}
			preview = append(preview, item)
		}
		c.JSON(200, gin.H{
			"dry_run":         true,
			"resolved_format": parsed.ResolvedFormat,
			"total_records":   parsed.TotalRecords,
			"valid_count":     len(parsed.Entries),
			"invalid_count":   parsed.InvalidCount,
			"duplicate_count": parsed.DuplicateCount,
			"new_count":       newCount,
			"existing_count":  existingCount,
			"entries":         preview,
		})
		return
	}

	if len(parsed.Entries) == 0 {
		failure(c, 400, "edge_feed_empty_result")
		return
	}

	sourceVal := strings.TrimSpace(req.Source)
	if sourceVal == "" {
		sourceVal = "import"
	}
	now := time.Now().UTC()
	var applyRes applyEdgeEntriesResult
	if err := s.Store.Lock.Do(ctx, "edge-feed-pool:"+itoa(poolID), func(lockCtx context.Context) error {
		return s.withEntTx(lockCtx, func(tx *ent.Tx) error {
			var txErr error
			applyRes, txErr = applyParsedEdgeFeedEntriesTx(lockCtx, tx, applyEdgeEntriesOpts{
				PoolID:       poolID,
				Source:       sourceVal,
				TargetState:  contracts.EdgeCandidateState(targetState),
				Entries:      parsed.Entries,
				ReasonPrefix: "import",
				Now:          now,
			})
			return txErr
		})
	}); err != nil {
		if errors.Is(err, errEdgePoolNotFound) {
			failure(c, 404, "edge_pool_not_found")
			return
		}
		if errors.Is(err, errEdgePoolConflict) {
			failure(c, 409, "edge_pool_conflict")
			return
		}
		failInternal(c, 500, "import_edge_candidates_failed", err)
		return
	}
	if applyRes.Changed {
		if syncErr := s.afterEdgePoolMutation(ctx, poolID); syncErr != nil {
			s.audit(c, "edge_candidate.import", "edge_pool:"+itoa(poolID), "sync_failed")
			failDetail(c, 500, "edge_pool_sync_failed", sanitizeEdgeFeedErr(syncErr), gin.H{
				"committed":     true,
				"added":         applyRes.Added,
				"updated":       applyRes.Updated,
				"pool_revision": applyRes.PoolRevision,
			})
			return
		}
	}
	s.audit(c, "edge_candidate.import", "edge_pool:"+itoa(poolID), fmt.Sprintf("added=%d,updated=%d", applyRes.Added, applyRes.Updated))
	candidates, err := s.Store.Ent.EdgeCandidate.Query().
		Where(edgecandidate.PoolIDEQ(poolID)).
		Order(edgecandidate.ByPriority(), edgecandidate.ByID()).
		All(ctx)
	if err != nil {
		failInternal(c, 500, "import_edge_candidates_failed", err)
		return
	}
	dtos := make([]contracts.EdgeCandidateDTO, 0, len(candidates))
	for _, cd := range candidates {
		dtos = append(dtos, edgeCandidateDTO(cd))
	}
	c.JSON(200, gin.H{
		"dry_run":         false,
		"resolved_format": parsed.ResolvedFormat,
		"total_records":   parsed.TotalRecords,
		"valid_count":     len(parsed.Entries),
		"invalid_count":   parsed.InvalidCount,
		"duplicate_count": parsed.DuplicateCount,
		"added":           applyRes.Added,
		"updated":         applyRes.Updated,
		"pool_revision":   applyRes.PoolRevision,
		"candidates":      dtos,
	})
}
