package center

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store"
	"github.com/shusfun/weir/internal/store/ent"
)

const (
	exitProbeKeyPrefix           = "exit-probe:exit:"
	exitGateProbePageSize        = 500   // 列表单页扫描大小，兼顾往返次数与内存占用。
	maxExitGateProbesPerExit     = 500   // 单落地详情聚合的 VPS 实测键上限，防异常残键拖慢查询。
	maxExitGateProbeListScanKeys = 10000 // 单次列表前缀扫描键总数上限，防失控扫描放大。
	corruptExitProbeError        = "实测记录损坏"
)

type exitGateProbeEntry struct {
	gateID int
	probe  exitProbe
}
type exitProbeKeyMeta struct {
	key            string
	exitID, gateID int
}
type exitGateProbeCache struct {
	exitIDs map[int]bool
	byExit  map[int][]exitGateProbeEntry
}
type exitGateProbeCacheCtxKey struct{}

func parsePositiveDecimalID(s string) (int, bool) {
	id, err := strconv.Atoi(s)
	return id, s != "" && err == nil && id > 0 && strconv.Itoa(id) == s
}

func parseExitGateProbeKey(prefix, key string) (int, bool) {
	rest, ok := strings.CutPrefix(key, prefix)
	if !ok {
		return 0, false
	}
	return parsePositiveDecimalID(rest)
}

func parseAnyExitGateProbeKey(key string) (int, int, bool) {
	rest, ok := strings.CutPrefix(key, exitProbeKeyPrefix)
	if !ok {
		return 0, 0, false
	}
	exitPart, gatePart, found := strings.Cut(rest, ":gate:")
	if !found {
		return 0, 0, false
	}
	exitID, ok1 := parsePositiveDecimalID(exitPart)
	gateID, ok2 := parsePositiveDecimalID(gatePart)
	return exitID, gateID, ok1 && ok2
}

func (s *Server) decodeExitGateProbes(ctx context.Context, matched []string, meta []exitProbeKeyMeta) (map[int][]exitGateProbeEntry, error) {
	byExit := map[int][]exitGateProbeEntry{}
	if len(matched) == 0 {
		return byExit, nil
	}
	vals, err := s.Store.KV.MGet(ctx, matched...)
	if err != nil {
		return nil, err
	}
	for _, m := range meta {
		raw, ok := vals[m.key]
		if !ok {
			continue
		}
		var p exitProbe
		if uErr := json.Unmarshal([]byte(raw), &p); uErr != nil {
			slog.WarnContext(ctx, "corrupt exit probe kv", "key", m.key, "err", sanitizeReasonError(uErr))
			// 单条坏 KV 转成零时间「未知」实测，避免整表 503 且不静默丢弃。
			p = exitProbe{
				OK:       false,
				Corrupt:  true,
				Location: "gate",
				GateID:   m.gateID,
				Error:    corruptExitProbeError,
			}
			byExit[m.exitID] = append(byExit[m.exitID], exitGateProbeEntry{gateID: m.gateID, probe: p})
			continue
		}
		if p.Location == "" {
			p.Location = "gate"
		}
		if p.GateID == 0 {
			p.GateID = m.gateID
		}
		byExit[m.exitID] = append(byExit[m.exitID], exitGateProbeEntry{gateID: m.gateID, probe: p})
	}
	for exitID := range byExit {
		slices.SortFunc(byExit[exitID], func(a, b exitGateProbeEntry) int { return a.gateID - b.gateID })
	}
	return byExit, nil
}

// scanExitGateProbes 执行一次有界前缀扫描并解码目标出口的全部 VPS 实测。
func (s *Server) scanExitGateProbes(ctx context.Context, exits []*ent.Exit) (*exitGateProbeCache, error) {
	wanted := map[int]bool{}
	for _, e := range exits {
		if e != nil && e.Tag != "direct" {
			wanted[e.ID] = true
		}
	}
	if len(wanted) == 0 {
		return nil, nil
	}
	var matched []string
	var meta []exitProbeKeyMeta
	for cursor, scanned := "", 0; ; {
		keys, next, err := s.Store.KV.KeysPage(ctx, exitProbeKeyPrefix, cursor, exitGateProbePageSize)
		if err != nil {
			return nil, err
		}
		if scanned += len(keys); scanned > maxExitGateProbeListScanKeys {
			return nil, fmt.Errorf("扫描出口实测键超过上限 %d: %w", maxExitGateProbeListScanKeys, store.ErrTooMany)
		}
		for _, k := range keys {
			if exitID, gateID, ok := parseAnyExitGateProbeKey(k); ok && wanted[exitID] {
				matched = append(matched, k)
				meta = append(meta, exitProbeKeyMeta{key: k, exitID: exitID, gateID: gateID})
			}
		}
		if next == "" {
			break
		}
		if next == cursor {
			return nil, errors.New("kv keys page cursor did not advance")
		}
		cursor = next
	}
	byExit, err := s.decodeExitGateProbes(ctx, matched, meta)
	if err != nil {
		return nil, err
	}
	return &exitGateProbeCache{exitIDs: wanted, byExit: byExit}, nil
}

