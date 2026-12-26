package dsh

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
)

// 共享声明表被多个请求并发用来建 Registry 时，冻结过程不得写回调用方的 schema。
func TestNewRegistryDoesNotWriteSharedSchema(t *testing.T) {
	shared := map[string]any{"type": "object", "properties": map[string]any{"id": map[string]any{"type": "string"}}}
	handle := func(context.Context, string, json.RawMessage) (ToolResult, error) { return ToolResult{}, nil }
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := NewRegistry(nil, Tool{Name: "t", InputSchema: shared, Handle: handle})
			if err != nil {
				t.Error(err)
				return
			}
			r.tools[0].InputSchema["type"] = "mutated"
		}()
	}
	wg.Wait()
	if shared["type"] != "object" {
		t.Fatalf("shared schema was modified: %v", shared["type"])
	}
}
