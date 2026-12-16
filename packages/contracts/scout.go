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
