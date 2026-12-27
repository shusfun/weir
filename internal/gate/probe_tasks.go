package gate

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"path/filepath"
	"strings"
	"time"

	"github.com/shusfun/weir/internal/kernelconf"
	"github.com/shusfun/weir/internal/nodeprobe"
	"github.com/shusfun/weir/packages/contracts"
)

func (a *Agent) probeTask(ctx context.Context, task contracts.Task) (json.RawMessage, error) {
	var cfg contracts.GateConfig
	var node contracts.NodeProbeTask
	var batch contracts.SubscriptionProbeTask
	if task.Kind == contracts.TaskNodeProbe || task.Kind == contracts.TaskNodeProbeXray {
		if err := contracts.DecodeStrict(task.Payload, &node, contracts.MaxTaskPayload); err != nil {
			return nil, err
		}
		if err := contracts.ValidateTaskPayload(task.Kind, task.Version, task.Payload); err != nil {
			return nil, err
		}
		cfg.Kernels, cfg.Drivers = node.Kernels, node.Drivers
	} else {
		if err := contracts.DecodeStrict(task.Payload, &batch, contracts.MaxTaskPayload); err != nil {
			return nil, err
		}
		cfg.Kernels, cfg.Drivers = batch.Kernels, batch.Drivers
	}
	kernel := "mihomo"
	if task.Kind == contracts.TaskNodeProbeXray {
		kernel = "xray"
	}
	k, ok := cfg.Kernels[kernel]
	if !ok || len(cfg.Kernels) != 1 {
		return nil, errors.New("probe_kernel_missing")
	}
	if err := a.ensureKernels(ctx, cfg); err != nil {
		return nil, err
	}
	d, err := kernelconf.DriverFor(cfg, kernel)
	if err != nil || d == nil {
		return nil, errors.New("probe_driver_invalid")
	}
	finish := beginTaskStage(ctx, "node.probe", "gate.probeTask")
	defer func() { finish(err) }()
	bin := filepath.Join(a.kernelsDir(), kernel+"-"+k.Version)
	if task.Kind == contracts.TaskNodeProbe || task.Kind == contracts.TaskNodeProbeXray {
		result, e := nodeprobe.Run(ctx, nodeprobe.Options{Binary: bin, KernelVersion: k.Version, Run: d.Run, Check: d.Check, Client: node.Client, UDP: node.UDP, Target: node.Credentials.URL, Token: node.Credentials.Authorization, PublicOnly: true})
		// A failed connectivity check is a valid result, distinct from a failed
		// worker execution. Raw child-process output never crosses this boundary.
		if ctx.Err() != nil {
			err = ctx.Err()
			return nil, err
		}
		if e != nil && result.TCP.Status == "unknown" {
			result.TCP.Why = "probe_execution_failed"
		}
		result.TCP.Why = probeReason(result.TCP.Why)
		result.UDP.Why = probeReason(result.UDP.Why)
		return json.Marshal(result)
	}
	checks, e := nodeprobe.Batch(ctx, nodeprobe.BatchOptions{Binary: bin, Run: d.Run, Check: d.Check, Proxies: batch.Proxies, Target: batch.Target, PublicOnly: true})
	if e != nil {
		err = errors.New("probe_execution_failed")
		return nil, err
	}
	for name, check := range checks {
		check.Why = probeReason(check.Why)
		checks[name] = check
	}
	return json.Marshal(contracts.SubscriptionProbeResult{Checks: checks})
}

