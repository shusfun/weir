package center

// 本文件维护唯一的活跃 Gate IP 目录：解析 public_host、按 GateID 沿用旧地址、缓存与退避。

import (
	"context"
	"errors"
	"net/netip"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/gate"
)

const (
	cfEdgeGateIPsCacheTTL    = 30 * time.Second
	cfEdgeGateIPsRetryAfter  = 5 * time.Second
	cfGateResolveTimeout     = 2 * time.Second
	gateIPDirMaxStaleRetries = 3
)

var errGateIPDirectoryStaleRetryExhausted = errors.New("gate IP directory stale retry exhausted")

// gateIPEntry 是一台活跃 Gate 的全部公网地址。
type gateIPEntry struct {
	GateID int
	Name   string
	Addrs  []netip.Addr // 该 Gate public_host 解析出的全部地址（A 与 AAAA 都要），已规范化（Unmap）
}

// gateIPDirectory 是一次成功加载的目录快照（只读，替换时整体换指针或在锁内拷贝）。
type gateIPDirectory struct {
	Entries          []gateIPEntry
	byAddr           map[netip.Addr]int // 地址 -> GateID；同一地址被多台占用时取 GateID 最小者
	byID             map[int]gateIPEntry
	ActiveGateCount  int
	UnresolvedActive int // 活跃但 public_host 一个地址都没解析出来的台数
	At               time.Time
}

func (d *gateIPDirectory) Lookup(addr netip.Addr) (gateIPEntry, bool) {
	if d == nil || !addr.IsValid() {
		return gateIPEntry{}, false
	}
	gid, ok := d.byAddr[addr.Unmap()]
	if !ok {
		return gateIPEntry{}, false
	}
	entry, ok := d.byID[gid]
	if !ok {
		return gateIPEntry{}, false
	}
	entry.Addrs = cloneAddrs(entry.Addrs)
	return entry, true
}

func (d *gateIPDirectory) AllAddrs() []netip.Addr {
	if d == nil || len(d.Entries) == 0 {
		return []netip.Addr{}
	}
	seen := make(map[netip.Addr]struct{}, len(d.byAddr))
	out := make([]netip.Addr, 0, len(d.byAddr))
	for _, entry := range d.Entries {
		for _, addr := range entry.Addrs {
			if !addr.IsValid() {
				continue
			}
			addr = addr.Unmap()
			if _, exists := seen[addr]; exists {
				continue
			}
			seen[addr] = struct{}{}
			out = append(out, addr)
		}
	}
	return out
}

func (d *gateIPDirectory) gateName(gateID int) string {
	if d == nil {
		return ""
	}
	return d.byID[gateID].Name
}

type gateResolveFailure struct {
	GateID int
	Name   string
	Host   string
	Err    string
}

// invalidateGateIPDirectory 让下一次读取重新加载（不清空旧快照：加载失败时仍按「加载过则沿用旧值」处理）。
func (s *Server) invalidateGateIPDirectory() {
	if s == nil {
		return
	}
	s.cfEdge.mu.Lock()
	s.cfEdge.gateAt = time.Time{}
	s.cfEdge.gateRetryAt = time.Time{}
	s.cfEdge.gateGen++
	s.cfEdge.mu.Unlock()
}

func (s *Server) gateResolveFailureSnapshot() ([]gateResolveFailure, time.Time) {
	if s == nil {
		return nil, time.Time{}
	}
	s.cfEdge.mu.Lock()
	defer s.cfEdge.mu.Unlock()
	if len(s.cfEdge.gateResolveFailures) == 0 {
		return nil, time.Time{}
	}
	out := make([]gateResolveFailure, len(s.cfEdge.gateResolveFailures))
	copy(out, s.cfEdge.gateResolveFailures)
	return out, s.cfEdge.gateResolveFailedAt
}

func cloneAddrs(src []netip.Addr) []netip.Addr {
	out := make([]netip.Addr, len(src))
	copy(out, src)
	return out
}

func gateIPsBackoff(failCount int) time.Duration {
	shift := failCount
	if shift > 3 {
		shift = 3
	}
	d := cfEdgeGateIPsRetryAfter << shift
	if d > cfEdgeGateIPsCacheTTL {
		return cfEdgeGateIPsCacheTTL
	}
	return d
}

type gateDirResult struct {
	dir   *gateIPDirectory
	known bool
}

