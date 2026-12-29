package accountsecurity

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

type stubCodeStore struct {
	data map[string]string
}

func (s *stubCodeStore) Get(_ context.Context, k string) (string, bool, error) {
	v, ok := s.data[k]
	return v, ok, nil
}
func (s *stubCodeStore) Set(_ context.Context, k, v string, _ time.Duration) error {
	s.data[k] = v
	return nil
}
func (s *stubCodeStore) GetDel(_ context.Context, k string) (string, bool, error) {
	v, ok := s.data[k]
	delete(s.data, k)
	return v, ok, nil
}
func (s *stubCodeStore) Incr(_ context.Context, _ string, _ time.Duration) (int64, error) {
	return 1, nil
}

type stubLocker struct{}

func (stubLocker) Do(ctx context.Context, _ string, fn func(context.Context) error) error {
	return fn(ctx)
}

func TestJSONDecodeErrorsPropagated(t *testing.T) {
	key := []byte(strings.Repeat("k", 32))

	t.Run("codes_verify_corrupt_record", func(t *testing.T) {
		k, err := identity("register", "user@example.com")
		if err != nil {
			t.Fatal(err)
		}
		codes := Codes{
			Store:  &stubCodeStore{data: map[string]string{k: "{bad-json"}},
			Locks:  stubLocker{},
			Key:    key,
			Policy: DefaultCodePolicy(),
		}
		ok, err := codes.Verify(context.Background(), "register", "user@example.com", "123456")
		if ok || err == nil {
			t.Fatalf("expected (false, err) on corrupt email code JSON, got (%v, %v)", ok, err)
		}
		if !strings.Contains(err.Error(), "invalid stored email code") {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("human_verify_corrupt_payload", func(t *testing.T) {
		h := Human{
			Store:  &stubCodeStore{data: map[string]string{}},
			Key:    key,
			Policy: DefaultHumanPolicy(),
		}
		payload := base64.StdEncoding.EncodeToString([]byte("{bad-json"))
		err := h.Verify(context.Background(), "login", "binding", payload, "")
		if !errors.Is(err, ErrHumanInvalid) {
			t.Fatalf("expected ErrHumanInvalid on corrupt payload JSON, got %v", err)
		}
	})

	t.Run("human_verify_corrupt_record", func(t *testing.T) {
		sig := strings.Repeat("a", 64)
		h := Human{
			Store:  &stubCodeStore{data: map[string]string{"human:" + sig: "{bad-json"}},
			Key:    key,
			Policy: DefaultHumanPolicy(),
		}
		raw, err := json.Marshal(map[string]any{
			"challenge": map[string]any{"signature": sig},
			"solution":  map[string]any{"counter": 1},
		})
		if err != nil {
			t.Fatal(err)
		}
		payload := base64.StdEncoding.EncodeToString(raw)
		err = h.Verify(context.Background(), "login", "binding", payload, "")
		if err == nil || !strings.Contains(err.Error(), "invalid stored human challenge") {
			t.Fatalf("expected corrupt stored human challenge error, got %v", err)
		}
	})

	t.Run("parse_policy_corrupt_cooldown", func(t *testing.T) {
		vals := DefaultPolicy().Values()
		vals["code_cooldown_seconds"] = json.RawMessage(`"not-an-array"`)
		if _, err := ParsePolicy(vals); err == nil {
			t.Fatal("expected error for corrupt code_cooldown_seconds JSON")
		}
	})
}