func (a *Agent) concurrencyProbeTask(ctx context.Context, task contracts.Task, report func(contracts.TaskProgress)) (json.RawMessage, error) {
	var req contracts.ConcurrencyProbeTask
	if err := contracts.DecodeStrict(task.Payload, &req, contracts.MaxTaskPayload); err != nil {
		return nil, err
	}
	if err := contracts.ValidateTaskPayload(task.Kind, task.Version, task.Payload); err != nil {
		return nil, err
	}
	plan, err := req.StagePlan()
	if err != nil {
		return nil, err
	}
	cfg := contracts.GateConfig{Kernels: req.Kernels, Drivers: req.Drivers}
	kernel := req.Client.Kernel()
	if req.Native != nil {
		kernel = "sing-box"
	}
	k, ok := cfg.Kernels[kernel]
	if !ok || len(cfg.Kernels) != 1 {
		return nil, errors.New("probe_kernel_missing")
	}
	if err := a.ensureKernels(ctx, cfg); err != nil {
		return nil, err
	}
	d, err := kernelconf.DriverFor(cfg, kernel)
	if err != nil || d == nil {
		return nil, errors.New("probe_driver_invalid")
	}
	finish := beginTaskStage(ctx, "concurrency.probe", "gate.concurrencyProbeTask")
	defer func() { finish(err) }()
	bin := filepath.Join(a.kernelsDir(), kernel+"-"+k.Version)

	mode := "step"
	if len(req.Levels) == 1 {
		mode = "fixed"
	}
	maxDur := time.Duration(req.MaxDurationSec) * time.Second
	if maxDur <= 0 {
		maxDur = time.Duration(contracts.DefaultConcurrencyDuration) * time.Second
	}
	opts := nodeprobe.ConcurrencyOptions{
		Binary:        bin,
		KernelVersion: k.Version,
		Run:           d.Run,
		Check:         d.Check,
		Client:        req.Client,
		Target:        req.Credentials.URL,
		Token:         strings.TrimPrefix(req.Credentials.Authorization, "Bearer "),
		Engine:        kernel,
		PublicOnly:    req.PublicOnly,
		Mode:          mode,
		Levels:        req.Levels,
		Rounds:        req.Rounds,
		PayloadBytes:  req.PayloadBytes,
		StopOnDegrade: req.StopOnDegrade,
		MaxDuration:   maxDur,
		Plan:          plan,
		OnStageDone: func(_ contracts.ConcurrencyStageResult, index, total int) {
			if report != nil {
				tot := int64(total)
				report(contracts.TaskProgress{Stage: "executing", Done: int64(index + 1), Total: &tot})
			}
		},
	}

	if req.Native != nil {
		if req.PublicOnly {
			ips, err := net.DefaultResolver.LookupIP(ctx, "ip", req.Native.Address)
			if err != nil || len(ips) == 0 {
				return nil, &contracts.TaskError{Code: "exit_probe_dns_failed", Origin: "gate.concurrencyProbeTask", Retryable: true}
			}
			for _, ip := range ips {
				if !publicIP(ip) {
					return nil, &contracts.TaskError{Code: "exit_probe_public_address_failed", Origin: "gate.concurrencyProbeTask"}
				}
			}
		}
		native := *req.Native
		native.ID, native.Tag = 1, "probe-exit"
		if !kernelconf.NativeOutbound(*d, native) {
			return nil, errors.New("probe_driver_invalid")
		}
		socks, err := freeLoopbackPort()
		if err != nil {
			return nil, err
		}
		stats, err := freeLoopbackPort(socks)
		if err != nil {
			return nil, err
		}
		user := "probe-user"
		pass, err := randomProbeSecret()
		if err != nil {
			return nil, err
		}
		cfg.Ports = contracts.PortPlan{SingboxStats: stats}
		cfg.Outbounds = []contracts.Outbound{native}
		cfg.Bridges = []contracts.OutboundBridge{{FromKernel: "xray", Kernel: "sing-box", OutboundTag: native.Tag, Port: socks, Username: user, Password: pass}}
		built, err := kernelconf.Build(cfg, kernelconf.Options{})
		if err != nil {
			return nil, err
		}
		opts.PrebuiltConfig = built.Singbox
		opts.PrebuiltSOCKS = socks
		opts.ProxyUser = user
		opts.ProxyPass = pass
	}

	result, runErr := nodeprobe.RunConcurrency(ctx, opts)
	if ctx.Err() != nil {
		err = ctx.Err()
		return nil, err
	}
	if runErr != nil && result.Status == "unknown" {
		if result.Why == "" {
			result.Why = "并发压测执行失败"
		}
		return nil, &contracts.TaskError{Code: "concurrency_probe_failed", Origin: "gate.concurrencyProbeTask", Retryable: false}
	}
	if err = result.Validate(); err != nil {
		return nil, err
	}
	return json.Marshal(result)
}

func probeReason(raw string) string {
	switch {
	case raw == "":
		return ""
	case strings.Contains(raw, "证书"), strings.Contains(raw, "certificate"), strings.Contains(raw, "x509"):
		return "probe_certificate_failed"
	case strings.Contains(raw, "认证"), strings.Contains(raw, "authentication"):
		return "probe_authentication_failed"
	case strings.Contains(raw, "refused"):
		return "probe_port_refused"
	case strings.Contains(raw, "timeout"), strings.Contains(raw, "deadline"), strings.Contains(raw, "超时"):
		return "probe_timeout"
	case strings.Contains(raw, "public_address_private"), strings.Contains(raw, "public_url_private"):
		return "probe_address_rejected"
	default:
		return "probe_connection_failed"
	}
}
