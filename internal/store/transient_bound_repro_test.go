package store

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestMemoryTransientByteCapAndLRU(t *testing.T) {
	m := &memoryTransient{}
	ctx := t.Context()
	payload := strings.Repeat("a", 256<<10) // 256 KiB

	// 默认总字节上限 16 MiB（64 个 256 KiB 项）；写入 70 个应触发 LRU 淘汰而非拒写或无界增长。
	for i := 0; i < 70; i++ {
		if err := m.Set(ctx, fmt.Sprintf("k-%d", i), payload, time.Minute); err != nil {
			t.Fatalf("Set k-%d failed: %v (should evict LRU instead of rejecting)", i, err)
		}
		if i == 0 {
			if _, ok, err := m.Get(ctx, "k-0"); err != nil || !ok {
				t.Fatalf("Get k-0 failed: ok=%v err=%v", ok, err)
			}
		}
	}
	m.mu.Lock()
	var totalBytes int
	for _, v := range m.values {
		totalBytes += len(v.value)
	}
	m.mu.Unlock()
	if totalBytes > 16<<20 {
		t.Fatalf("memoryTransient bytes=%d exceeds cap %d", totalBytes, 16<<20)
	}
	if _, ok, _ := m.Get(ctx, "k-1"); ok {
		t.Fatal("expected oldest untouched key k-1 to be evicted by LRU")
	}
	if _, ok, _ := m.Get(ctx, "k-69"); !ok {
		t.Fatal("expected newest key k-69 to remain cached")
	}
}

type countingTransient struct {
	Transient
	getCalls  atomic.Int64
	mgetCalls atomic.Int64
}

func (c *countingTransient) Get(ctx context.Context, key string) (string, bool, error) {
	c.getCalls.Add(1)
	return c.Transient.Get(ctx, key)
}

func (c *countingTransient) MGet(ctx context.Context, keys ...string) (map[string]string, error) {
	c.mgetCalls.Add(1)
	if mg, ok := c.Transient.(interface {
		MGet(context.Context, ...string) (map[string]string, error)
	}); ok {
		return mg.MGet(ctx, keys...)
	}
	return nil, fmt.Errorf("MGet not implemented")
}

func TestObserveGateReadsUsesBatchMGet(t *testing.T) {
	s, err := Open(t.Context(), Config{
		Driver:     DriverSQLite,
		SQLitePath: filepath.Join(t.TempDir(), "test.db"),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := t.Context()

	seen := time.Now().UTC().Truncate(time.Second)
	for i := 0; i < 5; i++ {
		g := s.Ent.Gate.Create().
			SetName(fmt.Sprintf("g-%d", i)).
			SetPublicKey(fmt.Sprintf("pk-%d", i)).
			SaveX(ctx)
		if err := s.SetGateObservation(ctx, g.ID, GateObservation{SeenAt: seen}); err != nil {
			t.Fatal(err)
		}
	}

	ct := &countingTransient{Transient: s.Transient}
	s.Transient = ct
	gates, err := s.Ent.Gate.Query().All(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(gates) != 5 {
		t.Fatalf("got %d gates, want 5", len(gates))
	}
	if got := ct.getCalls.Load(); got != 0 {
		t.Fatalf("observeGateReads performed %d per-key Get calls (N+1), want 0", got)
	}
	if got := ct.mgetCalls.Load(); got != 1 {
		t.Fatalf("observeGateReads performed %d MGet calls, want 1", got)
	}
}