func (s *Server) lookupGateHostAddrs(ctx context.Context, host string) ([]netip.Addr, error) {
	resolveCtx, cancel := context.WithTimeout(ctx, cfGateResolveTimeout)
	defer cancel()
	ips, err := s.lookupPublicHostFn()(resolveCtx, host)
	if err != nil {
		return nil, err
	}
	seen := make(map[netip.Addr]struct{}, len(ips))
	out := make([]netip.Addr, 0, len(ips))
	for _, ip := range ips {
		addr, ok := netip.AddrFromSlice(ip)
		if !ok || !addr.IsValid() {
			continue
		}
		addr = addr.Unmap()
		if _, exists := seen[addr]; exists {
			continue
		}
		seen[addr] = struct{}{}
		out = append(out, addr)
	}
	return out, nil
}

// gateIPDirectorySnapshot 返回目录与是否已知；known=false 仅表示冷启动后从未成功加载过（保持 EF-BE2 语义）。
func (s *Server) gateIPDirectorySnapshot(ctx context.Context) (*gateIPDirectory, bool) {
	now := time.Now()
	s.cfEdge.mu.Lock()
	if !s.cfEdge.gateRetryAt.IsZero() {
		if now.Before(s.cfEdge.gateRetryAt) {
			dir, loaded := s.cfEdge.gateDir, s.cfEdge.gateLoaded
			s.cfEdge.mu.Unlock()
			return dir, loaded
		}
	} else if s.cfEdge.gateLoaded && !s.cfEdge.gateAt.IsZero() && now.Sub(s.cfEdge.gateAt) < cfEdgeGateIPsCacheTTL {
		dir := s.cfEdge.gateDir
		s.cfEdge.mu.Unlock()
		return dir, true
	}
	s.cfEdge.mu.Unlock()

	refreshCtx, cancelRefresh := context.WithTimeout(context.WithoutCancel(ctx), s.edgeRefreshTimeout())
	defer cancelRefresh()
	v, _, _ := s.cfEdge.gateFlight.Do("gate-ips", func() (any, error) {
		for attempt := 0; ; attempt++ {
			now := time.Now()
			s.cfEdge.mu.Lock()
			if !s.cfEdge.gateRetryAt.IsZero() {
				if now.Before(s.cfEdge.gateRetryAt) {
					dir, loaded := s.cfEdge.gateDir, s.cfEdge.gateLoaded
					s.cfEdge.mu.Unlock()
					return gateDirResult{dir: dir, known: loaded}, nil
				}
			} else if s.cfEdge.gateLoaded && !s.cfEdge.gateAt.IsZero() && now.Sub(s.cfEdge.gateAt) < cfEdgeGateIPsCacheTTL {
				dir := s.cfEdge.gateDir
				s.cfEdge.mu.Unlock()
				return gateDirResult{dir: dir, known: true}, nil
			}
			prevDir := s.cfEdge.gateDir
			gen := s.cfEdge.gateGen
			s.cfEdge.mu.Unlock()

			recordFailure := func(failures []gateResolveFailure) gateDirResult {
				s.cfEdge.mu.Lock()
				if s.cfEdge.gateGen == gen {
					backoff := gateIPsBackoff(s.cfEdge.gateFailCount)
					s.cfEdge.gateFailCount++
					s.cfEdge.gateRetryAt = time.Now().Add(backoff)
					if len(failures) > 0 {
						s.cfEdge.gateResolveFailures = failures
						s.cfEdge.gateResolveFailedAt = time.Now().UTC()
					}
				}
				dir, loaded := s.cfEdge.gateDir, s.cfEdge.gateLoaded
				s.cfEdge.mu.Unlock()
				return gateDirResult{dir: dir, known: loaded}
			}

			st, ready := s.storeSnapshot()
			if !ready {
				return recordFailure(nil), nil
			}
			gates, err := st.Ent.Gate.Query().
				Where(gate.StatusEQ(gate.StatusActive)).
				Select(gate.FieldID, gate.FieldName, gate.FieldPublicHost).
				Order(ent.Asc(gate.FieldID)).
				All(refreshCtx)
			if err != nil {
				operationStage(refreshCtx, "cf.edge.gates_unavailable")(err)
				return recordFailure(nil), nil
			}

			entries := make([]gateIPEntry, 0, len(gates))
			byAddr := make(map[netip.Addr]int, len(gates))
			byID := make(map[int]gateIPEntry, len(gates))
			var (
				resolveErrs int
				failedHosts []gateResolveFailure
				unresolved  int
				totalAddrs  int
			)
			for _, g := range gates {
				h := normalizeEdgeHost(g.PublicHost)
				entry := gateIPEntry{GateID: g.ID, Name: g.Name}
				if h == "" {
					unresolved++
					entries = append(entries, entry)
					byID[g.ID] = entry
					continue
				}
				if addr, parseErr := netip.ParseAddr(h); parseErr == nil {
					addr = addr.Unmap()
					entry.Addrs = []netip.Addr{addr}
					entries = append(entries, entry)
					byID[g.ID] = entry
					if _, exists := byAddr[addr]; !exists {
						byAddr[addr] = g.ID
					}
					totalAddrs++
					continue
				}
				var (
					addrs      []netip.Addr
					resolveErr error
				)
				if ctxErr := refreshCtx.Err(); ctxErr != nil {
					resolveErr = ctxErr
				} else {
					addrs, resolveErr = s.lookupGateHostAddrs(refreshCtx, h)
				}
				if resolveErr != nil {
					resolveErrs++
					failedHosts = append(failedHosts, gateResolveFailure{
						GateID: g.ID,
						Name:   g.Name,
						Host:   h,
						Err:    sanitizeCFRangeErr(resolveErr),
					})
					operationStage(refreshCtx, "cf.edge.gate_resolve", "host", h, "gate_id", g.ID)(resolveErr)
					// 热态部分解析失败：按 GateID 从旧目录沿用该 Gate 上次解析到的地址。
					if prevDir != nil {
						if prev, ok := prevDir.byID[g.ID]; ok && len(prev.Addrs) > 0 {
							entry.Addrs = cloneAddrs(prev.Addrs)
						}
					}
				} else {
					entry.Addrs = addrs
				}
				if len(entry.Addrs) == 0 {
					unresolved++
				} else {
					for _, addr := range entry.Addrs {
						if _, exists := byAddr[addr]; !exists {
							byAddr[addr] = g.ID
						}
					}
					totalAddrs += len(entry.Addrs)
				}
				entries = append(entries, entry)
				byID[g.ID] = entry
			}

			loadedAt := time.Now()
			dir := &gateIPDirectory{
				Entries:          entries,
				byAddr:           byAddr,
				byID:             byID,
				ActiveGateCount:  len(gates),
				UnresolvedActive: unresolved,
				At:               loadedAt.UTC(),
			}

			s.cfEdge.mu.Lock()
			if s.cfEdge.gateGen != gen {
				existing, loaded := s.cfEdge.gateDir, s.cfEdge.gateLoaded
				curGen := s.cfEdge.gateGen
				s.cfEdge.mu.Unlock()
				if attempt < gateIPDirMaxStaleRetries {
					continue
				}
				operationStage(refreshCtx, "gate_ip_directory.stale_retry_exhausted",
					"gen", gen, "current_gen", curGen, "retries", attempt, "loaded", loaded)(errGateIPDirectoryStaleRetryExhausted)
				if loaded {
					return gateDirResult{dir: existing, known: true}, nil
				}
				return gateDirResult{dir: nil, known: false}, nil
			}
			// 只在冷启动时拒收全失败结果；热态下新目录已按 GateID 沿用旧地址，且必须替换掉已删除 Gate 的条目。
			if totalAddrs == 0 && resolveErrs > 0 && !s.cfEdge.gateLoaded {
				backoff := gateIPsBackoff(s.cfEdge.gateFailCount)
				s.cfEdge.gateFailCount++
				s.cfEdge.gateRetryAt = loadedAt.Add(backoff)
				s.cfEdge.gateResolveFailures = failedHosts
				s.cfEdge.gateResolveFailedAt = loadedAt.UTC()
				existing, loaded := s.cfEdge.gateDir, s.cfEdge.gateLoaded
				s.cfEdge.mu.Unlock()
				return gateDirResult{dir: existing, known: loaded}, nil
			}
			s.cfEdge.gateDir = dir
			s.cfEdge.gateLoaded = true
			if resolveErrs > 0 {
				backoff := gateIPsBackoff(s.cfEdge.gateFailCount)
				s.cfEdge.gateFailCount++
				s.cfEdge.gateAt = time.Time{}
				s.cfEdge.gateRetryAt = loadedAt.Add(backoff)
				s.cfEdge.gateResolveFailures = failedHosts
				s.cfEdge.gateResolveFailedAt = loadedAt.UTC()
			} else {
				s.cfEdge.gateAt = loadedAt
				s.cfEdge.gateRetryAt = time.Time{}
				s.cfEdge.gateFailCount = 0
				s.cfEdge.gateResolveFailures = nil
				s.cfEdge.gateResolveFailedAt = time.Time{}
			}
			s.cfEdge.mu.Unlock()
			return gateDirResult{dir: dir, known: true}, nil
		}
	})
	if res, ok := v.(gateDirResult); ok && res.known {
		return res.dir, true
	}
	return nil, false
}

// cachedGateIPs 返回活跃 Gate IP 快照及是否已知（false 表示冷启动后从未成功加载过）。
func (s *Server) cachedGateIPs(ctx context.Context) ([]netip.Addr, bool) {
	dir, known := s.gateIPDirectorySnapshot(ctx)
	if !known {
		return nil, false
	}
	return dir.AllAddrs(), true
}
