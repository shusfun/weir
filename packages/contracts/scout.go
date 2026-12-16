package contracts

import (
	"errors"
	"net/netip"
	"regexp"
	"strings"
	"time"
)

const (
	GateRoleGate  = "gate"
	GateRoleScout = "scout"
)

var netSlugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

func ValidGateRole(role string) bool {
	return role == "" || role == GateRoleGate || role == GateRoleScout
}

func EffectiveGateRole(role string) string {
	if role == GateRoleScout {
		return GateRoleScout
	}
	return GateRoleGate
}

func (r PairRequest) Validate() error {
	if !ValidGateRole(r.Role) {
		return errors.New("invalid_gate_role")
	}
	if len(r.Name) > 100 || strings.TrimSpace(r.PublicKey) == "" || strings.TrimSpace(r.Token) == "" {
		return errors.New("invalid_pair_request")
	}
	return nil
}

type EdgeDiscoverTask struct {
	Domains     []string `json:"domains,omitempty"`
	IPs         []string `json:"ips,omitempty"`
	Concurrency int      `json:"concurrency,omitempty"`
	TimeoutMS   int      `json:"timeout_ms,omitempty"`
}

type EdgeDiscoverCandidate struct {
	IP        string `json:"ip"`
	Colo      string `json:"colo,omitempty"`
	LatencyMS int64  `json:"latency_ms,omitempty"`
	OK        bool   `json:"ok"`
	Error     string `json:"error,omitempty"`
}

type EdgeDiscoverResult struct {
	ObservedAt time.Time               `json:"observed_at"`
	BucketID   string                  `json:"bucket_id,omitempty"`
	Candidates []EdgeDiscoverCandidate `json:"candidates"`
}

type EdgeMeasureTarget struct {
	NodeID        int64  `json:"node_id"`
	CandidateCode string `json:"candidate_code"`
	IP            string `json:"ip"`
	Port          int    `json:"port"`
	SNI           string `json:"sni"`
	Transport     string `json:"transport"`
	Path          string `json:"path,omitempty"`
	ServiceName   string `json:"service_name,omitempty"`
	ProbeSecret   string `json:"probe_secret,omitempty"`
	DownloadBytes int64  `json:"download_bytes,omitempty"`
}

type EdgeMeasureTask struct {
	Targets     []EdgeMeasureTarget `json:"targets"`
	Concurrency int                 `json:"concurrency,omitempty"`
	TimeoutMS   int                 `json:"timeout_ms,omitempty"`
}

type EdgeMeasureSample struct {
	NodeID        int64    `json:"node_id"`
	CandidateCode string   `json:"candidate_code"`
	IP            string   `json:"ip"`
	Status        string   `json:"status"`
	Colo          string   `json:"colo,omitempty"`
	LatencyMS     int64    `json:"latency_ms,omitempty"`
	Bytes         int64    `json:"bytes,omitempty"`
	ProbeBps      *float64 `json:"probe_bps,omitempty"`
	Stage         string   `json:"stage,omitempty"`
	Error         string   `json:"error,omitempty"`
}

type EdgeMeasureResult struct {
	ObservedAt time.Time           `json:"observed_at"`
	BucketID   string              `json:"bucket_id,omitempty"`
	Samples    []EdgeMeasureSample `json:"samples"`
}

func (t EdgeDiscoverTask) Validate() error {
	if len(t.Domains) == 0 && len(t.IPs) == 0 {
		return errors.New("edge_discover_targets_required")
	}
	if len(t.Domains) > 100 || len(t.IPs) > 512 || t.Concurrency < 0 || t.Concurrency > 32 || t.TimeoutMS < 0 || t.TimeoutMS > 120000 {
		return errors.New("edge_discover_task_invalid")
	}
	for _, d := range t.Domains {
		if strings.TrimSpace(d) == "" || len(d) > 253 || strings.ContainsAny(d, "/\\\r\n\x00") {
			return errors.New("edge_discover_domain_invalid")
		}
	}
	for _, rawIP := range t.IPs {
		addr, err := netip.ParseAddr(strings.TrimSpace(rawIP))
		if err != nil || !addr.IsValid() {
			return errors.New("edge_discover_ip_invalid")
		}
	}
	return nil
}

func (t EdgeMeasureTask) Validate() error {
	if len(t.Targets) == 0 || len(t.Targets) > 256 || t.Concurrency < 0 || t.Concurrency > 32 || t.TimeoutMS < 0 || t.TimeoutMS > 120000 {
		return errors.New("edge_measure_task_invalid")
	}
	for _, target := range t.Targets {
		if err := target.Validate(); err != nil {
			return err
		}
	}
	return nil
}

func (t EdgeMeasureTarget) Validate() error {
	if t.NodeID < 1 || strings.TrimSpace(t.CandidateCode) == "" || len(t.CandidateCode) > 64 {
		return errors.New("edge_measure_target_invalid")
	}
	addr, err := netip.ParseAddr(strings.TrimSpace(t.IP))
	if err != nil || !addr.IsValid() {
		return errors.New("edge_measure_ip_invalid")
	}
	if t.Port < 1 || t.Port > 65535 || strings.TrimSpace(t.SNI) == "" || len(t.SNI) > 253 || !validEdgeTransport(t.Transport) {
		return errors.New("edge_measure_target_invalid")
	}
	if t.DownloadBytes < 0 || t.DownloadBytes > 32<<20 || len(t.ProbeSecret) > 512 || len(t.Path) > 256 || len(t.ServiceName) > 256 {
		return errors.New("edge_measure_target_invalid")
	}
	if strings.ContainsAny(t.SNI+t.Path+t.ServiceName+t.ProbeSecret, "\r\n\x00") {
		return errors.New("edge_measure_target_invalid")
	}
	return nil
}
