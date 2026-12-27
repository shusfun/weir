package gate

import (
	"container/list"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"strconv"
	"sync"
	"time"

	"github.com/shusfun/weir/packages/contracts"
)

// 建连准入器（第二档出口连接治理）：内核把限流的 SOCKS5 出站改连 127.0.0.1:<ListenPort>，
// 准入器在拨上游之前决定放不放行。到达并发上限时先驱逐空闲最久的 TCP，再 FIFO 排队，
// 排队超时直接 RST 客户端；准入通过前绝不拨上游。认证仍由内核与上游完成，准入器只逐字节转发。

var (
	errShaperFull         = errors.New("exit shaper total connection limit reached")
	errShaperQueueTimeout = errors.New("exit shaper queue timed out")
	errShaperClosed       = errors.New("exit shaper closed")
)

// shaperHandshakeTimeout 限制 SOCKS5 握手阶段占着并发槽的时长；正常握手是本机回环往返，毫秒级完成。
const shaperHandshakeTimeout = 10 * time.Second

type shaperTimer interface {
	C() <-chan time.Time
	Stop() bool
}

type shaperClock interface {
	Now() time.Time
	NewTimer(d time.Duration) shaperTimer
}

type realShaperClock struct{}

type realShaperTimer struct{ t *time.Timer }

func (realShaperClock) Now() time.Time { return time.Now() }
func (realShaperClock) NewTimer(d time.Duration) shaperTimer {
	return realShaperTimer{time.NewTimer(d)}
}
func (t realShaperTimer) C() <-chan time.Time { return t.t.C }
func (t realShaperTimer) Stop() bool          { return t.t.Stop() }

// tcpIdleInspector 读取一条连接两个方向都没有数据的时长。ok=false 表示读不到，
// 这条连接不参与驱逐（宁可排队也不误杀活跃连接）。调用方持有准入池的锁。
type tcpIdleInspector interface {
	Idle(c *shaperConn, now time.Time) (time.Duration, bool)
}

// shaperConn 是一条经准入器的客户端连接。slot、udp、evicted 由准入池的锁保护。
type shaperConn struct {
	client     *net.TCPConn
	admittedAt time.Time

	mu       sync.Mutex
	upstream net.Conn
	closed   bool

	udp     bool
	evicted bool
	// 字节增量复核：bytes 是上次采样的累计字节，changedAt 是累计字节最近一次变化的时间。
	bytes        uint64
	bytesSampled bool
	changedAt    time.Time
}

func (c *shaperConn) setUpstream(up net.Conn) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return false
	}
	c.upstream = up
	return true
}

// close 关闭客户端与上游两端；可重复调用。
func (c *shaperConn) close() {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	up := c.upstream
	c.mu.Unlock()
	_ = c.client.Close()
	if up != nil {
		_ = up.Close()
	}
}

type shaperWaiter struct {
	conn    *shaperConn
	ready   chan struct{}
	granted bool
}

// shaperPool 是一个准入端口的并发配额。counted 是占着 TCP 并发槽的连接；UDP ASSOCIATE
// 控制连接识别后移出 counted，不占配额、永不驱逐。live 是全部存活连接（含排队与 UDP），受 MaxTotalConns 约束。
type shaperPool struct {
	clock     shaperClock
	inspector tcpIdleInspector

	mu      sync.Mutex
	spec    contracts.ExitShaperSpec
	counted map[*shaperConn]struct{}
	conns   map[*shaperConn]struct{}
	live    int
	waiters *list.List
	closed  bool

	evictions int64
	timeouts  int64
	rejected  int64
}

func newShaperPool(spec contracts.ExitShaperSpec, clock shaperClock, inspector tcpIdleInspector) *shaperPool {
	return &shaperPool{clock: clock, inspector: inspector, spec: spec, counted: map[*shaperConn]struct{}{}, conns: map[*shaperConn]struct{}{}, waiters: list.New()}
}

