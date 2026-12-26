package publiclayers

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

var (
	ErrUnknownLayer         = errors.New("public_layer_not_found")
	ErrBuiltinLayer         = errors.New("public_layer_builtin")
	ErrNotModified          = errors.New("public_layer_not_modified")
	ErrEmptySnapshot        = errors.New("public_layer_empty_snapshot")
	ErrSnapshotTooLarge     = errors.New("public_layer_snapshot_too_large")
	ErrInvalidResponse      = errors.New("public_layer_invalid_response")
	ErrRadarTokenMissing    = errors.New("public_layer_radar_token_missing")
	ErrRadarGateUnsupported = errors.New("public_layer_radar_gate_unsupported")
	ErrUnauthorized         = errors.New("public_layer_upstream_unauthorized")
	ErrUpstreamStatus       = errors.New("public_layer_upstream_status")
)

// Snapshot is the normalized, attributed payload persisted to disk and served to clients.
type Snapshot struct {
	Layer       string    `json:"layer"`
	Schema      int       `json:"schema"`
	GeneratedAt time.Time `json:"generated_at"`
	Attribution string    `json:"attribution"`
	License     string    `json:"license"`
	LicenseURL  string    `json:"license_url"`
	Partial     bool      `json:"partial,omitempty"`
	Truncated   bool      `json:"truncated,omitempty"`
	Dropped     int       `json:"dropped,omitempty"`
	Data        any       `json:"data"`
}

// Meta is the sidecar metadata persisted beside <layer>.json.
type Meta struct {
	Layer         string     `json:"layer"`
	Schema        int        `json:"schema"`
	UpdatedAt     time.Time  `json:"updated_at"`
	CheckedAt     time.Time  `json:"checked_at"`
	SHA256        string     `json:"sha256"`
	ContentSHA256 string     `json:"content_sha256,omitempty"`
	ETag          string     `json:"etag"`
	UpstreamETag  string     `json:"upstream_etag,omitempty"`
	LastModified  string     `json:"last_modified,omitempty"`
	Size          int        `json:"size"`
	Partial       bool       `json:"partial,omitempty"`
	Truncated     bool       `json:"truncated,omitempty"`
	LastError     string     `json:"last_error,omitempty"`
	LastErrorCode string     `json:"last_error_code,omitempty"`
	Failures      int        `json:"failures,omitempty"`
	NextAttemptAt *time.Time `json:"next_attempt_at,omitempty"`
}

// AtlasData stores aggregated RIPE Atlas probe/anchor density.
type AtlasData struct {
	ProbesTotal  int            `json:"probes_total"`
	AnchorsTotal int            `json:"anchors_total"`
	GridStepDeg  float64        `json:"grid_step_deg"`
	Points       []AtlasPoint   `json:"points"`
	Countries    []AtlasCountry `json:"countries"`
	PagesFetched int            `json:"pages_fetched"`
}

type AtlasPoint struct {
	Lat         float64 `json:"lat"`
	Lon         float64 `json:"lon"`
	Count       int     `json:"count"`
	AnchorCount int     `json:"anchor_count"`
}

type AtlasCountry struct {
	CC      string `json:"cc"`
	Probes  int    `json:"probes"`
	Anchors int    `json:"anchors"`
}

// TorData stores Tor Onionoo aggregates grouped by country and ASN.
type TorData struct {
	TotalRelays    int          `json:"total_relays"`
	TotalBandwidth int64        `json:"total_bandwidth_bps"`
	Countries      []TorCountry `json:"countries"`
	ASNs           []TorASN     `json:"asns"`
}

type TorCountry struct {
	CC        string `json:"cc"`
	Relays    int    `json:"relays"`
	Bandwidth int64  `json:"bandwidth_bps"`
}

type TorASN struct {
	ASN       string `json:"asn"`
	Name      string `json:"name,omitempty"`
	CC        string `json:"cc,omitempty"`
	Relays    int    `json:"relays"`
	Bandwidth int64  `json:"bandwidth_bps"`
}

// OONIData stores aggregated OONI censorship/reachability measurements by country.
type OONIData struct {
	Since        string     `json:"since"`
	Until        string     `json:"until"`
	PartialTests []string   `json:"partial_tests,omitempty"`
	Tests        []OONITest `json:"tests"`
}

type OONITest struct {
	Name        string        `json:"name"`
	LowCoverage bool          `json:"low_coverage"`
	Countries   []OONICountry `json:"countries"`
}

