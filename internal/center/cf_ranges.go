package center

// 本文件管理 Cloudflare IP 段：内置快照、远端拉取、定期刷新与 KV 持久化。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/shusfun/weir/packages/contracts"
)

const (
	cfRangesKVKey          = "cf-ranges:state"
	cfRangesRefreshEvery   = 6 * time.Hour
	cfRangesRetryAfter     = 30 * time.Minute
	cfRangesStaleAfter     = 24 * time.Hour
	cfRangesKVCacheTTL     = 5 * time.Minute
	cfRangesKVErrorBackoff = 30 * time.Second
	cfRangesMinPrefixes    = 10
	cfRangesSourceBuiltin  = "builtin"
	cfRangesSourceRemote   = "cloudflare"
	cfRangesHTTPTimeout    = 10 * time.Second
)

var (
	errCFRangesCorrupt = errors.New("invalid cf ranges record")

	builtinCFRangesOnce sync.Once
	builtinCFRangesVal  *cfRangeSet
	activeCFRanges      atomic.Pointer[cfRangeSet]
)

// cfRangeSet 是不可变的 Cloudflare IP 段快照；loadedAt 用于多实例 KV 懒加载缓存过期判断。
type cfRangeSet struct {
	prefixes  []netip.Prefix
	source    string
	etag      string
	fetchedAt time.Time
	loadedAt  time.Time
	cacheTTL  time.Duration
}

func (rs *cfRangeSet) effectiveCacheTTL() time.Duration {
	if rs != nil && rs.cacheTTL > 0 {
		return rs.cacheTTL
	}
	return cfRangesKVCacheTTL
}