// admit 在拨上游之前为 c 取得一个 TCP 并发槽：有空槽直接放行；否则同步驱逐空闲最久且空闲
// 不少于 IdleEvictSec 的 TCP 腾出名额；仍没有就 FIFO 排队至多 QueueMS。失败时 c 不计入任何计数。
func (p *shaperPool) admit(ctx context.Context, c *shaperConn) error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return errShaperClosed
	}
	if p.live >= p.spec.MaxTotalConns {
		p.rejected++
		p.mu.Unlock()
		return errShaperFull
	}
	now := p.clock.Now()
	c.admittedAt, c.changedAt = now, now
	p.live++
	p.conns[c] = struct{}{}
	if len(p.counted) < p.spec.MaxConcurrency {
		p.counted[c] = struct{}{}
		p.mu.Unlock()
		return nil
	}
	if victim := p.idleVictimLocked(now); victim != nil {
		delete(p.counted, victim)
		victim.evicted = true
		p.evictions++
		p.counted[c] = struct{}{}
		p.mu.Unlock()
		victim.close()
		return nil
	}
	w := &shaperWaiter{conn: c, ready: make(chan struct{}, 1)}
	elem := p.waiters.PushBack(w)
	queue := time.Duration(p.spec.QueueMS) * time.Millisecond
	p.mu.Unlock()

	timer := p.clock.NewTimer(queue)
	defer timer.Stop()
	select {
	case <-w.ready:
		return nil
	case <-timer.C():
	case <-ctx.Done():
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if w.granted {
		return nil
	}
	p.waiters.Remove(elem)
	p.live--
	delete(p.conns, c)
	p.timeouts++
	if p.closed {
		return errShaperClosed
	}
	return errShaperQueueTimeout
}

// idleVictimLocked 找出空闲不少于 IdleEvictSec 的最久空闲 TCP；读不到空闲时长的连接不参与。
func (p *shaperPool) idleVictimLocked(now time.Time) *shaperConn {
	threshold := time.Duration(p.spec.IdleEvictSec) * time.Second
	var victim *shaperConn
	var longest time.Duration
	for c := range p.counted {
		if c.udp || c.evicted {
			continue
		}
		idle, ok := p.inspector.Idle(c, now)
		if !ok || idle < threshold {
			continue
		}
		if victim == nil || idle > longest || idle == longest && c.admittedAt.Before(victim.admittedAt) {
			victim, longest = c, idle
		}
	}
	return victim
}

// grantLocked 把空出来的并发槽按 FIFO 交给排队的连接。
func (p *shaperPool) grantLocked() {
	for len(p.counted) < p.spec.MaxConcurrency && p.waiters.Len() > 0 {
		w := p.waiters.Remove(p.waiters.Front()).(*shaperWaiter)
		w.granted = true
		p.counted[w.conn] = struct{}{}
		w.ready <- struct{}{}
	}
}

// markUDP 把识别为 UDP ASSOCIATE 的控制连接移出 TCP 配额；它仍计入 MaxTotalConns。
func (p *shaperPool) markUDP(c *shaperConn) {
	p.mu.Lock()
	defer p.mu.Unlock()
	c.udp = true
	if _, ok := p.counted[c]; ok {
		delete(p.counted, c)
		p.grantLocked()
	}
}

// done 释放一条已准入连接的全部计数。
func (p *shaperPool) done(c *shaperConn) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, ok := p.conns[c]; !ok {
		return
	}
	delete(p.conns, c)
	p.live--
	if _, ok := p.counted[c]; ok {
		delete(p.counted, c)
		p.grantLocked()
	}
}

// reload 原地替换配额与阈值，不断开既有连接：调低上限时已占槽的连接继续，新连接排队。
func (p *shaperPool) reload(spec contracts.ExitShaperSpec) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.spec = spec
	p.grantLocked()
}

// shutdown 拒绝新连接、唤醒排队者并关闭全部存活连接。
func (p *shaperPool) shutdown() {
	p.mu.Lock()
	p.closed = true
	conns := make([]*shaperConn, 0, len(p.conns))
	for c := range p.conns {
		conns = append(conns, c)
	}
	p.mu.Unlock()
	for _, c := range conns {
		c.close()
	}
}

type shaperPoolStats struct {
	Counted, Live, Queued     int
	Evictions, Timeouts, Full int64
}

func (p *shaperPool) stats() shaperPoolStats {
	p.mu.Lock()
	defer p.mu.Unlock()
	return shaperPoolStats{Counted: len(p.counted), Live: p.live, Queued: p.waiters.Len(), Evictions: p.evictions, Timeouts: p.timeouts, Full: p.rejected}
}

type shaperDialer func(ctx context.Context, network, address string) (net.Conn, error)

