package contracts

import (
	"errors"
	"net/netip"
	"strings"
	"time"
)

const (
	EdgeTransportWS          = "ws"
	EdgeTransportHTTPUpgrade = "httpupgrade"
	EdgeTransportXHTTP       = "xhttp"
	EdgeTransportGRPC        = "grpc"
)

var DefaultCloudflareIPv4CIDRs = []string{
	"173.245.48.0/20",
	"103.21.244.0/22",
	"103.22.200.0/22",
	"103.31.4.0/22",
	"141.101.64.0/18",
	"108.162.192.0/18",
	"190.93.240.0/20",
	"188.114.96.0/20",
	"197.234.240.0/22",
	"198.41.128.0/17",
	"162.158.0.0/15",
	"104.16.0.0/13",
	"104.24.0.0/14",
	"172.64.0.0/13",
	"131.0.72.0/22",
}

var DefaultCloudflareIPv6CIDRs = []string{
	"2400:cb00::/32",
	"2606:4700::/32",
	"2803:f800::/32",
	"2405:b500::/32",
	"2405:8100::/32",
	"2a06:98c0::/29",
	"2c0f:f248::/32",
}

var defaultCloudflarePrefixes = func() []netip.Prefix {
	cidrs := append(append([]string(nil), DefaultCloudflareIPv4CIDRs...), DefaultCloudflareIPv6CIDRs...)
	out := make([]netip.Prefix, 0, len(cidrs))
	for _, raw := range cidrs {
		out = append(out, netip.MustParsePrefix(raw))
	}
	return out
}()

func DefaultCloudflareCIDRs() []string {
	out := make([]string, 0, len(DefaultCloudflareIPv4CIDRs)+len(DefaultCloudflareIPv6CIDRs))
	out = append(out, DefaultCloudflareIPv4CIDRs...)
	out = append(out, DefaultCloudflareIPv6CIDRs...)
	return out
}

func DefaultCloudflarePrefixes() []netip.Prefix {
	return append([]netip.Prefix(nil), defaultCloudflarePrefixes...)
}

