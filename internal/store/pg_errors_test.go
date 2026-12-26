package store

import (
	"errors"
	"fmt"
	"testing"
)

type fakeSQLStateErr struct {
	code string
	msg  string
}

func (e fakeSQLStateErr) Error() string    { return e.msg }
func (e fakeSQLStateErr) SQLState() string { return e.code }

func TestIsRetryableTxError(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"plain", errors.New("boom"), false},
		{"deadlock", fakeSQLStateErr{code: "40P01", msg: "deadlock detected"}, true},
		{"serialization", fakeSQLStateErr{code: "40001", msg: "could not serialize access"}, true},
		{"wrapped deadlock", fmt.Errorf("apply meter: %w", fakeSQLStateErr{code: "40P01", msg: "deadlock detected"}), true},
		{"wrapped serialization", fmt.Errorf("commit: %w", fakeSQLStateErr{code: "40001", msg: "serialization failure"}), true},
		{"unique violation", fakeSQLStateErr{code: "23505", msg: "duplicate key"}, false},
		{"lock timeout", fakeSQLStateErr{code: "55P03", msg: "lock not available"}, false},
		{"empty state", fakeSQLStateErr{code: "", msg: "empty"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsRetryableTxError(tc.err); got != tc.want {
				t.Fatalf("IsRetryableTxError(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}