// shaperListener 是一个回环准入端口；同端口的多个出站 Tag 共用一个准入池。
type shaperListener struct {
	ln   *net.TCPListener
	pool *shaperPool
	dial shaperDialer
	wg   sync.WaitGroup
}

// shaperService 托管全部准入端口。
type shaperService struct {
	clock     shaperClock
	inspector tcpIdleInspector
	dial      shaperDialer

	mu        sync.Mutex
	listeners map[int]*shaperListener
	ctx       context.Context
	cancel    context.CancelFunc
}

func newShaperService() *shaperService {
	d := &net.Dialer{}
	return &shaperService{clock: realShaperClock{}, inspector: newTCPIdleInspector(), dial: d.DialContext}
}

// shaperListenerSpecs 按端口归并整批计划；同端口的参数已由 ValidateExitShapers 保证一致。
func shaperListenerSpecs(specs []contracts.ExitShaperSpec) map[int]contracts.ExitShaperSpec {
	out := map[int]contracts.ExitShaperSpec{}
	for _, s := range specs {
		if _, ok := out[s.ListenPort]; !ok {
			out[s.ListenPort] = s
		}
	}
	return out
}

func sameShaperPorts(a, b []contracts.ExitShaperSpec) bool {
	pa, pb := contracts.ExitShaperPorts(a), contracts.ExitShaperPorts(b)
	if len(pa) != len(pb) {
		return false
	}
	for i := range pa {
		if pa[i] != pb[i] {
			return false
		}
	}
	return true
}

// Start 只在 127.0.0.1 上监听全部准入端口；任何一个端口绑定失败时整体失败且不留监听。
func (s *shaperService) Start(specs []contracts.ExitShaperSpec) error {
	if err := contracts.ValidateExitShapers(specs); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listeners != nil {
		return errors.New("exit shaper already started")
	}
	s.ctx, s.cancel = context.WithCancel(context.Background())
	started := map[int]*shaperListener{}
	for port, spec := range shaperListenerSpecs(specs) {
		ln, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port})
		if err != nil {
			for _, l := range started {
				_ = l.ln.Close()
			}
			s.cancel()
			return fmt.Errorf("exit shaper listen 127.0.0.1:%d: %w", port, err)
		}
		started[port] = &shaperListener{ln: ln, pool: newShaperPool(spec, s.clock, s.inspector), dial: s.dial}
	}
	s.listeners = started
	for _, l := range started {
		l.wg.Add(1)
		go l.serve(s.ctx)
	}
	return nil
}

// Reload 只接受端口集不变的计划，原地换配额与阈值；端口变化由托管方重启进程。
func (s *shaperService) Reload(specs []contracts.ExitShaperSpec) error {
	if err := contracts.ValidateExitShapers(specs); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	next := shaperListenerSpecs(specs)
	if len(next) != len(s.listeners) {
		return errors.New("exit shaper port set changed; restart required")
	}
	for port := range next {
		if s.listeners[port] == nil {
			return errors.New("exit shaper port set changed; restart required")
		}
	}
	for port, spec := range next {
		s.listeners[port].pool.reload(spec)
	}
	return nil
}

func (s *shaperService) Close() {
	s.mu.Lock()
	listeners := s.listeners
	s.listeners = nil
	cancel := s.cancel
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	for _, l := range listeners {
		_ = l.ln.Close()
		l.pool.shutdown()
	}
	for _, l := range listeners {
		l.wg.Wait()
	}
}

func (s *shaperService) pool(port int) *shaperPool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if l := s.listeners[port]; l != nil {
		return l.pool
	}
	return nil
}

func (l *shaperListener) serve(ctx context.Context) {
	defer l.wg.Done()
	for {
		c, err := l.ln.AcceptTCP()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return
			}
			log.Printf("exit shaper accept failed: %v", err)
			time.Sleep(50 * time.Millisecond)
			continue
		}
		l.wg.Add(1)
		go func() {
			defer l.wg.Done()
			l.handle(ctx, c)
		}()
	}
}

// resetTCP 以 RST 立刻断开客户端：内核马上看到失败，不必等到自己的拨号超时。
func resetTCP(c *net.TCPConn) {
	_ = c.SetLinger(0)
	_ = c.Close()
}

