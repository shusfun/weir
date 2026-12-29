package model

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

func TestModelJSONErrors(t *testing.T) {
	t.Run("ParseOutboundSettings logs warn on bad json", func(t *testing.T) {
		var buf bytes.Buffer
		prev := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
		defer slog.SetDefault(prev)

		got := ParseOutboundSettings("{bad-json")
		if got.SNI != "" {
			t.Fatalf("expected empty SNI on bad json, got %+v", got)
		}
		if !strings.Contains(buf.String(), "level=WARN") {
			t.Fatalf("expected WARN log for bad outbound settings json, got: %s", buf.String())
		}
	})

	t.Run("ManagedOutboundSettings wraps decode error", func(t *testing.T) {
		_, err := ManagedOutboundSettings(Outbound{Protocol: "vless", SettingsJSON: "{bad-json"})
		if err == nil || !strings.Contains(err.Error(), "invalid outbound transport fields:") {
			t.Fatalf("expected wrapped decode error, got: %v", err)
		}
	})
}
