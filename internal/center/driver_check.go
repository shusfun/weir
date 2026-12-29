package center

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/shusfun/weir/internal/kernelconf"
	"github.com/shusfun/weir/internal/kernels"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/packages/contracts"
)

// checkDriver 检查一份驱动原文（name 为它的名称）：展开、样例配置、内核检查、VPS 实测。
func (s *Server) checkDriver(ctx context.Context, name, text string, live bool) (DriverCheck, error) {
	res := DriverCheck{Name: name, State: "failed", Samples: []DriverSample{}}
	cur, err := s.drivers(ctx)
	if err != nil {
		return res, err
	}
	before, _ := cur.Saved[name]
	old := before.Text
	if old == "" {
		old = kernels.Builtin()[name]
	}
	res.Diff = diffLines(old, text)
	draft := kernels.Drivers{Saved: map[string]kernels.Saved{}}
	for k, v := range cur.Saved {
		draft.Saved[k] = v
	}
	draft.Saved[name] = kernels.Saved{Name: name, Text: text}
	drv, full, err := draft.Resolve(name)
	if err != nil {
		res.Error = err.Error()
		return res, nil
	}
	res.Kernel = drv.Kernel
	// 继承了它的驱动也要能展开。
	for _, e := range draft.List() {
		if e.Error != "" {
			res.Error = "保存后 " + e.Name + " 无法展开：" + e.Error
			return res, nil
		}
	}
	dir, err := os.MkdirTemp(s.dataDir(), "driver-check-")
	if err != nil {
		res.Error = err.Error()
		return res, nil
	}
	defer os.RemoveAll(dir)
	certPEM, keyPEM, err := selfSigned("check.weir.local")
	if err == nil {
		err = os.WriteFile(filepath.Join(dir, "1.crt"), []byte(certPEM), 0o600)
	}
	if err == nil {
		err = os.WriteFile(filepath.Join(dir, "1.key"), []byte(keyPEM), 0o600)
	}
	if err != nil {
		res.Error = err.Error()
		return res, nil
	}
	bin, version := s.checkBinary(drv)
	res.Version = version
	failed, unknown := false, bin == ""
	for _, p := range drv.SortedPresets() {
		sample := DriverSample{Preset: p.ID, State: "passed"}
		body, err := samplePreset(drv, full, Preset{Preset: p, Kernel: drv.Kernel}, dir)
		switch {
		case err != nil:
			sample.State, sample.Log = "failed", err.Error()
		case bin == "":
			sample.State = "unknown"
		default:
			if out, err := runCheck(ctx, bin, drv, body, dir, p.ID); err != nil {
				sample.State, sample.Log = "failed", out
			}
		}
		failed = failed || sample.State == "failed"
		res.Samples = append(res.Samples, sample)
	}
	if len(drv.Presets) == 0 {
		if drv.Kernel != "mihomo" {
			res.Error = "驱动没有任何方案，无法生成样例配置检查"
			return res, nil
		}
		sample := DriverSample{Preset: "client", State: "unknown"}
		if bin != "" {
			sample.State = "passed"
			if output, e := runCheck(ctx, bin, drv, mihomoCheckConfig, dir, "client"); e != nil {
				sample.State, sample.Log, failed = "failed", safeCheckOutput(output), true
			}
		}
		res.Samples = append(res.Samples, sample)
	}
	switch {
	case failed:
		res.Error = "样例配置检查未通过"
		return res, nil
	case unknown:
		res.State = "unknown"
		if runtime.GOOS != "linux" {
			res.Error = "中心不是 Linux，只做了生成检查"
		} else {
			res.Error = "中心没有 " + drv.Kernel + " 在这个驱动版本区间里的程序，只做了生成检查；先在内核页下载一个版本"
		}
	default:
		res.State = "passed"
	}
	if live {
		res.Live = s.liveCheck(ctx, drv, full)
		if res.Live.State == "failed" {
			res.State, res.Error = "failed", "VPS 实测未通过"
		}
	}
	return res, nil
}

