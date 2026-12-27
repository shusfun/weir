package kernelconf

import (
	"errors"
	"fmt"
	"strings"

	"github.com/shusfun/weir/internal/kernelconf/model"
	"github.com/shusfun/weir/packages/contracts"
)

type edgeFrontBackendSpec struct {
	BackendPort     int
	Transport       string
	OrigPath        string
	OrigServiceName string
}

type edgeFrontPlan struct {
	byNode        map[int64]edgeFrontBackendSpec
	backendPorts  map[int]bool
	listenerPorts map[int]bool
}

func parseEdgeFrontPlan(cfg contracts.GateConfig, bridges []bridgeView) (edgeFrontPlan, error) {
	plan := edgeFrontPlan{
		byNode:        map[int64]edgeFrontBackendSpec{},
		backendPorts:  map[int]bool{},
		listenerPorts: map[int]bool{},
	}
	if cfg.EdgeFront == nil {
		return plan, nil
	}
	if err := cfg.EdgeFront.Validate(); err != nil {
		return edgeFrontPlan{}, err
	}
	reserved := map[int]bool{
		cfg.Ports.XrayStats:    true,
		cfg.Ports.SingboxStats: true,
	}
	for _, b := range bridges {
		reserved[b.plan.Port] = true
	}
	for _, o := range cfg.Observers {
		if o.Port > 0 {
			reserved[o.Port] = true
		}
	}
	portOwner := map[int]int64{}
	for _, l := range cfg.EdgeFront.Listeners {
		if plan.listenerPorts[l.Port] || reserved[l.Port] || plan.backendPorts[l.Port] {
			return edgeFrontPlan{}, fmt.Errorf("edgefront listener port %d conflict", l.Port)
		}
		plan.listenerPorts[l.Port] = true
		for _, r := range l.Routes {
			if reserved[r.BackendPort] || plan.listenerPorts[r.BackendPort] {
				return edgeFrontPlan{}, fmt.Errorf("edgefront backend port %d conflict", r.BackendPort)
			}
			if owner, exists := portOwner[r.BackendPort]; exists && owner != r.NodeID {
				return edgeFrontPlan{}, fmt.Errorf("edgefront backend port %d shared by multiple nodes", r.BackendPort)
			}
			if prev, exists := plan.byNode[r.NodeID]; exists {
				if prev.BackendPort != r.BackendPort || prev.Transport != r.Transport ||
					(prev.OrigPath != "" && r.OrigPath != "" && prev.OrigPath != r.OrigPath) ||
					(prev.OrigServiceName != "" && r.OrigServiceName != "" && prev.OrigServiceName != r.OrigServiceName) {
					return edgeFrontPlan{}, fmt.Errorf("edgefront node %d has conflicting backend routes", r.NodeID)
				}
				if prev.OrigPath == "" {
					prev.OrigPath = r.OrigPath
				}
				if prev.OrigServiceName == "" {
					prev.OrigServiceName = r.OrigServiceName
				}
				plan.byNode[r.NodeID] = prev
				continue
			}
			portOwner[r.BackendPort] = r.NodeID
			plan.backendPorts[r.BackendPort] = true
			plan.byNode[r.NodeID] = edgeFrontBackendSpec{
				BackendPort:     r.BackendPort,
				Transport:       r.Transport,
				OrigPath:        r.OrigPath,
				OrigServiceName: r.OrigServiceName,
			}
		}
	}
	return plan, nil
}

func applyEdgeFrontInbounds(inbounds []model.Inbound, rawInbounds []contracts.Inbound, plan edgeFrontPlan) ([]model.Inbound, map[int]bool, error) {
	managedBackends := map[int]bool{}
	for p := range plan.backendPorts {
		managedBackends[p] = true
	}
	for _, raw := range rawInbounds {
		if hasTrustedXFFKey(raw.Settings) {
			return nil, nil, errors.New("严禁启用 trustedXForwardedFor")
		}
	}
	out := make([]model.Inbound, len(inbounds))
	copy(out, inbounds)
	for i := range out {
		item := &out[i]
		if item.Listen != "" && item.Listen != "0.0.0.0" && !isLoopback(item.Listen) {
			return nil, nil, fmt.Errorf("inbound %d: invalid listen address %q", item.ID, item.Listen)
		}
		if spec, ok := plan.byNode[item.ID]; ok {
			if item.Core != model.CoreXray && item.Core != model.CoreSingbox {
				return nil, nil, fmt.Errorf("inbound %d: edgefront backend requires xray or sing-box kernel", item.ID)
			}
			if item.Network != "" && !strings.EqualFold(item.Network, spec.Transport) {
				return nil, nil, fmt.Errorf("inbound %d: edgefront transport %q mismatches inbound network %q", item.ID, spec.Transport, item.Network)
			}
			item.Network = spec.Transport
			item.Listen = "127.0.0.1"
			item.Port = spec.BackendPort
			item.Security = "none"
			item.CertificateID = 0
			item.TLSCertFile = ""
			item.TLSKeyFile = ""
			if spec.OrigPath != "" {
				switch spec.Transport {
				case contracts.EdgeTransportWS, contracts.EdgeTransportHTTPUpgrade:
					item.WsPath = spec.OrigPath
					if spec.Transport == contracts.EdgeTransportHTTPUpgrade {
						item.HTTPUpgradePath = spec.OrigPath
					}
				case contracts.EdgeTransportXHTTP:
					item.XHTTPPath = spec.OrigPath
				}
			}
			if spec.OrigServiceName != "" && spec.Transport == contracts.EdgeTransportGRPC {
				item.GrpcServiceName = spec.OrigServiceName
			}
			managedBackends[item.Port] = true
			continue
		}
		if plan.backendPorts[item.Port] || plan.listenerPorts[item.Port] {
			return nil, nil, fmt.Errorf("inbound %d: port %d conflicts with edgefront", item.ID, item.Port)
		}
		if (item.Core == model.CoreXray || item.Core == model.CoreSingbox) && isLoopback(item.Listen) {
			managedBackends[item.Port] = true
		}
	}
	return out, managedBackends, nil
}

func hasTrustedXFFKey(node any) bool {
	switch n := node.(type) {
	case map[string]any:
		for k, v := range n {
			if strings.EqualFold(k, "trustedXForwardedFor") || strings.EqualFold(k, "trusted_x_forwarded_for") {
				return true
			}
			if hasTrustedXFFKey(v) {
				return true
			}
		}
	case []any:
		for _, v := range n {
			if hasTrustedXFFKey(v) {
				return true
			}
		}
	}
	return false
}
