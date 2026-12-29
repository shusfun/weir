package center

import (
	"strings"
	"testing"
)

func TestVersionErrorReturnsDistinctValues(t *testing.T) {
	unmarshalable := struct {
		Ch chan int
	}{}
	v1 := version(unmarshalable)
	v2 := version(unmarshalable)
	if !strings.HasPrefix(v1, "unknown:") || !strings.HasPrefix(v2, "unknown:") {
		t.Fatalf("expected unknown:<nonce> prefix on marshal error, got v1=%q v2=%q", v1, v2)
	}
	if v1 == v2 {
		t.Fatalf("expected distinct version values on marshal error, both returned %q", v1)
	}
}
