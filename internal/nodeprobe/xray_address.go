package nodeprobe

import (
	"errors"
	"fmt"
	"strings"

	"github.com/shusfun/weir/internal/kernels"
	"github.com/shusfun/weir/packages/contracts"
)

// xrayFlatOutboundMinVersion is the first Xray release that removed nested
// settings.vnext / settings.servers in favor of flat outbound settings.
const xrayFlatOutboundMinVersion = "26.12.22"

func buildClientConfig(client contracts.NodeTestClient, port int, kernelVersion string) (map[string]any, error) {
	if client.XHTTP == nil {
		return client.MihomoConfig(port)
	}
	ver := strings.TrimSpace(kernelVersion)
	cmp, err := kernels.CompareVersionsStrict(ver, xrayFlatOutboundMinVersion)
	if err != nil {
		return nil, fmt.Errorf("xray kernel version unknown or invalid: %q: %w", kernelVersion, err)
	}
	return client.XHTTPConfig(port, cmp >= 0)
}

// setXrayOutboundAddress pins the first outbound's target address while keeping
// TLS SNI and transport Host unchanged. It handles both flat settings
// (Xray >= 26.12.22) and legacy settings.vnext / settings.servers shapes.
func setXrayOutboundAddress(cfg map[string]any, address string) error {
	if cfg == nil {
		return errors.New("xray outbound config is nil")
	}
	outs, ok := cfg["outbounds"].([]any)
	if !ok || len(outs) == 0 {
		return errors.New("xray outbound config missing outbounds")
	}
	out, ok := outs[0].(map[string]any)
	if !ok {
		return errors.New("xray outbound entry is invalid")
	}
	settings, ok := out["settings"].(map[string]any)
	if !ok {
		return errors.New("xray outbound missing settings")
	}
	for _, key := range []string{"vnext", "servers"} {
		if rawList, exists := settings[key]; exists {
			list, ok := rawList.([]any)
			if !ok || len(list) == 0 {
				return errors.New("xray outbound " + key + " is empty or invalid")
			}
			entry, ok := list[0].(map[string]any)
			if !ok {
				return errors.New("xray outbound " + key + " entry is invalid")
			}
			entry["address"] = address
			return nil
		}
	}
	rawAddr, exists := settings["address"]
	if !exists {
		return errors.New("xray outbound settings missing address")
	}
	if _, ok := rawAddr.(string); !ok {
		return errors.New("xray outbound settings.address is invalid")
	}
	settings["address"] = address
	return nil
}
