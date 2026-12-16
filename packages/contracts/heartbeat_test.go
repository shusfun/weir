package contracts

import (
	"encoding/json"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestHeartbeatDigestIgnoresSamplingAndOrdering(t *testing.T) {
	h := Heartbeat{Version: "v1", Arch: "amd64", ListeningPorts: []ListeningPort{{Port: 443, Proto: "tcp", Owner: &PortOwner{Kind: "xray", ID: "in-1", Label: "VLESS"}}, {Port: 53, Proto: "udp"}}, Kernels: map[string]string{"xray": "v1"}, Host: &HostSample{ObservedAt: time.Now()}, SelfUpdate: &SelfUpdateStatus{Version: "v2", State: "downloading", Done: 10, At: time.Now()}}
	digest, err := HeartbeatDigest(h)
	if err != nil {
		t.Fatal(err)
	}
	copy := h
	copy.Protocol, copy.Full, copy.Digest = 2, true, "untrusted"
	copy.Host = &HostSample{ObservedAt: time.Now().Add(time.Hour), ObservationID: "another"}
	copy.SelfUpdate = &SelfUpdateStatus{Version: "v2", State: "downloading", Done: 10, At: time.Now().Add(time.Hour)}
	copy.ListeningPorts = []ListeningPort{h.ListeningPorts[1], h.ListeningPorts[0]}
	other, err := HeartbeatDigest(copy)
	if err != nil || other != digest {
		t.Fatal("volatile fields changed snapshot digest", err)
	}
	copy.SelfUpdate.Done++
	other, _ = HeartbeatDigest(copy)
	if other == digest {
		t.Fatal("actual progress change lost")
	}
	copy.SelfUpdate = &SelfUpdateStatus{Version: "v2", State: "downloading", Done: 10, At: time.Now()}
	copy.ListeningPorts = []ListeningPort{{Port: 443, Proto: "tcp", Owner: &PortOwner{Kind: "edgefront", ID: "in-1", Label: "CF"}}, h.ListeningPorts[1]}
	other, _ = HeartbeatDigest(copy)
	if other == digest {
		t.Fatal("port owner change lost")
	}
	if h.ListeningPorts[0].Port != 443 {
		t.Fatal("digest mutated its input")
	}
}

func TestNetbucketAssetsContract(t *testing.T) {
	assets := DefaultNetbucketAssets()
	if len(assets) != 2 {
		t.Fatalf("assets len = %d", len(assets))
	}
	for _, fam := range []string{"v4", "v6"} {
		a, ok := NetbucketAssetFor(fam)
		if !ok || a.Validate() != nil {
			t.Fatalf("asset %s invalid: ok=%v err=%v", fam, ok, a.Validate())
		}
		if a.Tag != NetbucketTag || a.Size <= 0 || len(a.SHA256) != 64 {
			t.Fatalf("unexpected metadata %s: %+v", fam, a)
		}
	}
	if _, ok := NetbucketAssetFor("v5"); ok {
		t.Fatal("unexpected v5 family")
	}
	zero := assets["v4"]
	zero.SHA256 = strings.Repeat("0", 64)
	if zero.Validate() == nil {
		t.Fatal("all-zero sha256 accepted")
	}
	badURL := assets["v4"]
	badURL.URLs = []string{"http://example.com/a.xdb"}
	if badURL.Validate() == nil {
		t.Fatal("non-https url accepted")
	}
	badSize := assets["v6"]
	badSize.Size = MaxNetbucketBytes + 1
	if badSize.Validate() == nil {
		t.Fatal("oversized asset accepted")
	}
}

func TestEdgeFrontContractAndCloudflareCIDRs(t *testing.T) {
	if !IsCloudflareIP(netip.MustParseAddr("104.16.0.1")) {
		t.Fatal("104.16.0.1 must match Cloudflare IPv4")
	}
	if !IsCloudflareIP(netip.MustParseAddr("::ffff:172.64.0.1")) {
		t.Fatal("mapped Cloudflare IPv4 must match")
	}
	if !IsCloudflareIP(netip.MustParseAddr("2606:4700:4700::1111")) {
		t.Fatal("2606:4700:4700::1111 must match Cloudflare IPv6")
	}
	if IsCloudflareIP(netip.MustParseAddr("8.8.8.8")) || IsCloudflareIP(netip.Addr{}) {
		t.Fatal("non-Cloudflare IP matched")
	}
	cfg := EdgeFrontConfig{
		TrustedCloudflare: DefaultCloudflareCIDRs(),
		ScoutProbeSecret:  &ScoutProbeSecret{KeyID: "k1", Secret: "sec", ExpiresAt: time.Now().Add(time.Hour)},
		Listeners: []EdgeFrontListener{{
			Port:   443,
			CertID: 1,
			SNIs:   []string{"edge.example.test"},
			Routes: []EdgeFrontRoute{{
				NodeID:        10,
				CandidateCode: "cf-1",
				PathPrefix:    "/ws-10",
				Transport:     EdgeTransportWS,
				BackendPort:   10443,
				OrigPath:      "/ws",
			}},
		}},
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("valid edge front rejected: %v", err)
	}
	badTransport := cfg
	badTransport.Listeners = []EdgeFrontListener{{Port: 443, CertID: 1, Routes: []EdgeFrontRoute{{NodeID: 1, CandidateCode: "c", PathPrefix: "/a", Transport: "tcp", BackendPort: 8000}}}}
	if badTransport.Validate() == nil {
		t.Fatal("invalid transport accepted")
	}
	badCIDR := cfg
	badCIDR.TrustedCloudflare = []string{"not-a-cidr"}
	if badCIDR.Validate() == nil {
		t.Fatal("invalid CIDR accepted")
	}
	batch := EdgeObsBatch{
		GateID: 2,
		SentAt: time.Now().UTC(),
		Reports: []EdgeObsBucketReport{{
			NodeID: 10, CandidateCode: "cf-1", BucketID: "cn:ct:guangdong", Colo: "HKG",
			HourAt: time.Now().UTC().Truncate(time.Hour), LinkTagsSeen: []string{"t1"},
			HCHits: 3, TrafficConns: 5, BytesDown: 4096, DurationMS: 120, ErrCount: 0,
		}},
	}
	if err := batch.Validate(); err != nil {
		t.Fatalf("valid obs batch rejected: %v", err)
	}
	batch.Reports[0].ErrCount = -1
	if batch.Validate() == nil {
		t.Fatal("negative count accepted")
	}
}

func TestScoutRoleCapabilitiesRequirementsAndTasks(t *testing.T) {
	pr := PairRequest{Name: "scout-1", PublicKey: "pk", Token: "tok", Role: GateRoleScout}
	if err := pr.Validate(); err != nil || EffectiveGateRole(pr.Role) != GateRoleScout {
		t.Fatalf("valid scout pair rejected: %v", err)
	}
	if EffectiveGateRole("") != GateRoleGate {
		t.Fatal("empty role must default to gate")
	}
	if err := (PairRequest{Name: "x", PublicKey: "pk", Token: "tok", Role: "admin"}).Validate(); err == nil {
		t.Fatal("invalid pair role accepted")
	}

	cap := CapabilityDocument{
		Protocol: AgentProtocol,
		Version:  "0.1.46",
		Arch:     "amd64",
		Role:     GateRoleScout,
		Region:   "cn",
		ISP:      "ct",
		Province: "guangdong",
		Tasks:    map[string]int{TaskEdgeDiscover: 1, TaskEdgeMeasure: 1},
	}
	if err := cap.Validate(); err != nil {
		t.Fatalf("valid capability rejected: %v", err)
	}
	for name, mutate := range map[string]func(*CapabilityDocument){
		"bad_role":     func(c *CapabilityDocument) { c.Role = "invalid" },
		"bad_isp":      func(c *CapabilityDocument) { c.ISP = "CT!" },
		"bad_province": func(c *CapabilityDocument) { c.Province = "../gd" },
	} {
		t.Run(name, func(t *testing.T) {
			cp := cap
			mutate(&cp)
			if cp.Validate() == nil {
				t.Fatalf("%s accepted", name)
			}
		})
	}

	req := TaskRequirements{ISP: "ct", Province: "guangdong"}
	res := WorkerResources{Concurrency: 1}
	if !req.Matches(1, TaskEdgeDiscover, 1, cap, res) {
		t.Fatal("matching isp/province rejected")
	}
	for name, mutate := range map[string]func(*CapabilityDocument){
		"empty_isp":      func(c *CapabilityDocument) { c.ISP = "" },
		"wrong_isp":      func(c *CapabilityDocument) { c.ISP = "cu" },
		"empty_province": func(c *CapabilityDocument) { c.Province = "" },
		"wrong_province": func(c *CapabilityDocument) { c.Province = "zhejiang" },
	} {
		t.Run("match_"+name, func(t *testing.T) {
			cp := cap
			mutate(&cp)
			if req.Matches(1, TaskEdgeDiscover, 1, cp, res) {
				t.Fatalf("%s matched", name)
			}
		})
	}
	if (TaskRequirements{ISP: "INVALID!"}).Validate() == nil {
		t.Fatal("invalid requirement isp accepted")
	}

	discoverBody, _ := json.Marshal(EdgeDiscoverTask{Domains: []string{"cf.example.test"}, IPs: []string{"1.1.1.1"}, Concurrency: 4, TimeoutMS: 5000})
	if err := ValidateTaskPayload(TaskEdgeDiscover, 1, discoverBody); err != nil {
		t.Fatalf("valid edge.discover rejected: %v", err)
	}
	if err := ValidateTaskPayload(TaskEdgeDiscover, 1, json.RawMessage(`{}`)); err == nil {
		t.Fatal("empty edge.discover accepted")
	}
	measureBody, _ := json.Marshal(EdgeMeasureTask{
		Targets: []EdgeMeasureTarget{{NodeID: 1, CandidateCode: "c1", IP: "104.16.0.1", Port: 443, SNI: "a.example.test", Transport: EdgeTransportXHTTP, Path: "/xhttp"}},
	})
	if err := ValidateTaskPayload(TaskEdgeMeasure, 1, measureBody); err != nil {
		t.Fatalf("valid edge.measure rejected: %v", err)
	}
	if err := ValidateTaskPayload(TaskEdgeMeasure, 1, json.RawMessage(`{"targets":[{"node_id":1,"candidate_code":"c1","ip":"bad","port":443,"sni":"a.test","transport":"ws"}]}`)); err == nil {
		t.Fatal("invalid edge.measure ip accepted")
	}
}
