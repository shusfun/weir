package netbucket

import (
	"net/netip"
	"runtime"
	"sync"
	"testing"
)

func TestFamilyIndexPoolBoundedAndNoLeakAfterGC(t *testing.T) {
	path := buildTestXDB(t, false, []testSegment{
		{start: netip.MustParseAddr("1.1.1.0"), end: netip.MustParseAddr("1.1.1.255"), region: "美国|0|0|Cloudflare|US"},
	})
	cache, err := Open(path, "")
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()

	// 多轮并发 + 连续两次 GC 触发 sync.Pool 丢弃闲置对象，验证 fi.opened 不会随 GC 轮次无界增长。
	const waves = 6
	const workers = 16
	for w := 0; w < waves; w++ {
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := 0; i < workers; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				if got := cache.Lookup("1.1.1.1"); got != "intl:us" {
					t.Errorf("Lookup = %q, want intl:us", got)
				}
			}()
		}
		close(start)
		wg.Wait()
		runtime.GC()
		runtime.GC()
	}

	maxIdle := max(4, runtime.GOMAXPROCS(0)*2)
	cache.mu.RLock()
	idx := cache.v4
	cache.mu.RUnlock()
	if idx == nil {
		t.Fatal("v4 index unexpectedly nil")
	}
	if n := len(idx.pool); n > maxIdle {
		t.Fatalf("idle searcher count = %d, exceeds bound %d", n, maxIdle)
	}
	if c := cap(idx.pool); c > maxIdle {
		t.Fatalf("searcher pool capacity = %d, exceeds bound %d", c, maxIdle)
	}
	if err := cache.Close(); err != nil {
		t.Fatal(err)
	}
	if n := len(idx.pool); n != 0 {
		t.Fatalf("idle searcher count after Close = %d, want 0", n)
	}
}
