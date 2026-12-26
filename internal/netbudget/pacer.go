// Package netbudget bounds aggregate HTTP body transfers without throttling
// control requests or unrelated proxy traffic.
package netbudget

import (
	"context"
	"errors"
	"io"
	"net/http"
	"sync"
	"time"
)

const defaultMaxPacerWait = 30 * time.Second

// ErrPacerWaitExceeded 表示按当前限速预算排队等待超过最大上限，拒绝继续积压。
var ErrPacerWaitExceeded = errors.New("pacer wait limit exceeded")

type Pacer struct {
	mu      sync.Mutex
	rate    int64
	epoch   uint64
	next    time.Time
	MaxWait time.Duration
}

func (p *Pacer) SetRate(bytesPerSecond int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.rate != bytesPerSecond {
		p.rate, p.next = bytesPerSecond, time.Time{}
		p.epoch++
	}
}

func (p *Pacer) wait(ctx context.Context, n int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	p.mu.Lock()
	if p.rate <= 0 || n <= 0 {
		p.mu.Unlock()
		return ctx.Err()
	}
	now := time.Now()
	base := p.next
	if base.Before(now) {
		base = now
	}
	cost := time.Duration(int64(n) * int64(time.Second) / p.rate)
	target := base.Add(cost)
	delay := target.Sub(now)
	maxWait := p.MaxWait
	if maxWait <= 0 {
		maxWait = defaultMaxPacerWait
	}
	if delay > maxWait {
		p.mu.Unlock()
		return ErrPacerWaitExceeded
	}
	if deadline, ok := ctx.Deadline(); ok && deadline.Before(target) {
		p.mu.Unlock()
		return context.DeadlineExceeded
	}
	p.next = target
	epoch := p.epoch
	p.mu.Unlock()
	if delay <= 0 {
		return nil
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		p.rollback(epoch, cost)
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// rollback 在等待被取消时撤回本次预占时间片，避免已取消请求留下幽灵配额拖慢后续健康传输。
func (p *Pacer) rollback(epoch uint64, cost time.Duration) {
	if cost <= 0 {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.epoch != epoch {
		return
	}
	now := time.Now()
	next := p.next.Add(-cost)
	if next.Before(now) {
		next = now
	}
	p.next = next
}

type body struct {
	io.ReadCloser
	ctx   context.Context
	pacer *Pacer
}

func (b *body) Read(buffer []byte) (int, error) {
	if err := b.ctx.Err(); err != nil {
		return 0, err
	}
	if len(buffer) > 16<<10 {
		buffer = buffer[:16<<10]
	}
	n, err := b.ReadCloser.Read(buffer)
	if waitErr := b.pacer.wait(b.ctx, n); waitErr != nil {
		return 0, waitErr
	}
	return n, err
}

type transport struct {
	next  http.RoundTripper
	pacer *Pacer
}

func (t transport) CloseIdleConnections() {
	if closer, ok := t.next.(interface{ CloseIdleConnections() }); ok {
		closer.CloseIdleConnections()
	}
}
func (t transport) RoundTrip(req *http.Request) (*http.Response, error) {
	copy := req.Clone(req.Context())
	if req.Body != nil {
		copy.Body = &body{req.Body, req.Context(), t.pacer}
		copy.GetBody = nil
	}
	resp, err := t.next.RoundTrip(copy)
	if err == nil && resp.Body != nil {
		resp.Body = &body{resp.Body, req.Context(), t.pacer}
	}
	return resp, err
}

func (p *Pacer) Client(client *http.Client) *http.Client {
	copy := *client
	next := copy.Transport
	if next == nil {
		next = http.DefaultTransport
	}
	copy.Transport = transport{next, p}
	return &copy
}

type writer struct {
	ctx   context.Context
	next  io.Writer
	pacer *Pacer
}

func (w writer) Write(body []byte) (int, error) {
	total := 0
	for len(body) > 0 {
		n := min(len(body), 16<<10)
		if err := w.pacer.wait(w.ctx, n); err != nil {
			return total, err
		}
		written, err := w.next.Write(body[:n])
		total += written
		if err != nil {
			return total, err
		}
		if written != n {
			return total, io.ErrShortWrite
		}
		body = body[n:]
	}
	return total, nil
}

func (p *Pacer) Writer(ctx context.Context, next io.Writer) io.Writer {
	return writer{ctx: ctx, next: next, pacer: p}
}