// withExitGateProbeCache 为列表请求执行一次有界前缀扫描，避免 N 个落地退化为 N 次扫描。
func (s *Server) withExitGateProbeCache(ctx context.Context, exits []*ent.Exit) (context.Context, error) {
	cache, err := s.scanExitGateProbes(ctx, exits)
	if err != nil || cache == nil {
		return ctx, err
	}
	return context.WithValue(ctx, exitGateProbeCacheCtxKey{}, cache), nil
}

func (d *nodeViewSnapshot) loadExitGateProbes(ctx context.Context, s *Server, gateIDs []int) ([]int, error) {
	if len(d.exits) == 0 {
		return gateIDs, nil
	}
	exits := make([]*ent.Exit, 0, len(d.exits))
	for _, ex := range d.exits {
		exits = append(exits, ex)
	}
	cache, err := s.scanExitGateProbes(ctx, exits)
	if err != nil {
		return nil, err
	}
	d.exitGateProbes = cache
	if cache != nil {
		for _, entries := range cache.byExit {
			for _, entry := range entries {
				gateIDs = append(gateIDs, entry.gateID)
			}
		}
	}
	return gateIDs, nil
}

func (r nodeViewReader) allExitGateProbes(exitID int) ([]exitProbe, map[int]exitProbe, error) {
	var entries []exitGateProbeEntry
	if r.snapshot != nil && r.snapshot.exitGateProbes != nil && r.snapshot.exitGateProbes.exitIDs[exitID] {
		entries = r.snapshot.exitGateProbes.byExit[exitID]
	} else if cache, ok := r.ctx.Value(exitGateProbeCacheCtxKey{}).(*exitGateProbeCache); ok && cache != nil && cache.exitIDs[exitID] {
		entries = cache.byExit[exitID]
	} else {
		prefix := exitProbeKey(exitOwner(exitID)) + ":gate:"
		keys, err := r.server.Store.KV.Keys(r.ctx, prefix, maxExitGateProbesPerExit)
		if err != nil {
			return nil, nil, err
		}
		var valid []string
		var meta []exitProbeKeyMeta
		for _, k := range keys {
			if gid, ok := parseExitGateProbeKey(prefix, k); ok {
				valid, meta = append(valid, k), append(meta, exitProbeKeyMeta{key: k, exitID: exitID, gateID: gid})
			}
		}
		byExit, err := r.server.decodeExitGateProbes(r.ctx, valid, meta)
		if err != nil {
			return nil, nil, err
		}
		entries = byExit[exitID]
	}
	probes, byGate := make([]exitProbe, 0, len(entries)), make(map[int]exitProbe, len(entries))
	for _, entry := range entries {
		g, err := r.gate(entry.gateID)
		if ent.IsNotFound(err) || (err == nil && g == nil) {
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		probes, byGate[entry.gateID] = append(probes, entry.probe), entry.probe
	}
	return probes, byGate, nil
}

func (s *Server) buildExitListItems(ctx context.Context, es []*ent.Exit, admin bool, viewerID int) ([]gin.H, error) {
	listCtx, err := s.withExitGateProbeCache(ctx, es)
	if err != nil {
		return nil, err
	}
	items := make([]gin.H, 0, len(es))
	for _, e := range es {
		v, err := s.exitResourceView(listCtx, e)
		if err != nil {
			return nil, err
		}
		if admin {
			exitAssetAdminFields(v, e)
			if err = s.exitShaperAdminFields(listCtx, v, e); err != nil {
				return nil, err
			}
		} else {
			s.sanitizeMemberExitView(listCtx, v, e, viewerID)
		}
		items = append(items, v)
	}
	return items, nil
}
