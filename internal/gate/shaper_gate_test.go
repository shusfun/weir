package gate

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shusfun/weir/packages/contracts"
)

// G10-1：排队上限严格小于 sing-box TCP 拨号超时，改错常量编译不过。
var _ [contracts.SingboxTCPConnectTimeoutMS - contracts.MaxExitShaperQueueMS - 1]byte

// —— 假时钟：只有 Advance 推进时间并触发到期的计时器 ——

type fakeShaperClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []*fakeShaperTimer
}

type fakeShaperTimer struct {
	clock    *fakeShaperClock
	deadline time.Time
	ch       chan time.Time
	stopped  bool
}

func newFakeShaperClock() *fakeShaperClock {
	return &fakeShaperClock{now: time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)}
}

func (c *fakeShaperClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeShaperClock) NewTimer(d time.Duration) shaperTimer {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := &fakeShaperTimer{clock: c, deadline: c.now.Add(d), ch: make(chan time.Time, 1)}
	c.timers = append(c.timers, t)
	return t
}

func (c *fakeShaperClock) pending() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, t := range c.timers {
		if !t.stopped {
			n++
		}
	}
	return n
}

func (c *fakeShaperClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	keep := c.timers[:0]
	for _, t := range c.timers {
		if t.stopped {
			continue
		}
		if !t.deadline.After(c.now) {
			t.stopped = true
			t.ch <- c.now
			continue
		}
		keep = append(keep, t)
	}
	c.timers = keep
	c.mu.Unlock()
}

func (t *fakeShaperTimer) C() <-chan time.Time { return t.ch }
func (t *fakeShaperTimer) Stop() bool {
	t.clock.mu.Lock()
	defer t.clock.mu.Unlock()
	was := !t.stopped
	t.stopped = true
	return was
}

// —— 假 TCP_INFO：按客户端本地端口设定内核报告的空闲毫秒与累计字节 ——

type fakeTCPInfo struct {
	idleMS uint32
	bytes  uint64
}

type fakeTCPInspector struct {
	mu    sync.Mutex
	infos map[int]fakeTCPInfo
}

func (f *fakeTCPInspector) set(client net.Conn, idle time.Duration, bytes uint64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.infos == nil {
		f.infos = map[int]fakeTCPInfo{}
	}
	f.infos[client.LocalAddr().(*net.TCPAddr).Port] = fakeTCPInfo{uint32(idle / time.Millisecond), bytes}
}

func (f *fakeTCPInspector) Idle(c *shaperConn, now time.Time) (time.Duration, bool) {
	f.mu.Lock()
	info, ok := f.infos[c.client.RemoteAddr().(*net.TCPAddr).Port]
	f.mu.Unlock()
	if !ok {
		return 0, false
	}
	return tcpInfoIdle(c, now, info.idleMS, info.idleMS, info.bytes), true
}

// —— 上游：最小 SOCKS5 服务，CONNECT 之后回显，UDP ASSOCIATE 只保持控制连接 ——

type fakeSOCKS5 struct {
	ln       net.Listener
	accepted atomic.Int64
}

func startFakeSOCKS5(t *testing.T) *fakeSOCKS5 {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &fakeSOCKS5{ln: ln}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			s.accepted.Add(1)
			go s.serve(c)
		}
	}()
	t.Cleanup(func() { _ = ln.Close() })
	return s
}

func (s *fakeSOCKS5) port() int { return s.ln.Addr().(*net.TCPAddr).Port }