func (rs *cfRangeSet) contains(addr netip.Addr) bool {
	if rs == nil || !addr.IsValid() {
		return false
	}
	addr = addr.Unmap()
	for _, p := range rs.prefixes {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

// cfRangesRecord 持久化在 KV 键 cf-ranges:state 下，供多实例共享与重启恢复。
type cfRangesRecord struct {
	Prefixes  []string  `json:"prefixes,omitempty"`
	Source    string    `json:"source,omitempty"`
	ETag      string    `json:"etag,omitempty"`
	FetchedAt time.Time `json:"fetched_at,omitempty"`
	FailedAt  time.Time `json:"failed_at,omitempty"`
	LastError string    `json:"last_error,omitempty"`
}

func builtinCFRangeSet() *cfRangeSet {
	builtinCFRangesOnce.Do(func() {
		builtinCFRangesVal = &cfRangeSet{
			prefixes: contracts.DefaultCloudflarePrefixes(),
			source:   cfRangesSourceBuiltin,
		}
	})
	return builtinCFRangesVal
}

func currentCFRanges() *cfRangeSet {
	if rs := activeCFRanges.Load(); rs != nil {
		return rs
	}
	return builtinCFRangeSet()
}

func setGlobalCFRanges(rs *cfRangeSet) {
	if rs == nil {
		activeCFRanges.Store(nil)
		return
	}
	activeCFRanges.Store(rs)
}

func (s *Server) storeCFRanges(rs *cfRangeSet) {
	s.cfEdge.ranges.Store(rs)
	setGlobalCFRanges(rs)
}

func (s *Server) readCFRangesRecord(ctx context.Context) (cfRangesRecord, bool, error) {
	st, ready := s.storeSnapshot()
	if !ready {
		return cfRangesRecord{}, false, nil
	}
	raw, ok, err := st.KV.Get(ctx, cfRangesKVKey)
	if err != nil || !ok {
		return cfRangesRecord{}, ok, err
	}
	var rec cfRangesRecord
	if err := json.Unmarshal([]byte(raw), &rec); err != nil {
		return cfRangesRecord{}, false, fmt.Errorf("%w: %w", errCFRangesCorrupt, err)
	}
	return rec, true, nil
}

func (s *Server) writeCFRangesRecord(ctx context.Context, rec cfRangesRecord) error {
	st, ready := s.storeSnapshot()
	if !ready {
		return errors.New("store not ready")
	}
	data, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	return st.KV.Set(ctx, cfRangesKVKey, string(data), 0)
}

func parseCFRangePrefixes(raws []string) ([]netip.Prefix, []string, error) {
	if len(raws) < cfRangesMinPrefixes {
		return nil, nil, fmt.Errorf("cf ranges count %d < %d", len(raws), cfRangesMinPrefixes)
	}
	prefixes := make([]netip.Prefix, 0, len(raws))
	strs := make([]string, 0, len(raws))
	for _, raw := range raws {
		p, err := netip.ParsePrefix(strings.TrimSpace(raw))
		if err != nil || !p.IsValid() {
			return nil, nil, fmt.Errorf("invalid cf cidr %q", raw)
		}
		p = p.Masked()
		prefixes = append(prefixes, p)
		strs = append(strs, p.String())
	}
	return prefixes, strs, nil
}

func (s *Server) cfRanges(ctx context.Context) *cfRangeSet {
	wallNow := time.Now()
	if rs := s.cfEdge.ranges.Load(); rs != nil && !rs.loadedAt.IsZero() && wallNow.Sub(rs.loadedAt) < rs.effectiveCacheTTL() {
		return rs
	}
	st, ready := s.storeSnapshot()
	if !ready || st == nil {
		if rs := s.cfEdge.ranges.Load(); rs != nil {
			return rs
		}
		return builtinCFRangeSet()
	}
	s.cfEdge.rangesMu.Lock()
	defer s.cfEdge.rangesMu.Unlock()
	wallNow = time.Now()
	if rs := s.cfEdge.ranges.Load(); rs != nil && !rs.loadedAt.IsZero() && wallNow.Sub(rs.loadedAt) < rs.effectiveCacheTTL() {
		return rs
	}
	nextTTL := cfRangesKVCacheTTL
	rec, ok, err := s.readCFRangesRecord(ctx)
	if err != nil {
		operationStage(ctx, "cf.edge.ranges.load")(err)
		nextTTL = cfRangesKVErrorBackoff
	} else if ok && len(rec.Prefixes) > 0 {
		if prefixes, _, parseErr := parseCFRangePrefixes(rec.Prefixes); parseErr == nil {
			next := &cfRangeSet{
				prefixes:  prefixes,
				source:    firstNonEmpty(rec.Source, cfRangesSourceRemote),
				etag:      rec.ETag,
				fetchedAt: rec.FetchedAt,
				loadedAt:  wallNow,
				cacheTTL:  cfRangesKVCacheTTL,
			}
			s.storeCFRanges(next)
			return next
		} else {
			operationStage(ctx, "cf.edge.ranges.load")(parseErr)
			nextTTL = cfRangesKVErrorBackoff
		}
	}
	// KV 为空、损坏或暂不可读时保留现有集合（启动初值为内置快照）；失败使用短退避，成功或空记录维持 5 分钟缓存窗口。
	base := s.cfEdge.ranges.Load()
	if base == nil {
		base = builtinCFRangeSet()
	}
	cached := &cfRangeSet{
		prefixes:  base.prefixes,
		source:    base.source,
		etag:      base.etag,
		fetchedAt: base.fetchedAt,
		loadedAt:  wallNow,
		cacheTTL:  nextTTL,
	}
	s.storeCFRanges(cached)
	return cached
}

func sanitizeCFRangeErr(err error) string {
	if err == nil {
		return ""
	}
	msg := strings.TrimSpace(redact(err.Error()))
	if len(msg) > 240 {
		msg = msg[:240]
	}
	return msg
}

func (s *Server) fetchCFRanges(ctx context.Context) ([]netip.Prefix, []string, string, error) {
	base := firstNonEmpty(s.cfAPIBase, "https://api.cloudflare.com/client/v4")
	endpoint := strings.TrimRight(base, "/") + "/ips"
	reqCtx, cancel := context.WithTimeout(ctx, cfRangesHTTPTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, nil, "", err
	}
	client := http.Client{
		Timeout:       cfRangesHTTPTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, nil, "", err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, nil, "", fmt.Errorf("cloudflare ips status %d", resp.StatusCode)
	}
	var payload struct {
		Success bool `json:"success"`
		Result  struct {
			IPv4CIDRs []string `json:"ipv4_cidrs"`
			IPv6CIDRs []string `json:"ipv6_cidrs"`
			ETag      string   `json:"etag"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, nil, "", fmt.Errorf("decode cloudflare ips: %w", err)
	}
	if !payload.Success {
		return nil, nil, "", errors.New("cloudflare ips returned success=false")
	}
	all := make([]string, 0, len(payload.Result.IPv4CIDRs)+len(payload.Result.IPv6CIDRs))
	all = append(all, payload.Result.IPv4CIDRs...)
	all = append(all, payload.Result.IPv6CIDRs...)
	prefixes, strs, err := parseCFRangePrefixes(all)
	if err != nil {
		return nil, nil, "", err
	}
	return prefixes, strs, strings.TrimSpace(payload.Result.ETag), nil
}

// refreshCFRanges 由维护循环在 maintenance 锁内调用；按成功 6 小时、失败 30 分钟内部节流。
func (s *Server) refreshCFRanges(ctx context.Context, now time.Time) (err error) {
	if _, ready := s.storeSnapshot(); !ready {
		return nil
	}
	rec, _, readErr := s.readCFRangesRecord(ctx)
	recCorrupt := errors.Is(readErr, errCFRangesCorrupt)
	if readErr != nil {
		if !recCorrupt {
			// 临时读 KV 失败时直接返回，避免后续拉取失败时用空段覆盖已保存记录。
			return readErr
		}
		// 记录损坏时允许继续尝试远端刷新恢复；拉取失败时禁止写空段覆盖 KV。
		rec = cfRangesRecord{}
	}
	nowUTC := now.UTC()
	if !rec.FetchedAt.IsZero() && nowUTC.Sub(rec.FetchedAt) < cfRangesRefreshEvery {
		return nil
	}
	if !rec.FailedAt.IsZero() && rec.FailedAt.After(rec.FetchedAt) && nowUTC.Sub(rec.FailedAt) < cfRangesRetryAfter {
		return nil
	}
	finish := operationStage(ctx, "cf.edge.ranges.refresh")
	defer func() { finish(err) }()

	prefixes, strs, etag, fetchErr := s.fetchCFRanges(ctx)
	if fetchErr != nil {
		if recCorrupt {
			return fetchErr
		}
		rec.FailedAt = nowUTC
		rec.LastError = sanitizeCFRangeErr(fetchErr)
		if writeErr := s.writeCFRangesRecord(ctx, rec); writeErr != nil {
			return fmt.Errorf("%w (persist failed: %v)", fetchErr, writeErr)
		}
		return fetchErr
	}
	nextRec := cfRangesRecord{
		Prefixes:  strs,
		Source:    cfRangesSourceRemote,
		ETag:      etag,
		FetchedAt: nowUTC,
	}
	if writeErr := s.writeCFRangesRecord(ctx, nextRec); writeErr != nil {
		return writeErr
	}
	s.storeCFRanges(&cfRangeSet{
		prefixes:  prefixes,
		source:    cfRangesSourceRemote,
		etag:      etag,
		fetchedAt: nowUTC,
		loadedAt:  time.Now(),
	})
	return nil
}
