package subout

import (
	"errors"
	"testing"
)

func TestExclusionReasonUnsupportedParametersNoSubject(t *testing.T) {
	code, reason := exclusionReason(errors.New("cannot preserve parameter"))
	if code != "unsupported_parameters" {
		t.Fatalf("expected code unsupported_parameters, got %q", code)
	}
	const want = "包含目标客户端无法无损表达的参数"
	if reason != want {
		t.Fatalf("expected reason %q, got %q", want, reason)
	}
}
