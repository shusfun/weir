package xray

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	defaultStatsServer   = "127.0.0.1:10085"
	defaultEngineName    = "xray"
	defaultStatsService  = "xray.app.stats.command.StatsService"
	maxGRPCResponseBytes = 8 << 20
	maxOnlineListEntries = 10000
	maxProbeCachePIDs    = 64
	maxStatsTransports   = 16
)

// DefaultStatsRPCTimeout caps a single StatsService RPC so a stalled core
// cannot block Gate's 2s live or 10s meter collection loops indefinitely.
const DefaultStatsRPCTimeout = 3 * time.Second

// StatsRPCError records the gRPC method, stage, and reason code of a failed
// StatsService call without exposing upstream response text.
type StatsRPCError struct {
	Method string
	Stage  string
	Code   string
	Err    error
}

func (e *StatsRPCError) Error() string {
	return fmt.Sprintf("stats grpc %s [%s]: %s", e.Method, e.Stage, e.Code)
}

func (e *StatsRPCError) Unwrap() error { return e.Err }

type statsTransportPool struct {
	mu         sync.Mutex
	transports map[string]*http.Transport
	order      []string
}

var sharedStatsTransports statsTransportPool

func newH2CStatsTransport(dialAddr string) *http.Transport {
	protos := new(http.Protocols)
	protos.SetUnencryptedHTTP2(true)
	dialer := &net.Dialer{
		Timeout:   2 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	return &http.Transport{
		Protocols:           protos,
		MaxIdleConnsPerHost: 2,
		IdleConnTimeout:     90 * time.Second,
		DialContext: func(dctx context.Context, _, _ string) (net.Conn, error) {
			return dialer.DialContext(dctx, "tcp", dialAddr)
		},
	}
}

func (p *statsTransportPool) get(dialAddr string) *http.Transport {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.transports == nil {
		p.transports = make(map[string]*http.Transport)
	}
	if tr, ok := p.transports[dialAddr]; ok {
		return tr
	}
	for len(p.transports) >= maxStatsTransports && len(p.order) > 0 {
		evictAddr := p.order[0]
		p.order = p.order[1:]
		if old, ok := p.transports[evictAddr]; ok {
			delete(p.transports, evictAddr)
			old.CloseIdleConnections()
		}
	}
	tr := newH2CStatsTransport(dialAddr)
	p.transports[dialAddr] = tr
	p.order = append(p.order, dialAddr)
	return tr
}

func (p *statsTransportPool) closeAddr(dialAddr string) {
	p.mu.Lock()
	tr, ok := p.transports[dialAddr]
	if ok {
		delete(p.transports, dialAddr)
		p.order = slices.DeleteFunc(p.order, func(s string) bool { return s == dialAddr })
	}
	p.mu.Unlock()
	if ok {
		tr.CloseIdleConnections()
	}
}

func (p *statsTransportPool) closeAll() {
	p.mu.Lock()
	all := p.transports
	p.transports = nil
	p.order = nil
	p.mu.Unlock()
	for _, tr := range all {
		tr.CloseIdleConnections()
	}
}

// CloseStatsTransport closes idle connections and removes the pooled h2c
// transport for addr. Safe to call concurrently with active RPCs.
func CloseStatsTransport(addr string) {
	_, dialAddr, err := resolveStatsEndpoint(addr)
	if err != nil {
		return
	}
	sharedStatsTransports.closeAddr(dialAddr)
}

// CloseStatsTransports closes idle connections for all pooled h2c transports.
func CloseStatsTransports() {
	sharedStatsTransports.closeAll()
}

// ErrUnimplemented is returned when the core StatsService replies with gRPC
// status 12 (UNIMPLEMENTED).
var ErrUnimplemented = errors.New("grpc_unimplemented")

// OnlineUsersProbeCache remembers core process PIDs whose StatsService does not
// implement GetAllOnlineUsers, avoiding repeated unsupported RPCs per poll.
type OnlineUsersProbeCache struct {
	mu          sync.Mutex
	unsupported map[int]struct{}
}

// IsUnsupported reports whether pid was previously marked unsupported.
func (c *OnlineUsersProbeCache) IsUnsupported(pid int) bool {
	if c == nil || pid <= 0 {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	_, found := c.unsupported[pid]
	return found
}

// MarkUnsupported records pid as lacking GetAllOnlineUsers support while
// bounding memory to maxProbeCachePIDs entries.
func (c *OnlineUsersProbeCache) MarkUnsupported(pid int) {
	if c == nil || pid <= 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.unsupported == nil {
		c.unsupported = make(map[int]struct{})
	}
	if _, exists := c.unsupported[pid]; !exists && len(c.unsupported) >= maxProbeCachePIDs {
		clear(c.unsupported)
	}
	c.unsupported[pid] = struct{}{}
}

// PruneExcept drops every cached PID other than keepPID. Passing a non-positive
// keepPID clears the cache completely.
func (c *OnlineUsersProbeCache) PruneExcept(keepPID int) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if keepPID <= 0 {
		clear(c.unsupported)
		return
	}
	if _, keep := c.unsupported[keepPID]; keep {
		c.unsupported = map[int]struct{}{keepPID: {}}
		return
	}
	clear(c.unsupported)
}

type grpcRoundTripper interface {
	RoundTrip(*http.Request) (*http.Response, error)
}

// GRPCStatsClient calls a local v2ray-compatible StatsService over cleartext
// HTTP/2 (h2c) using a minimal protobuf/gRPC wire layer. Transports created by
// NewGRPCStatsClient* are pooled per dial address and released via
// CloseStatsTransport / CloseStatsTransports.
type GRPCStatsClient struct {
	addr      string
	dialAddr  string
	baseURL   string
	service   string
	engine    string
	transport grpcRoundTripper
	pooled    bool
	timeout   time.Duration
}

// NewGRPCStatsClient creates a client for the default xray engine and service.
func NewGRPCStatsClient(ctx context.Context, addr string) (*GRPCStatsClient, error) {
	return NewGRPCStatsClientWithEngineAndService(ctx, addr, defaultEngineName, defaultStatsService)
}

// NewGRPCStatsClientWithEngineAndService creates a client targeting an explicit
// engine label and gRPC service name.
func NewGRPCStatsClientWithEngineAndService(ctx context.Context, addr, engine, service string) (*GRPCStatsClient, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	engine = strings.TrimSpace(engine)
	if engine == "" {
		engine = defaultEngineName
	}
	service = strings.Trim(strings.TrimSpace(service), "/")
	if service == "" {
		service = defaultStatsService
	}
	origin, dialAddr, err := resolveStatsEndpoint(addr)
	if err != nil {
		return nil, err
	}
	return &GRPCStatsClient{
		addr:      addr,
		dialAddr:  dialAddr,
		baseURL:   origin,
		service:   service,
		engine:    engine,
		transport: sharedStatsTransports.get(dialAddr),
		pooled:    true,
		timeout:   DefaultStatsRPCTimeout,
	}, nil
}

// QueryTrafficStats fetches all ">>>traffic>>>" counters without resetting them.
func (c *GRPCStatsClient) QueryTrafficStats(ctx context.Context) ([]TrafficStat, error) {
	payload, err := c.invoke(ctx, "QueryStats", marshalNamedResetRequest(">>>traffic>>>", false))
	if err != nil {
		return nil, err
	}
	samples, err := unmarshalQueryStatsResponse(payload)
	if err != nil {
		return nil, errors.New("stats grpc QueryStats: decode_error")
	}
	return foldCounters(c.engine, samples), nil
}

// GetStatsOnlineIpList returns source IPs currently tracked as online for
// statsKey. Callers must keep returned addresses ephemeral in memory.
func (c *GRPCStatsClient) GetStatsOnlineIpList(ctx context.Context, statsKey string) ([]string, error) {
	name := statsKey
	if !strings.Contains(name, ">>>") {
		name = "user>>>" + statsKey + ">>>online"
	}
	payload, err := c.invoke(ctx, "GetStatsOnlineIpList", marshalNamedResetRequest(name, false))
	if err != nil {
		return nil, err
	}
	ips, err := unmarshalOnlineIPListResponse(payload, maxOnlineListEntries)
	if err != nil {
		return nil, errors.New("stats grpc GetStatsOnlineIpList: decode_error")
	}
	return ips, nil
}

// GetAllOnlineUsers lists stats keys with active online sessions (Xray v26.1.23+).
func (c *GRPCStatsClient) GetAllOnlineUsers(ctx context.Context) ([]string, error) {
	payload, err := c.invoke(ctx, "GetAllOnlineUsers", nil)
	if err != nil {
		return nil, err
	}
	users, err := unmarshalOnlineUsersResponse(payload, maxOnlineListEntries)
	if err != nil {
		return nil, errors.New("stats grpc GetAllOnlineUsers: decode_error")
	}
	return users, nil
}

// Close releases idle HTTP/2 connections for unpooled transports. Pooled
// transports stay alive for reuse and are released via CloseStatsTransport or
// CloseStatsTransports.
func (c *GRPCStatsClient) Close() error {
	if c.pooled {
		return nil
	}
	if tr, ok := c.transport.(*http.Transport); ok {
		tr.CloseIdleConnections()
	}
	return nil
}

func (c *GRPCStatsClient) invoke(ctx context.Context, method string, body []byte) ([]byte, error) {
	timeout := c.timeout
	if timeout <= 0 {
		timeout = DefaultStatsRPCTimeout
	}
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	endpoint := c.baseURL + "/" + c.service + "/" + method
	req, err := http.NewRequestWithContext(callCtx, http.MethodPost, endpoint, bytes.NewReader(packGRPCMessage(body)))
	if err != nil {
		return nil, &StatsRPCError{Method: method, Stage: "build_request", Code: "stats_grpc_request_invalid", Err: err}
	}
	req.Header.Set("Content-Type", "application/grpc")
	req.Header.Set("TE", "trailers")
	req.Header.Set("Grpc-Encoding", "identity")
	req.Header.Set("Grpc-Accept-Encoding", "identity")

	resp, err := c.transport.RoundTrip(req)
	if err != nil {
		if errors.Is(callCtx.Err(), context.DeadlineExceeded) {
			return nil, &StatsRPCError{Method: method, Stage: "round_trip", Code: "timeout", Err: context.DeadlineExceeded}
		}
		if errors.Is(callCtx.Err(), context.Canceled) {
			return nil, &StatsRPCError{Method: method, Stage: "round_trip", Code: "canceled", Err: context.Canceled}
		}
		return nil, errors.New("stats_grpc_unavailable")
	}
	defer resp.Body.Close()

	// Drain up to limit+1 so oversized responses are detected without unbounded allocation.
	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, maxGRPCResponseBytes+1))
	if resp.StatusCode != http.StatusOK {
		if readErr != nil {
			return nil, fmt.Errorf("stats grpc %s: http %d: read_error", method, resp.StatusCode)
		}
		return nil, fmt.Errorf("stats grpc %s: http %d", method, resp.StatusCode)
	}
	if readErr != nil {
		if errors.Is(callCtx.Err(), context.DeadlineExceeded) {
			return nil, &StatsRPCError{Method: method, Stage: "read_body", Code: "timeout", Err: context.DeadlineExceeded}
		}
		return nil, fmt.Errorf("stats grpc %s: read_error", method)
	}
	if len(raw) > maxGRPCResponseBytes {
		return nil, fmt.Errorf("stats grpc %s: response_limit", method)
	}

	grpcStatus := resp.Trailer.Get("Grpc-Status")
	// Trailers-only responses (e.g. missing service or unimplemented method) put Grpc-Status in headers.
	if grpcStatus == "" {
		grpcStatus = resp.Header.Get("Grpc-Status")
	}
	if grpcStatus != "0" {
		if grpcStatus == "12" {
			return nil, fmt.Errorf("stats grpc %s: %w", method, ErrUnimplemented)
		}
		return nil, fmt.Errorf("stats grpc %s: grpc_status_%s", method, cleanGRPCStatusCode(grpcStatus))
	}

	msgs, err := unpackGRPCMessages(raw)
	if err != nil {
		return nil, fmt.Errorf("stats grpc %s: invalid_frame", method)
	}
	if len(msgs) != 1 {
		return nil, fmt.Errorf("stats grpc %s: expected_one_response", method)
	}
	return msgs[0], nil
}