func (s *fakeSOCKS5) serve(c net.Conn) {
	defer c.Close()
	var h [2]byte
	if _, err := io.ReadFull(c, h[:]); err != nil {
		return
	}
	methods := make([]byte, h[1])
	if _, err := io.ReadFull(c, methods); err != nil {
		return
	}
	if bytes.IndexByte(methods, 0x02) >= 0 {
		_, _ = c.Write([]byte{0x05, 0x02})
		var v [2]byte
		if _, err := io.ReadFull(c, v[:]); err != nil {
			return
		}
		user := make([]byte, v[1])
		if _, err := io.ReadFull(c, user); err != nil {
			return
		}
		var pl [1]byte
		if _, err := io.ReadFull(c, pl[:]); err != nil {
			return
		}
		pass := make([]byte, pl[0])
		if _, err := io.ReadFull(c, pass); err != nil {
			return
		}
		status := byte(0x00)
		if string(user) != "alice" || string(pass) != "s3cret" {
			status = 0x01
		}
		_, _ = c.Write([]byte{0x01, status})
		if status != 0 {
			return
		}
	} else {
		_, _ = c.Write([]byte{0x05, 0x00})
	}
	var req [4]byte
	if _, err := io.ReadFull(c, req[:]); err != nil {
		return
	}
	var skip int
	switch req[3] {
	case 0x01:
		skip = 4
	case 0x04:
		skip = 16
	case 0x03:
		var l [1]byte
		if _, err := io.ReadFull(c, l[:]); err != nil {
			return
		}
		skip = int(l[0])
	}
	if _, err := io.CopyN(io.Discard, c, int64(skip+2)); err != nil {
		return
	}
	_, _ = c.Write([]byte{0x05, 0x00, 0x00, 0x01, 127, 0, 0, 1, 0x10, 0x00})
	if req[1] == 0x03 {
		_, _ = io.Copy(io.Discard, c)
		return
	}
	_, _ = io.Copy(c, c)
}

// —— 客户端：完成 SOCKS5 握手后回显校验 ——

type shaperHarness struct {
	t     *testing.T
	clock *fakeShaperClock
	insp  *fakeTCPInspector
	up    *fakeSOCKS5
	svc   *shaperService
	spec  contracts.ExitShaperSpec
	dials atomic.Int64
}

func newShaperHarness(t *testing.T, edit func(*contracts.ExitShaperSpec)) *shaperHarness {
	t.Helper()
	h := &shaperHarness{t: t, clock: newFakeShaperClock(), insp: &fakeTCPInspector{}, up: startFakeSOCKS5(t)}
	h.spec = contracts.ExitShaperSpec{OutboundTag: "home", ListenPort: reserveDistinctPorts(t, 1)[0], UpstreamAddr: "127.0.0.1", UpstreamPort: h.up.port(), MaxConcurrency: 2, QueueMS: 1500, IdleEvictSec: 30, MaxTotalConns: 512}
	if edit != nil {
		edit(&h.spec)
	}
	d := &net.Dialer{}
	h.svc = &shaperService{clock: h.clock, inspector: h.insp, dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
		h.dials.Add(1)
		return d.DialContext(ctx, network, addr)
	}}
	if err := h.svc.Start([]contracts.ExitShaperSpec{h.spec}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.svc.Close)
	return h
}

func (h *shaperHarness) pool() *shaperPool { return h.svc.pool(h.spec.ListenPort) }

func (h *shaperHarness) raw() net.Conn {
	h.t.Helper()
	c, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(h.spec.ListenPort)))
	if err != nil {
		h.t.Fatal(err)
	}
	h.t.Cleanup(func() { _ = c.Close() })
	return c
}

// handshake 完成 SOCKS5 握手；auth 为真时走用户名密码。返回前收到上游对请求帧的应答。
func handshake(c net.Conn, cmd byte, auth bool) error {
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	defer c.SetDeadline(time.Time{})
	if auth {
		if _, err := c.Write([]byte{0x05, 0x01, 0x02}); err != nil {
			return err
		}
	} else if _, err := c.Write([]byte{0x05, 0x01, 0x00}); err != nil {
		return err
	}
	var r [2]byte
	if _, err := io.ReadFull(c, r[:]); err != nil {
		return err
	}
	if auth {
		msg := append([]byte{0x01, 5}, "alice"...)
		msg = append(msg, 6)
		msg = append(msg, "s3cret"...)
		if _, err := c.Write(msg); err != nil {
			return err
		}
		if _, err := io.ReadFull(c, r[:]); err != nil {
			return err
		}
		if r[1] != 0 {
			return errors.New("auth rejected")
		}
	}
	req := []byte{0x05, cmd, 0x00, 0x01, 203, 0, 113, 9, 0, 0}
	binary.BigEndian.PutUint16(req[8:], 443)
	if _, err := c.Write(req); err != nil {
		return err
	}
	var rep [10]byte
	if _, err := io.ReadFull(c, rep[:]); err != nil {
		return err
	}
	if rep[1] != 0 {
		return errors.New("request rejected")
	}
	return nil
}