func IsCloudflareIP(addr netip.Addr) bool {
	if !addr.IsValid() {
		return false
	}
	addr = addr.Unmap()
	for _, p := range defaultCloudflarePrefixes {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

type EdgeFrontConfig struct {
	Listeners         []EdgeFrontListener `json:"listeners,omitempty"`
	TrustedCloudflare []string            `json:"trusted_cloudflare,omitempty"`
	ScoutProbeSecret  *ScoutProbeSecret   `json:"scout_probe_secret,omitempty"`
}

type EdgeFrontListener struct {
	Port   int              `json:"port"`
	CertID int64            `json:"cert_id"`
	SNIs   []string         `json:"snis,omitempty"`
	Routes []EdgeFrontRoute `json:"routes"`
}

type EdgeFrontRoute struct {
	NodeID          int64  `json:"node_id"`
	CandidateCode   string `json:"candidate_code"`
	LinkTagPrefix   string `json:"link_tag_prefix,omitempty"`
	PathPrefix      string `json:"path_prefix,omitempty"`
	Transport       string `json:"transport"`
	BackendPort     int    `json:"backend_port"`
	OrigPath        string `json:"orig_path,omitempty"`
	OrigServiceName string `json:"orig_service_name,omitempty"`
}

type ScoutProbeSecret struct {
	KeyID     string    `json:"key_id"`
	Secret    string    `json:"secret"`
	ExpiresAt time.Time `json:"expires_at"`
}

type EdgeObsBatch struct {
	GateID  int64                 `json:"gate_id"`
	SentAt  time.Time             `json:"sent_at"`
	Reports []EdgeObsBucketReport `json:"reports"`
}

type EdgeObsBucketReport struct {
	NodeID        int64     `json:"node_id"`
	CandidateCode string    `json:"candidate_code"`
	BucketID      string    `json:"bucket_id"`
	Colo          string    `json:"colo,omitempty"`
	HourAt        time.Time `json:"hour_at"`
	LinkTagsSeen  []string  `json:"link_tags_seen,omitempty"`
	HCHits        int64     `json:"hc_hits"`
	TrafficConns  int64     `json:"traffic_conns"`
	BytesDown     int64     `json:"bytes_down"`
	DurationMS    int64     `json:"duration_ms"`
	ErrCount      int64     `json:"err_count"`
}

func validEdgeTransport(v string) bool {
	switch v {
	case EdgeTransportWS, EdgeTransportHTTPUpgrade, EdgeTransportXHTTP, EdgeTransportGRPC:
		return true
	default:
		return false
	}
}

func (c EdgeFrontConfig) Validate() error {
	for _, raw := range c.TrustedCloudflare {
		if _, err := netip.ParsePrefix(strings.TrimSpace(raw)); err != nil {
			return errors.New("edge_front_trusted_cloudflare_invalid")
		}
	}
	if c.ScoutProbeSecret != nil {
		if err := c.ScoutProbeSecret.Validate(); err != nil {
			return err
		}
	}
	for _, l := range c.Listeners {
		if err := l.Validate(); err != nil {
			return err
		}
	}
	return nil
}

func (s ScoutProbeSecret) Validate() error {
	if strings.TrimSpace(s.KeyID) == "" || len(s.KeyID) > 64 || strings.TrimSpace(s.Secret) == "" || len(s.Secret) > 512 || s.ExpiresAt.IsZero() {
		return errors.New("scout_probe_secret_invalid")
	}
	return nil
}

func (l EdgeFrontListener) Validate() error {
	if l.Port < 1 || l.Port > 65535 || l.CertID < 1 {
		return errors.New("edge_front_listener_invalid")
	}
	for _, sni := range l.SNIs {
		if strings.TrimSpace(sni) == "" || len(sni) > 253 || strings.ContainsAny(sni, "/\\\r\n\x00") {
			return errors.New("edge_front_sni_invalid")
		}
	}
	for _, r := range l.Routes {
		if err := r.Validate(); err != nil {
			return err
		}
	}
	return nil
}

func (r EdgeFrontRoute) Validate() error {
	if r.NodeID < 1 || strings.TrimSpace(r.CandidateCode) == "" || len(r.CandidateCode) > 64 {
		return errors.New("edge_front_route_invalid")
	}
	if !validEdgeTransport(r.Transport) || r.BackendPort < 1 || r.BackendPort > 65535 {
		return errors.New("edge_front_route_invalid")
	}
	if len(r.LinkTagPrefix) > 128 || len(r.PathPrefix) > 256 || len(r.OrigPath) > 256 || len(r.OrigServiceName) > 256 {
		return errors.New("edge_front_route_invalid")
	}
	if r.LinkTagPrefix == "" && r.PathPrefix == "" {
		return errors.New("edge_front_route_prefix_required")
	}
	if r.PathPrefix != "" && !strings.HasPrefix(r.PathPrefix, "/") {
		return errors.New("edge_front_path_prefix_invalid")
	}
	if strings.ContainsAny(r.PathPrefix+r.OrigPath+r.OrigServiceName+r.LinkTagPrefix, "\r\n\x00") {
		return errors.New("edge_front_route_invalid")
	}
	return nil
}

func (b EdgeObsBatch) Validate() error {
	if b.GateID < 1 || b.SentAt.IsZero() || len(b.Reports) > 10000 {
		return errors.New("edge_obs_batch_invalid")
	}
	for _, r := range b.Reports {
		if err := r.Validate(); err != nil {
			return err
		}
	}
	return nil
}

func (r EdgeObsBucketReport) Validate() error {
	if r.NodeID < 1 || strings.TrimSpace(r.CandidateCode) == "" || len(r.CandidateCode) > 64 || strings.TrimSpace(r.BucketID) == "" || len(r.BucketID) > 64 || r.HourAt.IsZero() {
		return errors.New("edge_obs_report_invalid")
	}
	if len(r.Colo) > 32 || r.HCHits < 0 || r.TrafficConns < 0 || r.BytesDown < 0 || r.DurationMS < 0 || r.ErrCount < 0 {
		return errors.New("edge_obs_report_invalid")
	}
	for _, tag := range r.LinkTagsSeen {
		if tag == "" || len(tag) > 64 {
			return errors.New("edge_obs_report_invalid")
		}
	}
	return nil
}