type OONICountry struct {
	CC          string   `json:"cc"`
	OK          int64    `json:"ok"`
	Anomaly     int64    `json:"anomaly"`
	Confirmed   int64    `json:"confirmed"`
	Failure     int64    `json:"failure"`
	Total       int64    `json:"total"`
	AnomalyRate *float64 `json:"anomaly_rate,omitempty"`
}

// RadarData stores Cloudflare Radar outage annotations and traffic anomalies.
type RadarData struct {
	Outages   []RadarOutage  `json:"outages"`
	Anomalies []RadarAnomaly `json:"anomalies"`
	Partial   bool           `json:"partial,omitempty"`
}

type RadarOutage struct {
	ID          string   `json:"id,omitempty"`
	Scope       string   `json:"scope,omitempty"`
	StartDate   string   `json:"start_date,omitempty"`
	EndDate     string   `json:"end_date,omitempty"`
	EventType   string   `json:"event_type,omitempty"`
	OutageCause string   `json:"outage_cause,omitempty"`
	OutageType  string   `json:"outage_type,omitempty"`
	Locations   []string `json:"locations,omitempty"`
	ASNs        []int    `json:"asns,omitempty"`
}

type RadarAnomaly struct {
	UUID      string   `json:"uuid,omitempty"`
	StartDate string   `json:"start_date,omitempty"`
	EndDate   string   `json:"end_date,omitempty"`
	Status    string   `json:"status,omitempty"`
	Locations []string `json:"locations,omitempty"`
	ASNs      []int    `json:"asns,omitempty"`
}

func normalizeCC(raw string) (string, bool) {
	s := strings.ToUpper(strings.TrimSpace(raw))
	if len(s) != 2 {
		return "", false
	}
	if s[0] < 'A' || s[0] > 'Z' || s[1] < 'A' || s[1] > 'Z' {
		return "", false
	}
	return s, true
}

func validLatLon(lat, lon float64) bool {
	if math.IsNaN(lat) || math.IsInf(lat, 0) || math.IsNaN(lon) || math.IsInf(lon, 0) {
		return false
	}
	return lat >= -90 && lat <= 90 && lon >= -180 && lon <= 180
}

func normalizeASN(raw string) (string, bool) {
	s := strings.ToUpper(strings.TrimSpace(raw))
	if s == "" {
		return "", false
	}
	s = strings.TrimPrefix(s, "AS")
	if s == "" || len(s) > 10 {
		return "", false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return "", false
		}
	}
	n, err := strconv.ParseUint(s, 10, 32)
	if err != nil || n == 0 {
		return "", false
	}
	return "AS" + strconv.FormatUint(n, 10), true
}

func cleanText(raw string, maxRunes int) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	var b strings.Builder
	count := 0
	for _, r := range s {
		if r < 0x20 || r == 0x7f || !utf8.ValidRune(r) {
			continue
		}
		if count >= maxRunes {
			break
		}
		b.WriteRune(r)
		count++
	}
	return strings.TrimSpace(b.String())
}

func decodeJSONObject(raw []byte, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(dst); err != nil {
		return ErrInvalidResponse
	}
	// Reject trailing garbage after the root JSON value.
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return ErrInvalidResponse
	}
	return nil
}

func parseNonNegInt64(raw json.RawMessage) (int64, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return 0, false
	}
	if n, err := strconv.ParseInt(string(trimmed), 10, 64); err == nil {
		if n < 0 {
			return 0, false
		}
		return n, true
	}
	f, err := strconv.ParseFloat(string(trimmed), 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || f < 0 || f > float64(math.MaxInt64/2) {
		return 0, false
	}
	if math.Trunc(f) != f {
		return 0, false
	}
	return int64(f), true
}

func roundCoord(v float64, decimals int) float64 {
	scale := math.Pow(10, float64(decimals))
	return math.Round(v*scale) / scale
}

// ErrorCode extracts a stable, client-safe reason code from a layer error.
func ErrorCode(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrUnknownLayer):
		return "public_layer_not_found"
	case errors.Is(err, ErrBuiltinLayer):
		return "public_layer_builtin"
	case errors.Is(err, ErrEmptySnapshot):
		return "empty_snapshot"
	case errors.Is(err, ErrSnapshotTooLarge):
		return "snapshot_too_large"
	case errors.Is(err, ErrInvalidResponse):
		return "invalid_response"
	case errors.Is(err, ErrRadarTokenMissing):
		return "token_missing"
	case errors.Is(err, ErrRadarGateUnsupported):
		return "radar_gate_unsupported"
	case errors.Is(err, ErrUnauthorized):
		return "upstream_unauthorized"
	case errors.Is(err, ErrUpstreamStatus):
		return "upstream_rejected"
	default:
		return "source_unavailable"
	}
}
