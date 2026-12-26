package store

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
)

// 同一进程里多个 Store 同时迁移（并行测试、单进程多实例）时，ent 的 Atlas 迁移会改写包级表定义。
func TestConcurrentMigrateIsSafe(t *testing.T) {
	dir := t.TempDir()
	const n = 8
	var wg sync.WaitGroup
	errs := make([]error, n)
	stores := make([]*Store, n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			stores[i], errs[i] = Open(context.Background(), Config{Driver: DriverSQLite, SQLitePath: filepath.Join(dir, "weir-"+string(rune('a'+i))+".db")})
		}()
	}
	wg.Wait()
	for i := range n {
		if errs[i] != nil {
			t.Errorf("open store %d: %v", i, errs[i])
		}
		if stores[i] != nil {
			stores[i].Close()
		}
	}
}