// checkBinary 选中心本机架构、在驱动区间里的最新已下载版本（没有或不是 Linux 时为空）。
func (s *Server) checkBinary(d kernelconf.Driver) (string, string) {
	if runtime.GOOS != "linux" {
		return "", ""
	}
	for _, v := range s.kernelCache().Versions(d.Kernel, runtime.GOARCH) {
		if d.Covers(v) {
			if path, _, err := s.kernelCache().Verify(d.Kernel, v, runtime.GOARCH); err == nil {
				return path, v
			}
		}
	}
	return "", ""
}

// samplePreset 按方案生成一个样例节点与两个凭据，用驱动生成配置。
func samplePreset(drv kernelconf.Driver, full string, p Preset, certDir string) ([]byte, error) {
	settings, err := presetSettings(p)
	if err != nil {
		return nil, err
	}
	in := contracts.Inbound{ID: 1, Tag: "sample", Kernel: drv.Kernel, Protocol: p.Protocol, Port: 20001, Network: p.Network, Security: p.Security, Settings: settings}
	if p.Cert != "none" {
		in.CertID = 1
	}
	var creds []contracts.Credential
	for i := int64(1); i <= 2; i++ {
		id, pw := newSecret(p.Protocol)
		creds = append(creds, contracts.Credential{ID: i, InboundID: 1, StatsKey: fmt.Sprintf("s%d", i), UserKey: fmt.Sprintf("u%d", i), UUID: id, Password: pw})
	}
	cfg := contracts.GateConfig{Ports: contracts.PortPlan{XrayStats: 20002, SingboxStats: 20003}, Inbounds: []contracts.Inbound{in}, Credentials: creds,
		Drivers: map[string]string{drv.Kernel: full}}
	out, err := kernelconf.Build(cfg, kernelconf.Options{CertDir: certDir})
	if err != nil {
		return nil, err
	}
	if drv.Kernel == "xray" {
		return out.Xray, nil
	}
	return out.Singbox, nil
}

func runCheck(ctx context.Context, bin string, drv kernelconf.Driver, body []byte, dir, id string) (string, error) {
	path := filepath.Join(dir, id+".json")
	if err := os.WriteFile(path, body, 0o600); err != nil {
		return err.Error(), err
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	args := kernelconf.Args(drv.Check, path)
	if drv.Kernel == "mihomo" {
		args = append(args, "-d", dir)
	}
	out, err := exec.CommandContext(cctx, bin, args...).CombinedOutput()
	text := strings.TrimSpace(string(out))
	if len(text) > 1200 {
		text = text[len(text)-1200:]
	}
	if err != nil && text == "" {
		text = err.Error() // 内核根本没能运行（如程序损坏、架构不对）时没有输出，交回启动错误本身
	}
	return text, err
}

// liveCheck 在一台运行着这个驱动区间里内核版本、有启用节点的 VPS 上，用草稿驱动实测一个节点。
func (s *Server) liveCheck(ctx context.Context, drv kernelconf.Driver, full string) *DriverLiveCheck {
	gates, err := s.Store.Ent.Gate.Query().All(ctx)
	if err != nil {
		return &DriverLiveCheck{State: "skipped", Error: err.Error()}
	}
	for _, g := range gates {
		if !gateOnline(g) || !drv.Covers(g.KernelsRunning[drv.Kernel]) {
			continue
		}
		nodes, err := s.Store.Ent.Node.Query().Where(node.GateIDEQ(g.ID)).All(ctx)
		if err != nil {
			continue
		}
		for _, n := range nodes {
			if !n.Enabled || n.Kernel != drv.Kernel {
				continue
			}
			res, err := s.testNodeWith(ctx, n, n.Settings, map[string]string{drv.Kernel: full})
			if err != nil {
				msg := err.Error()
				if log, ok := res["log"]; ok {
					msg += "：" + fmt.Sprint(log)
				}
				return &DriverLiveCheck{State: "failed", Gate: g.Name, Node: n.Name, Error: msg}
			}
			return &DriverLiveCheck{State: "passed", Gate: g.Name, Node: n.Name}
		}
	}
	return &DriverLiveCheck{State: "skipped", Error: "没有在线的 VPS 运行着这个驱动覆盖的内核版本并有启用的节点，未做 VPS 实测"}
}
