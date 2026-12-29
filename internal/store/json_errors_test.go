package store

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"
)

func TestStoreJSONErrors(t *testing.T) {
	t.Run("decodeGateObservation wraps bad json error", func(t *testing.T) {
		_, err := decodeGateObservation("{bad-json")
		if err == nil || !strings.Contains(err.Error(), "invalid gate observation:") {
			t.Fatalf("expected wrapped json error, got: %v", err)
		}
	})

	t.Run("redisKV KeysPage wraps bad cursor json error", func(t *testing.T) {
		cursor := base64.RawURLEncoding.EncodeToString([]byte("{bad-json"))
		var r redisKV
		_, _, err := r.KeysPage(context.Background(), "p:", cursor, 10)
		if err == nil || !strings.Contains(err.Error(), "invalid kv page cursor:") {
			t.Fatalf("expected wrapped cursor json error, got: %v", err)
		}
	})
}