func resolveStatsEndpoint(addr string) (origin, dialAddr string, err error) {
	trimmed := strings.TrimSpace(addr)
	if trimmed == "" {
		trimmed = defaultStatsServer
	}
	switch {
	case strings.HasPrefix(trimmed, "unix:"):
		return "", "", errors.New("stats grpc: unix socket transport is not supported")
	case strings.HasPrefix(trimmed, "http://"):
		parsed, err := url.Parse(trimmed)
		if err != nil || strings.TrimSpace(parsed.Host) == "" {
			return "", "", errors.New("stats grpc: invalid http endpoint")
		}
		return "http://" + parsed.Host, parsed.Host, nil
	case strings.HasPrefix(trimmed, "tcp:"):
		dialAddr = strings.TrimSpace(strings.TrimPrefix(trimmed, "tcp:"))
	default:
		dialAddr = trimmed
	}
	if dialAddr == "" {
		return "", "", errors.New("stats grpc: empty endpoint address")
	}
	return "http://" + dialAddr, dialAddr, nil
}

func cleanGRPCStatusCode(raw string) string {
	code := strings.TrimSpace(raw)
	if len(code) == 0 || len(code) > 4 {
		return "unknown"
	}
	for i := 0; i < len(code); i++ {
		if code[i] < '0' || code[i] > '9' {
			return "unknown"
		}
	}
	return code
}
