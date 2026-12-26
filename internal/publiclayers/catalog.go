// Package publiclayers defines the catalog, fetchers, strict validators,
// normalizers, and atomic snapshot persistence for public map data layers.
//
// Outbound requests carry only User-Agent and, for Cloudflare Radar when
// explicitly configured by the administrator, the Radar bearer token. No user,
// node, or instance IP information is ever transmitted (ADR 0004).
package publiclayers

import "time"

const (
	UserAgent = "Weir-PublicLayers/1.0"

	LayerDayNight = "daynight"
	LayerAtlas    = "atlas"
	LayerTor      = "tor"
	LayerOONI     = "ooni"
	LayerRadar    = "radar"

	SchemaVersion = 1

	// MaxSnapshotBytes caps a single serialized snapshot on disk and in memory.
	MaxSnapshotBytes = 2 << 20 // 2 MiB
	// MaxMemoryBytes caps the combined pre-serialized JSON cache in center memory.
	MaxMemoryBytes = 8 << 20 // 8 MiB
	// MaxGateFetchBytes matches internal/gate/network_tasks.go result envelope cap.
	MaxGateFetchBytes = 10 << 20 // 10 MiB

	RetryBaseDelay = 15 * time.Minute
	RetryMaxDelay  = 6 * time.Hour

	DefaultAtlasBudget = 90 * time.Second
	DefaultTorBudget   = 45 * time.Second
	DefaultOONIBudget  = 60 * time.Second
	DefaultRadarBudget = 30 * time.Second

	DirectAtlasProbesMaxPages  = 36
	DirectAtlasAnchorsMaxPages = 8
	GateAtlasProbesMaxPages    = 8
	GateAtlasAnchorsMaxPages   = 3
)

// LayerSpec describes one registered public data layer.
type LayerSpec struct {
	ID               string
	Builtin          bool
	DefaultEnabled   bool
	RequiresToken    bool
	AllowGateFetch   bool
	TTL              time.Duration
	Attribution      string
	License          string
	LicenseURL       string
	LowCoverageTests []string
}

var catalog = []LayerSpec{
	{
		ID:             LayerDayNight,
		Builtin:        true,
		DefaultEnabled: true,
		RequiresToken:  false,
		AllowGateFetch: false,
		TTL:            0,
		Attribution:    "Image courtesy of NASA Earth Observatory / Goddard Space Flight Center",
		License:        "Public Domain",
		LicenseURL:     "https://www.nasa.gov/nasa-brand-center/images-and-media/",
	},
	{
		ID:             LayerAtlas,
		Builtin:        false,
		DefaultEnabled: true,
		RequiresToken:  false,
		AllowGateFetch: true,
		TTL:            12 * time.Hour,
		Attribution:    "Data provided by RIPE Atlas (RIPE NCC)",
		License:        "RIPE Atlas Service Terms",
		LicenseURL:     "https://atlas.ripe.net/docs/apis/rest-api-manual/",
	},
	{
		ID:             LayerTor,
		Builtin:        false,
		DefaultEnabled: true,
		RequiresToken:  false,
		AllowGateFetch: true,
		TTL:            2 * time.Hour,
		Attribution:    "Tor network data from Tor Metrics / Onionoo (CC0)",
		License:        "CC0 1.0",
		LicenseURL:     "https://metrics.torproject.org/about.html",
	},
	{
		ID:               LayerOONI,
		Builtin:          false,
		DefaultEnabled:   true,
		RequiresToken:    false,
		AllowGateFetch:   true,
		TTL:              12 * time.Hour,
		Attribution:      "Data from Open Observatory of Network Interference (OONI), CC BY-NC-SA 4.0",
		License:          "CC BY-NC-SA 4.0",
		LicenseURL:       "https://creativecommons.org/licenses/by-nc-sa/4.0/",
		LowCoverageTests: []string{"vanilla_tor", "riseupvpn"},
	},
	{
		ID:             LayerRadar,
		Builtin:        false,
		DefaultEnabled: false,
		RequiresToken:  true,
		AllowGateFetch: false, // Radar token must never leave the center.
		TTL:            15 * time.Minute,
		Attribution:    "Data from Cloudflare Radar, CC BY-NC 4.0",
		License:        "CC BY-NC 4.0",
		LicenseURL:     "https://developers.cloudflare.com/radar/",
	},
}

// Catalog returns a copy of all registered layer definitions in display order.
func Catalog() []LayerSpec {
	out := make([]LayerSpec, len(catalog))
	for i, spec := range catalog {
		if len(spec.LowCoverageTests) > 0 {
			spec.LowCoverageTests = append([]string(nil), spec.LowCoverageTests...)
		}
		out[i] = spec
	}
	return out
}

// Lookup returns the layer specification for id.
func Lookup(id string) (LayerSpec, bool) {
	for _, spec := range catalog {
		if spec.ID == id {
			if len(spec.LowCoverageTests) > 0 {
				spec.LowCoverageTests = append([]string(nil), spec.LowCoverageTests...)
			}
			return spec, true
		}
	}
	return LayerSpec{}, false
}

// DefaultLayerStates returns the default enabled map for fetchable layers.
func DefaultLayerStates() map[string]bool {
	out := make(map[string]bool, len(catalog)-1)
	for _, spec := range catalog {
		if spec.Builtin {
			continue
		}
		out[spec.ID] = spec.DefaultEnabled
	}
	return out
}

// RetryDelay computes bounded exponential backoff starting at 15m up to 6h.
func RetryDelay(failures int) time.Duration {
	if failures <= 1 {
		return RetryBaseDelay
	}
	delay := RetryBaseDelay
	for i := 1; i < failures && delay < RetryMaxDelay; i++ {
		delay *= 2
		if delay > RetryMaxDelay {
			return RetryMaxDelay
		}
	}
	if delay > RetryMaxDelay {
		return RetryMaxDelay
	}
	return delay
}
