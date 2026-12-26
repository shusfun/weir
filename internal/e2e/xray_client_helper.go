//go:build e2e

package e2e

import (
	"testing"

	"github.com/shusfun/weir/internal/kernels"
)

func xrayVLESSOutboundSettings(t *testing.T, bin string, address any, port int, id any, flow any) map[string]any {
	t.Helper()
	ver := kernelReleaseVersion(t, bin, "xray")
	cmp, err := kernels.CompareVersionsStrict(ver, "26.12.22")
	if err != nil {
		t.Fatalf("invalid xray kernel version %q: %v", ver, err)
	}
	if cmp >= 0 {
		settings := map[string]any{
			"address":    address,
			"port":       port,
			"id":         id,
			"encryption": "none",
		}
		if flow != nil && flow != "" {
			settings["flow"] = flow
		}
		return settings
	}
	user := map[string]any{
		"id":         id,
		"encryption": "none",
	}
	if flow != nil && flow != "" {
		user["flow"] = flow
	}
	return map[string]any{
		"vnext": []any{map[string]any{
			"address": address,
			"port":    port,
			"users":   []any{user},
		}},
	}
}