func (l *shaperListener) handle(ctx context.Context, client *net.TCPConn) {
	sc := &shaperConn{client: client}
	if err := l.pool.admit(ctx, sc); err != nil {
		resetTCP(client)
		return
	}
	defer l.pool.done(sc)
	defer sc.close()
	l.pool.mu.Lock()
	spec := l.pool.spec
	l.pool.mu.Unlock()
	// sing-box 的 TCP 拨号总预算是 5 秒；排队已用掉的部分从上游拨号超时里扣除。
	budget := time.Duration(contracts.SingboxTCPConnectTimeoutMS)*time.Millisecond - l.pool.clock.Now().Sub(sc.admittedAt)
	if budget < 500*time.Millisecond {
		budget = 500 * time.Millisecond
	}
	dialCtx, cancel := context.WithTimeout(ctx, budget)
	up, err := l.dial(dialCtx, "tcp", net.JoinHostPort(spec.UpstreamAddr, strconv.Itoa(spec.UpstreamPort)))
	cancel()
	if err != nil {
		resetTCP(client)
		return
	}
	if !sc.setUpstream(up) {
		_ = up.Close()
		return
	}
	deadline := time.Now().Add(shaperHandshakeTimeout)
	_ = client.SetDeadline(deadline)
	_ = up.SetDeadline(deadline)
	udp, err := sniffSOCKS5(client, up)
	if err != nil {
		return
	}
	_ = client.SetDeadline(time.Time{})
	_ = up.SetDeadline(time.Time{})
	if udp {
		l.pool.markUDP(sc)
	}
	relayTCP(client, up)
}

// sniffSOCKS5 逐段转发 SOCKS5 握手，只为读出请求帧的 CMD：
//
//	client [05 nmethods methods…] → upstream [05 method]
//	method 02（RFC 1929）：client [01 ulen user plen pass] → upstream [01 status]
//	client [05 CMD 00 ATYP …]
//
// 用户名与密码按长度原样转发，不留副本、不解码、不打日志。读完 CMD 即返回，余下字节不经用户态缓冲，
// 交给 relayTCP 在两条裸 *net.TCPConn 之间 io.Copy（Linux 上走 splice(2)）。不是 SOCKS5 时停止窥探、
// 按普通 TCP 计数转发。
func sniffSOCKS5(client, up net.Conn) (udpAssociate bool, err error) {
	var hdr [4]byte
	if err = forwardFull(up, client, hdr[:2]); err != nil {
		return false, err
	}
	if hdr[0] != 0x05 {
		return false, nil
	}
	if _, err = io.CopyN(up, client, int64(hdr[1])); err != nil {
		return false, err
	}
	if err = forwardFull(client, up, hdr[:2]); err != nil {
		return false, err
	}
	if hdr[0] != 0x05 {
		return false, nil
	}
	switch hdr[1] {
	case 0x00:
	case 0x02:
		if err = forwardFull(up, client, hdr[:2]); err != nil {
			return false, err
		}
		if _, err = io.CopyN(up, client, int64(hdr[1])); err != nil {
			return false, err
		}
		if err = forwardFull(up, client, hdr[:1]); err != nil {
			return false, err
		}
		if _, err = io.CopyN(up, client, int64(hdr[0])); err != nil {
			return false, err
		}
		if err = forwardFull(client, up, hdr[:2]); err != nil {
			return false, err
		}
		if hdr[1] != 0x00 {
			return false, nil
		}
	default:
		return false, nil
	}
	if err = forwardFull(up, client, hdr[:4]); err != nil {
		return false, err
	}
	return hdr[0] == 0x05 && hdr[1] == 0x03, nil
}

// forwardFull 从 src 读满 buf 并原样写到 dst。
func forwardFull(dst io.Writer, src io.Reader, buf []byte) error {
	if _, err := io.ReadFull(src, buf); err != nil {
		return err
	}
	_, err := dst.Write(buf)
	return err
}

type closeWriter interface{ CloseWrite() error }

// relayTCP 双向转发直到两个方向都结束；两端都是 *net.TCPConn 时 io.Copy 在 Linux 上走 splice(2)。
func relayTCP(client *net.TCPConn, up net.Conn) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = io.Copy(client, up)
		_ = client.CloseWrite()
	}()
	_, _ = io.Copy(up, client)
	if cw, ok := up.(closeWriter); ok {
		_ = cw.CloseWrite()
	} else {
		_ = up.Close()
	}
	<-done
}
