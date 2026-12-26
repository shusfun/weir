package center

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	entgo "entgo.io/ent"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/budget"
	entsample "github.com/shusfun/weir/internal/store/ent/sample"
)

type testSQLStateError struct {
	code string
	msg  string
}

func (e testSQLStateError) Error() string    { return e.msg }
func (e testSQLStateError) SQLState() string { return e.code }

func TestMeterBoundedRetryOnTransientTxErrors(t *testing.T) {
	parallelTest(t)
	cases := []struct {
		name        string
		failCodes   []string
		cancelCtx   bool
		wantErr     bool
		wantCode    string
		wantCalls   int32
		wantApplied bool
	}{
		{
			name:        "deadlock_once_retries_and_applies_once",
			failCodes:   []string{"40P01"},
			wantErr:     false,
			wantCalls:   2,
			wantApplied: true,
		},
		{
			name:        "serialization_once_retries_and_applies_once",
			failCodes:   []string{"40001"},
			wantErr:     false,
			wantCalls:   2,
			wantApplied: true,
		},
		{
			name:        "deadlock_twice_stops_after_one_retry",
			failCodes:   []string{"40P01", "40P01"},
			wantErr:     true,
			wantCode:    "40P01",
			wantCalls:   2,
			wantApplied: false,
		},
		{
			name:        "non_retryable_sqlstate_no_retry",
			failCodes:   []string{"23505"},
			wantErr:     true,
			wantCode:    "23505",
			wantCalls:   1,
			wantApplied: false,
		},
		{
			name:        "canceled_context_no_retry",
			failCodes:   []string{"40P01"},
			cancelCtx:   true,
			wantErr:     true,
			wantCode:    "40P01",
			wantCalls:   1,
			wantApplied: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, admin := newInstalledServer(t)
			f := setupMeterFixture(t, s, admin, 1, 2)
			ctx := t.Context()
			var cancel context.CancelFunc
			if tc.cancelCtx {
				ctx, cancel = context.WithCancel(ctx)
				defer cancel()
			}
			gateRow := s.Store.Ent.Gate.GetX(t.Context(), int(f.gates[0].id))
			var calls atomic.Int32
			var injected atomic.Int32
			s.Store.Ent.User.Use(func(next entgo.Mutator) entgo.Mutator {
				return entgo.MutateFunc(func(mctx context.Context, m entgo.Mutation) (entgo.Value, error) {
					if u, ok := m.(*ent.UserMutation); ok {
						if id, hasID := u.ID(); hasID && id == f.users[0].ID {
							idx := int(calls.Add(1) - 1)
							if idx < len(tc.failCodes) {
								injected.Add(1)
								if tc.cancelCtx {
									cancel()
								}
								return nil, testSQLStateError{code: tc.failCodes[idx], msg: "injected " + tc.failCodes[idx]}
							}
						}
					}
					return next.Mutate(mctx, m)
				})
			})
			rep := f.reportFor(0, 1, []int64{100, 200}, []int64{300, 400}, false, time.Now().UTC())
			_, err := s.applyMeter(ctx, gateRow, rep)
			if got := calls.Load(); got != tc.wantCalls {
				t.Fatalf("attempt count = %d, want %d (err=%v)", got, tc.wantCalls, err)
			}
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error %s, got nil", tc.wantCode)
				}
				var state interface{ SQLState() string }
				if !errors.As(err, &state) || state.SQLState() != tc.wantCode {
					t.Fatalf("error = %v, want SQLState %s", err, tc.wantCode)
				}
			} else if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			u0 := s.Store.Ent.User.GetX(t.Context(), f.users[0].ID)
			u1 := s.Store.Ent.User.GetX(t.Context(), f.users[1].ID)
			if tc.wantApplied {
				if u0.Used != 400 || u1.Used != 600 {
					t.Fatalf("users used = (%d, %d), want (400, 600)", u0.Used, u1.Used)
				}
				b0 := s.Store.Ent.Budget.Query().Where(budget.UserIDEQ(f.users[0].ID), budget.GateIDEQ(gateRow.ID)).OnlyX(t.Context())
				if b0.Used != 400 {
					t.Fatalf("budget used = %d, want 400", b0.Used)
				}
				s0 := s.Store.Ent.Sample.Query().Where(entsample.ScopeEQ(entsample.ScopeUser), entsample.SubjectIDEQ(f.users[0].ID)).OnlyX(t.Context())
				if s0.Traffic != 400 {
					t.Fatalf("sample traffic = %d, want 400", s0.Traffic)
				}
			} else {
				if u0.Used != 0 || u1.Used != 0 {
					t.Fatalf("rolled-back meter left dirty used = (%d, %d)", u0.Used, u1.Used)
				}
			}
		})
	}
}