func echo(c net.Conn, payload string) error {
	_ = c.SetDeadline(time.Now().Add(3 * time.Second))
	defer c.SetDeadline(time.Time{})
	if _, err := c.Write([]byte(payload)); err != nil {
		return err
	}
	got := make([]byte, len(payload))
	if _, err := io.ReadFull(c, got); err != nil {
		return err
	}
	if string(got) != payload {
		return errors.New("echo mismatch")
	}
	return nil
}

func (h *shaperHarness) connect() net.Conn {
	h.t.Helper()
	c := h.raw()
	if err := handshake(c, 0x01, false); err != nil {
		h.t.Fatalf("connect handshake: %v", err)
	}
	return c
}

// closedByShaper 确认连接已被准入器关闭（读到 EOF 或 RST）。
func closedByShaper(c net.Conn) bool {
	_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, err := c.Read(make([]byte, 1))
	var ne net.Error
	return err != nil && !(errors.As(err, &ne) && ne.Timeout())
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestShaperQueueBoundBelowSingboxConnectTimeout(t *testing.T) {
	if contracts.MaxExitShaperQueueMS >= contracts.SingboxTCPConnectTimeoutMS {
		t.Fatalf("queue cap %dms must stay below sing-box connect timeout %dms", contracts.MaxExitShaperQueueMS, contracts.SingboxTCPConnectTimeoutMS)
	}
	bad := contracts.ExitShaperSpec{OutboundTag: "x", ListenPort: 30000, UpstreamAddr: "203.0.113.1", UpstreamPort: 1080, MaxConcurrency: 1, QueueMS: contracts.SingboxTCPConnectTimeoutMS, IdleEvictSec: 120, MaxTotalConns: 512}
	if bad.Validate() == nil {
		t.Fatal("queue_ms at the sing-box connect timeout must be rejected")
	}
}

// G10-2：满额时同步驱逐空闲 ≥ IdleEvictSec 的最久空闲 TCP，并立即放行新连接。
func TestShaperEvictsLongestIdleWhenFull(t *testing.T) {
	h := newShaperHarness(t, nil)
	a, b := h.connect(), h.connect()
	h.insp.set(a, 100*time.Second, 10)
	h.insp.set(b, 40*time.Second, 10)
	// 第一次采样只记下字节基线；推进时钟让字节增量判据也认为两条都已空闲。
	h.pool().mu.Lock()
	h.pool().idleVictimLocked(h.clock.Now())
	h.pool().mu.Unlock()
	h.clock.Advance(200 * time.Second)

	c := h.connect()
	if err := echo(c, "new"); err != nil {
		t.Fatalf("new connection not admitted after eviction: %v", err)
	}
	if !closedByShaper(a) {
		t.Fatal("longest idle connection was not evicted")
	}
	if err := echo(b, "still-here"); err != nil {
		t.Fatalf("shorter idle connection must survive: %v", err)
	}
	if st := h.pool().stats(); st.Evictions != 1 || st.Counted != 2 {
		t.Fatalf("stats = %+v, want 1 eviction and 2 counted", st)
	}
}

// 字节有增量的连接即使内核计时器报告空闲也不驱逐；空闲不足阈值的不驱逐。
func TestShaperNeverEvictsActiveOrYoungConnections(t *testing.T) {
	h := newShaperHarness(t, func(s *contracts.ExitShaperSpec) { s.MaxConcurrency = 1 })
	a := h.connect()
	h.insp.set(a, 10*time.Second, 1)
	h.clock.Advance(time.Minute)
	queued := h.raw()
	_, _ = queued.Write([]byte{0x05, 0x01, 0x00})
	waitFor(t, "queued", func() bool { return h.pool().stats().Queued == 1 })
	h.svc.pool(h.spec.ListenPort).mu.Lock()
	h.insp.set(a, 10*time.Minute, 2) // 字节变了：从这次采样重新计空闲
	victim := h.pool().idleVictimLocked(h.clock.Now())
	h.svc.pool(h.spec.ListenPort).mu.Unlock()
	if victim != nil {
		t.Fatal("connection with a byte delta must not be evicted")
	}
	if err := echo(a, "alive"); err != nil {
		t.Fatalf("active connection disturbed: %v", err)
	}
}

// G10-3：无可驱逐连接时 FIFO 排队；QueueMS 内有释放则放行；超时快速断开且零上游拨号。
func TestShaperQueuesFIFOThenRejectsWithoutDialing(t *testing.T) {
	h := newShaperHarness(t, func(s *contracts.ExitShaperSpec) { s.MaxConcurrency = 1 })
	a := h.connect()
	base := h.dials.Load()

	// 准入发生在 accept 时（客户端尚未发字节），按建连顺序排队。
	first := h.raw()
	waitFor(t, "first queued", func() bool { return h.pool().stats().Queued == 1 })
	second := h.raw()
	waitFor(t, "second queued", func() bool { return h.pool().stats().Queued == 2 })
	_, _ = first.Write([]byte{0x05, 0x01, 0x00})
	if d := h.dials.Load() - base; d != 0 {
		t.Fatalf("queued connections dialed upstream %d times", d)
	}

	h.clock.Advance(500 * time.Millisecond)
	_ = a.Close()
	waitFor(t, "first granted", func() bool { return h.pool().stats().Queued == 1 })
	var r [2]byte
	_ = first.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, err := io.ReadFull(first, r[:]); err != nil || r != [2]byte{0x05, 0x00} {
		t.Fatalf("first waiter (FIFO head) not served: %v %v", r, err)
	}
	if d := h.dials.Load() - base; d != 1 {
		t.Fatalf("dials after grant = %d, want 1", d)
	}

	waitFor(t, "second timer armed", func() bool { return h.clock.pending() >= 1 })
	h.clock.Advance(time.Duration(h.spec.QueueMS) * time.Millisecond)
	if !closedByShaper(second) {
		t.Fatal("waiter past queue_ms was not disconnected")
	}
	if d := h.dials.Load() - base; d != 1 {
		t.Fatalf("timed-out waiter dialed upstream (dials=%d)", d)
	}
	if st := h.pool().stats(); st.Timeouts != 1 || st.Queued != 0 || st.Live != 1 {
		t.Fatalf("stats = %+v, want 1 timeout, empty queue, 1 live", st)
	}
}

// G10-4：UDP ASSOCIATE（无认证与用户名密码两种握手）不计入并发上限且永不驱逐。
func TestShaperUDPAssociateExemptFromLimitAndEviction(t *testing.T) {
	h := newShaperHarness(t, func(s *contracts.ExitShaperSpec) { s.MaxConcurrency = 1 })
	udpPlain, udpAuth := h.raw(), h.raw()
	if err := handshake(udpPlain, 0x03, false); err != nil {
		t.Fatalf("no-auth UDP ASSOCIATE: %v", err)
	}
	if err := handshake(udpAuth, 0x03, true); err != nil {
		t.Fatalf("user/pass UDP ASSOCIATE: %v", err)
	}
	waitFor(t, "udp released", func() bool { return h.pool().stats().Counted == 0 })
	tcp := h.connect()
	if err := echo(tcp, "tcp"); err != nil {
		t.Fatalf("TCP slot taken by UDP control connections: %v", err)
	}
	// 三条都空闲 2 小时：满额时新连接只能驱逐那条 TCP，UDP 控制连接不在候选里。
	h.insp.set(tcp, time.Hour, 0)
	h.insp.set(udpPlain, time.Hour, 0)
	h.insp.set(udpAuth, time.Hour, 0)
	h.pool().mu.Lock()
	h.pool().idleVictimLocked(h.clock.Now())
	h.pool().mu.Unlock()
	h.clock.Advance(2 * time.Hour)
	next := h.connect()
	if err := echo(next, "next"); err != nil {
		t.Fatalf("new TCP not admitted by evicting the idle TCP: %v", err)
	}
	if !closedByShaper(tcp) {
		t.Fatal("idle TCP was not the eviction victim")
	}
	if st := h.pool().stats(); st.Counted != 1 || st.Evictions != 1 {
		t.Fatalf("stats = %+v, want 1 counted TCP after exactly one eviction", st)
	}
	for _, c := range []net.Conn{udpPlain, udpAuth} {
		_ = c.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
		_, err := c.Read(make([]byte, 1))
		var ne net.Error
		if !errors.As(err, &ne) || !ne.Timeout() {
			t.Fatalf("UDP control connection closed: %v", err)
		}
	}
}

// 握手阶段的凭据只按长度转发：上游收到的认证字节与客户端发送的一致。
func TestShaperForwardsCredentialsVerbatim(t *testing.T) {
	h := newShaperHarness(t, nil)
	c := h.raw()
	if err := handshake(c, 0x01, true); err != nil {
		t.Fatalf("authenticated CONNECT via shaper: %v", err)
	}
	if err := echo(c, "payload-after-auth"); err != nil {
		t.Fatal(err)
	}
}

// G10-5：热更新配额不断开既有连接；端口集变化必须重启。
func TestShaperReloadKeepsExistingConnections(t *testing.T) {
	h := newShaperHarness(t, nil)
	a, b := h.connect(), h.connect()
	next := h.spec
	next.MaxConcurrency, next.QueueMS, next.IdleEvictSec = 3, 800, 60
	if err := h.svc.Reload([]contracts.ExitShaperSpec{next}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []net.Conn{a, b} {
		if err := echo(c, "after-reload"); err != nil {
			t.Fatalf("existing connection broken by reload: %v", err)
		}
	}
	c := h.connect()
	if err := echo(c, "third"); err != nil {
		t.Fatalf("raised quota not applied: %v", err)
	}
	lower := next
	lower.MaxConcurrency = 1
	if err := h.svc.Reload([]contracts.ExitShaperSpec{lower}); err != nil {
		t.Fatal(err)
	}
	for _, conn := range []net.Conn{a, b, c} {
		if err := echo(conn, "lowered"); err != nil {
			t.Fatalf("lowering quota disconnected an admitted connection: %v", err)
		}
	}
	moved := next
	moved.ListenPort++
	if err := h.svc.Reload([]contracts.ExitShaperSpec{moved}); err == nil {
		t.Fatal("port change must require a restart")
	}
}

// G10-6：MaxTotalConns 硬上限拦截超量连接（含排队），不拨上游。
func TestShaperMaxTotalConnsCapsLiveConnections(t *testing.T) {
	h := newShaperHarness(t, func(s *contracts.ExitShaperSpec) { s.MaxConcurrency, s.MaxTotalConns = 1, 2 })
	_ = h.connect()
	waiting := h.raw()
	_, _ = waiting.Write([]byte{0x05, 0x01, 0x00})
	waitFor(t, "queued", func() bool { return h.pool().stats().Queued == 1 })
	base := h.dials.Load()
	over := h.raw()
	if !closedByShaper(over) {
		t.Fatal("connection beyond max_total_conns was accepted")
	}
	if st := h.pool().stats(); st.Full != 1 || st.Live != 2 {
		t.Fatalf("stats = %+v, want 1 rejected and 2 live", st)
	}
	if d := h.dials.Load() - base; d != 0 {
		t.Fatalf("rejected connection dialed upstream %d times", d)
	}
}

// 非 SOCKS5 流量不被误判为 UDP，按普通 TCP 计数。
func TestShaperNonSOCKSTrafficCountsAsTCP(t *testing.T) {
	h := newShaperHarness(t, nil)
	c := h.raw()
	_, _ = c.Write([]byte("GET / HTTP/1.1\r\n"))
	waitFor(t, "relayed upstream", func() bool { return h.up.accepted.Load() == 1 })
	time.Sleep(50 * time.Millisecond)
	if st := h.pool().stats(); st.Counted != 1 {
		t.Fatalf("non-SOCKS5 connection must keep its TCP slot: %+v", st)
	}
}

// in-process 准入器：辅助程序托管测试用，Start/Reload 读同一份 shaper.json。
type inProcessShaper struct {
	svc     *shaperService
	path    string
	starts  *atomic.Int64
	reloads *atomic.Int64
	failOn  int
}

func (s *inProcessShaper) Start(path string) error {
	specs, err := readShaperConfig(path)
	if err != nil {
		return err
	}
	for _, sp := range specs {
		if sp.ListenPort == s.failOn {
			return errors.New("injected start failure")
		}
	}
	s.path = path
	s.svc = newShaperService()
	if err = s.svc.Start(specs); err != nil {
		return err
	}
	s.starts.Add(1)
	return nil
}

func (s *inProcessShaper) Reload() error {
	specs, err := readShaperConfig(s.path)
	if err != nil {
		return err
	}
	s.reloads.Add(1)
	return s.svc.Reload(specs)
}

func (s *inProcessShaper) Stop() {
	if s.svc != nil {
		s.svc.Close()
	}
}

func (s *inProcessShaper) PID() int {
	if s.svc == nil {
		return 0
	}
	return 1
}

// 辅助程序：参数变化热重载不断连，端口变化重启，启动失败整批回滚到上一份准入计划。
func TestHelperShaperReloadRestartAndRollback(t *testing.T) {
	p := newTestHelperPaths(t)
	h := NewHelper(p)
	h.firewallExec = func(context.Context, string, ...string) (string, error) { return "", errNotInstalled }
	h.listeningFn = func(string) ([]contracts.ListeningPort, map[int][]int) { return nil, map[int][]int{} }
	var starts, reloads atomic.Int64
	failOn := 0
	h.shaperFactory = func() shaperRunner { return &inProcessShaper{starts: &starts, reloads: &reloads, failOn: failOn} }
	t.Cleanup(func() { h.mu.Lock(); h.closeShaper(); h.mu.Unlock() })

	up := startFakeSOCKS5(t)
	ports := reserveDistinctPorts(t, 3)
	spec := contracts.ExitShaperSpec{OutboundTag: "home", ListenPort: ports[0], UpstreamAddr: "127.0.0.1", UpstreamPort: up.port(), MaxConcurrency: 2, QueueMS: 1500, IdleEvictSec: 120, MaxTotalConns: 512}
	apply := func(specs ...contracts.ExitShaperSpec) ApplyResult {
		return h.Apply(t.Context(), ApplyRequest{Ports: contracts.ExitShaperPorts(specs), ExitShapers: specs})
	}
	if res := apply(spec); !res.OK {
		t.Fatalf("initial apply: %+v", res)
	}
	conn, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(spec.ListenPort)))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err = handshake(conn, 0x01, false); err != nil {
		t.Fatal(err)
	}

	tuned := spec
	tuned.MaxConcurrency = 5
	if res := apply(tuned); !res.OK {
		t.Fatalf("tuning apply: %+v", res)
	}
	if starts.Load() != 1 || reloads.Load() != 1 {
		t.Fatalf("parameter change: starts=%d reloads=%d, want hot reload only", starts.Load(), reloads.Load())
	}
	if err = echo(conn, "survives-reload"); err != nil {
		t.Fatalf("hot reload dropped a live connection: %v", err)
	}

	moved := tuned
	moved.ListenPort = ports[1]
	if res := apply(moved); !res.OK {
		t.Fatalf("port change apply: %+v", res)
	}
	if starts.Load() != 2 {
		t.Fatalf("port change must restart the shaper (starts=%d)", starts.Load())
	}

	failOn = ports[2]
	broken := moved
	broken.ListenPort = ports[2]
	if res := apply(broken); res.OK {
		t.Fatal("apply with a failing shaper start must fail")
	}
	c, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(moved.ListenPort)))
	if err != nil {
		t.Fatalf("rollback did not restore the previous shaper: %v", err)
	}
	_ = c.Close()

	if res := apply(); !res.OK {
		t.Fatalf("removing shapers: %+v", res)
	}
	if _, err = net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(moved.ListenPort)), 300*time.Millisecond); err == nil {
		t.Fatal("shaper still listening after its plan was removed")
	}
}
