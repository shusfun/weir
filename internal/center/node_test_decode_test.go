package center

import (
	"bytes"
	"log/slog"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestDecodeCorruptStoredNodeTest(t *testing.T) {
	f := newAIHealthFixture(t)
	ctx := t.Context()
	n := f.s.Store.Ent.Node.GetX(ctx, f.bad.ID)
	g := f.s.Store.Ent.Gate.GetX(ctx, n.GateID)
	binding := f.binding(t, n)

	if err := f.s.Store.KV.Set(ctx, nodeTestKey(n.ID), "{not-json", time.Hour); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	orig := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelError})))
	t.Cleanup(func() { slog.SetDefault(orig) })

	if got, ok := f.s.loadBoundNodeTest(ctx, n, g, binding); ok || !reflect.DeepEqual(got, nodeTestResult{}) {
		t.Fatalf("loadBoundNodeTest(corrupt) = (%+v, %v), want zero and false", got, ok)
	}
	if got := f.s.loadNodeTest(ctx, n); got != nil {
		t.Fatalf("loadNodeTest(corrupt) = %+v, want nil", got)
	}
	logs := buf.String()
	for _, want := range []string{"loadBoundNodeTest decode failed", "loadNodeTest decode failed"} {
		if !strings.Contains(logs, want) {
			t.Fatalf("logs missing %q: %s", want, logs)
		}
	}
}
