package gate

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/shusfun/weir/packages/contracts"

	"github.com/shusfun/weir/internal/browsertest"
	"github.com/shusfun/weir/internal/hoststats"
	"github.com/shusfun/weir/internal/kernelconf"
	"github.com/shusfun/weir/internal/lockfile"
	"github.com/shusfun/weir/internal/releasefiles"
)

// Dependencies start before their consumers; reverse this order when stopping.
var helperKernels = []string{"mihomo", "sing-box", "xray"}
var installableKernels = []string{"xray", "sing-box", "mihomo"}
var safeVer = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z._+-]{0,63}$`)

// ApplyRequest 是 Agent 交给辅助程序的一次整体应用：每个内核的版本与配置（nil 表示停止该内核）。
type ApplyRequest struct {
	Kernels     map[string]string `json:"kernels"`
	Configs     map[string][]byte `json:"configs"`
	StatsPorts  map[string]int    `json:"stats_ports"`
	HealthPorts map[string][]int  `json:"health_ports,omitempty"`
	Ports       []int             `json:"ports"` // 本次配置需要监听的全部端口，用于冲突检查
	// Args 是各内核的运行与自检参数（来自驱动；辅助程序再校验一遍）。
	Args map[string]kernelconf.KernelArgs `json:"args,omitempty"`
	// HotUsers 表示该内核的驱动声明了用户热更新。ForceRestart 表示撤权后还要重启一次。
	HotUsers     map[string]bool            `json:"hot_users,omitempty"`
	ForceRestart map[string]bool            `json:"force_restart,omitempty"`
	TraceID      string                     `json:"trace_id,omitempty"`
	Firewall     *contracts.FirewallPlan    `json:"firewall,omitempty"`
	BrowserTest  *contracts.BrowserTestPlan `json:"browser_test,omitempty"`
	EdgeFront    *contracts.EdgeFrontConfig `json:"edge_front,omitempty"`
	// ExitShapers 非空时由降权子进程在回环端口上做建连准入；与内核同批应用、同批回滚。
	ExitShapers []contracts.ExitShaperSpec `json:"exit_shapers,omitempty"`
}

type ApplyResult struct {
	OK           bool                    `json:"ok"`
	Error        string                  `json:"error,omitempty"`
	ConflictPort int                     `json:"conflict_port,omitempty"`
	Mode         string                  `json:"mode,omitempty"`
	Reason       string                  `json:"reason,omitempty"`
	PID          map[string]int          `json:"pid,omitempty"`
	Disconnects  map[string]*int         `json:"disconnects,omitempty"`
	Events       []contracts.KernelEvent `json:"events,omitempty"`
}

type HelperStatus struct {
	Instances   map[string]string                 `json:"instances,omitempty"`
	Host        *contracts.HostSample             `json:"host,omitempty"`
	Installed   map[string][]string               `json:"installed"`
	Active      map[string]string                 `json:"active"`
	Running     map[string]int                    `json:"running"`
	Listening   []contracts.ListeningPort         `json:"listening"`
	Certs       map[string]string                 `json:"certs"` // 证书 ID → 已安装文件摘要
	Firewall    *contracts.FirewallStatus         `json:"firewall,omitempty"`
	Events      []contracts.KernelEvent           `json:"events,omitempty"`
	BrowserTest *contracts.BrowserTestObservation `json:"browser_test,omitempty"`
}

// Helper 是以 root 运行的辅助程序。只提供白名单接口，不执行任意命令或任意路径。
type Helper struct {
	probe               *browsertest.Server
	probePlan           *contracts.BrowserTestPlan
	probeCertificate    string
	edgeFront           *edgeFrontService
	edgeFrontCfg        *contracts.EdgeFrontConfig
	edgeFrontListenHost string
	shaper              shaperRunner
	shaperSpecs         []contracts.ExitShaperSpec
	shaperFactory       func() shaperRunner
	laya                layaHelperState
	resourceMu          sync.RWMutex
	resourceHost        *contracts.HostSample
	P                   Paths
	ProcRoot            string
	Sup                 *Supervisor
	mu                  sync.Mutex
	releaseRestart      func()
	// 1Panel 连接测试与证书刷新的缓存（见 panel.go）。
	panelMu         sync.Mutex
	panelChecked    time.Time
	panelRefreshed  time.Time
	panelVersion    string
	panelError      string
	panelRenewError string
	// 自己的 HTTP-01 应答。续签时先关掉上一轮，不能把本进程占着的 80 当成其他程序。
	acmeMu  sync.Mutex
	acmeSrv *http.Server
	// 本机防火墙状态的缓存（见 firewall.go）。
	fwMu              sync.Mutex
	fw                *contracts.FirewallStatus
	fwAt              time.Time
	firewallExec      firewallRunner
	listeningFn       func(string) ([]contracts.ListeningPort, map[int][]int)
	sysctlMu          sync.Mutex
	sysctlRoot        string
	sysctlDropIn      string
	resolvConfPath    string
	resolvedDropInDir string
	resolvectlPaths   []string
	dnsCompareFn      func(context.Context) (string, bool)
	modprobeFn        func(context.Context, string) error
	// 内核启停事件。读不到 PID 或断连数时字段省略，页面显示未知。
	eventsMu sync.Mutex
	events   []contracts.KernelEvent
}

func NewHelper(p Paths) *Helper {
	h := &Helper{P: p, ProcRoot: "/proc", Sup: NewSupervisor(p)}
	h.Sup.onLife = func(name, kind string, pid *int) {
		h.noteKernel(name, kind, "", kind, pid, nil)
	}
	return h
}

func (h *Helper) listPorts() ([]contracts.ListeningPort, map[int][]int) {
	if h.listeningFn != nil {
		return h.listeningFn(h.ProcRoot)
	}
	return listening(h.ProcRoot)
}

func (h *Helper) pointer(name string) string {
	b, _ := os.ReadFile(filepath.Join(h.P.KernelsDir, name+".version"))
	return strings.TrimSpace(string(b))
}

func (h *Helper) setPointer(name, version string) error {
	path := filepath.Join(h.P.KernelsDir, name+".version")
	if version == "" {
		return os.Remove(path)
	}
	return os.WriteFile(path, []byte(version), 0644)
}

// Boot 在辅助程序启动时按磁盘上已生效的配置拉起内核（Agent 未连上中心也能继续服务）。
func (h *Helper) Boot() {
	if h.disabled() || h.isScout() {
		return
	}
	if err := h.bootFirewall(); err != nil {
		log.Printf("firewall boot failed, managed kernels remain stopped: %v", err)
		return
	}
	for _, name := range helperKernels {
		if _, err := os.Stat(h.Sup.config(name)); err == nil && h.pointer(name) != "" {
			if err := h.Sup.Start(name); err != nil {
				log.Printf("kernel boot failed: %s", name)
				h.stopManagedKernels()
				return
			}
			if ports := h.savedAuxiliaryHealth(name); len(ports) > 0 && !h.healthyPorts(name, ports) {
				log.Printf("auxiliary kernel boot health failed: %s", name)
				h.stopManagedKernels()
				return
			}
		}
	}
	if err := h.bootEdgeFront(); err != nil {
		log.Printf("edgefront boot failed, managed kernels remain stopped: %v", err)
		h.stopManagedKernels()
		return
	}
	if err := h.bootShaper(); err != nil {
		log.Printf("exit shaper boot failed, managed kernels remain stopped: %v", err)
		h.closeEdgeFront()
		h.stopManagedKernels()
		return
	}
}

func (h *Helper) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /kernel", h.installKernel)
	mux.HandleFunc("POST /apply", h.apply)
	mux.HandleFunc("POST /disable", func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		h.closeEdgeFront()
		h.closeShaper()
		h.mu.Unlock()
		h.disable(w, r)
	})
	mux.HandleFunc("POST /edgefront/obs/drain", h.edgeFrontDrainObs)
	mux.HandleFunc("POST /edgefront/netbucket/reload", h.edgeFrontReloadNetbucket)
	mux.HandleFunc("POST /edgefront/geoip/reload", h.edgeFrontReloadGeoIP)
	mux.HandleFunc("GET /edgefront/client-geo/live", h.edgeFrontLiveClientGeo)
	mux.HandleFunc("POST /edgefront/client-geo/drain", h.edgeFrontDrainClientGeo)
	mux.HandleFunc("GET /status", h.status)
	mux.HandleFunc("POST /restart", h.restart)
	mux.HandleFunc("POST /cert", h.cert)
	mux.HandleFunc("POST /center", h.setCenter)
	mux.HandleFunc("GET /diagnostics", h.diagnostics)
	mux.HandleFunc("POST /release", h.release)
	mux.HandleFunc("POST /uninstall", h.uninstall)
	mux.HandleFunc("POST /laya", h.layaOperation)
	mux.HandleFunc("POST /laya/prepare", h.prepareLayaHost)
	mux.HandleFunc("GET /laya/prepare", h.layaPreparationStatus)
	mux.HandleFunc("POST /panel", h.setPanel)
	mux.HandleFunc("POST /panel/discover", func(w http.ResponseWriter, r *http.Request) {
		if err := os.Remove(h.panelPath() + ".disabled"); err != nil && !os.IsNotExist(err) {
			writeJSON(w, 500, ApplyResult{Error: err.Error()})
			return
		}
		if err := h.discoverPanel(r.Context()); err != nil {
			writeJSON(w, 422, ApplyResult{Error: err.Error()})
			return
		}
		h.panelMu.Lock()
		h.panelChecked = time.Time{}
		h.panelMu.Unlock()
		writeJSON(w, 200, h.panelStatus(r.Context()))
	})
	mux.HandleFunc("DELETE /panel", h.removePanel)
	mux.HandleFunc("POST /panel/cert", h.panelCert)
	mux.HandleFunc("POST /panel/report", h.panelCertsReport)
	mux.HandleFunc("POST /acme/http01", h.acmeHTTP01)
	mux.HandleFunc("POST /host/repair", h.hostRepair)
	mux.HandleFunc("POST /host/optimize", h.hostOptimize)
	mux.HandleFunc("GET /host/health", h.hostHealth)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := releasefiles.WithTrace(r.Context(), r.Header.Get("traceparent"))
		w.Header().Set("traceparent", releasefiles.Traceparent(ctx))
		started := time.Now()
		writer := &helperResponse{ResponseWriter: w, status: http.StatusOK}
		request := r.WithContext(ctx)
		mux.ServeHTTP(writer, request)
		// Route patterns exclude query parameters, paths and daemon output.
		log.Printf("helper operation trace=%s method=%s route=%s status=%d ms=%d", releasefiles.Trace(ctx), r.Method, request.Pattern, writer.status, time.Since(started).Milliseconds())
	})
}

type helperResponse struct {
	http.ResponseWriter
	status  int
	written bool
}

func (w *helperResponse) WriteHeader(status int) {
	if !w.written {
		w.status, w.written = status, true
		w.ResponseWriter.WriteHeader(status)
	}
}

func (w *helperResponse) Write(body []byte) (int, error) {
	if !w.written {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(body)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func known(name string) bool { return name == "xray" || name == "sing-box" || name == "mihomo" }

func installable(name string) bool {
	for _, kernel := range installableKernels {
		if name == kernel {
			return true
		}
	}
	return false
}

func sumOf(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

// setCenter 只改设备配置里的中心地址，设备 ID 与私钥不变；新地址必须是 HTTPS。
func (h *Helper) hostRepair(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Key   string `json:"key"`
		Value string `json:"value"`
	}
	if json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req) != nil {
		writeJSON(w, 400, ApplyResult{Error: "invalid repair"})
		return
	}
	prev, err := h.repairHost(r.Context(), req.Key, req.Value)
	if err != nil {
		writeJSON(w, 422, ApplyResult{Error: err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "previous": prev})
}

func (h *Helper) hostOptimize(w http.ResponseWriter, r *http.Request) {
	var req contracts.HostOptimizeTask
	if json.NewDecoder(io.LimitReader(r.Body, 16384)).Decode(&req) != nil {
		writeJSON(w, 400, ApplyResult{Error: "invalid optimize request"})
		return
	}
	writeJSON(w, 200, h.optimizeHost(r.Context(), req))
}

func (h *Helper) hostHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{"health": readHostHealth()})
}

func (h *Helper) setCenter(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Center string `json:"center"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil || !strings.HasPrefix(req.Center, "https://") || validCenter(req.Center) != nil {
		writeJSON(w, 400, ApplyResult{Error: "invalid center"})
		return
	}
	cfg, err := loadStoredConfig(h.P.Config)
	if err == nil {
		cfg.Center = strings.TrimRight(req.Center, "/")
		err = saveStoredConfig(h.P.Config, cfg, h.P.RunAs)
	}
	if err != nil {
		writeJSON(w, 500, ApplyResult{Error: err.Error()})
		return
	}
	writeJSON(w, 200, ApplyResult{OK: true})
}

func streamBodyToTempFile(dir, pattern string, body io.Reader, maxBytes int64, wantSHA string, mode os.FileMode) (string, error) {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return "", err
	}
	tmpPath := f.Name()
	keep := false
	defer func() {
		if !keep {
			_ = os.Remove(tmpPath)
		}
	}()
	h := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(f, h), io.LimitReader(body, maxBytes+1))
	chmodErr := f.Chmod(mode)
	closeErr := f.Close()
	if copyErr != nil || n > maxBytes {
		return "", errors.New("checksum mismatch")
	}
	if hex.EncodeToString(h.Sum(nil)) != strings.ToLower(wantSHA) {
		return "", errors.New("checksum mismatch")
	}
	if err := errors.Join(chmodErr, closeErr); err != nil {
		return "", err
	}
	keep = true
	return tmpPath, nil
}

func (h *Helper) installKernel(w http.ResponseWriter, r *http.Request) {
	name, version, want := r.Header.Get("X-Kernel"), r.Header.Get("X-Version"), r.Header.Get("X-SHA256")
	if !installable(name) || !safeVer.MatchString(version) || len(want) != 64 {
		writeJSON(w, 400, ApplyResult{Error: "invalid kernel reference"})
		return
	}
	tmpPath, err := streamBodyToTempFile(h.P.KernelsDir, name+"-"+version+".*.new", r.Body, 256<<20, want, 0755)
	if err != nil {
		if err.Error() == "checksum mismatch" {
			writeJSON(w, 422, ApplyResult{Error: "kernel checksum mismatch"})
		} else {
			writeJSON(w, 500, ApplyResult{Error: err.Error()})
		}
		return
	}
	dst := filepath.Join(h.P.KernelsDir, name+"-"+version)
	if err = os.Rename(tmpPath, dst); err != nil {
		_ = os.Remove(tmpPath)
		writeJSON(w, 500, ApplyResult{Error: err.Error()})
		return
	}
	writeJSON(w, 200, ApplyResult{OK: true})
}

func (h *Helper) installed() map[string][]string {
	out := map[string][]string{}
	entries, _ := os.ReadDir(h.P.KernelsDir)
	for _, e := range entries {
		for _, name := range installableKernels {
			if v := strings.TrimPrefix(e.Name(), name+"-"); v != e.Name() && !strings.HasSuffix(v, ".new") && safeVer.MatchString(v) {
				out[name] = append(out[name], v)
			}
		}
	}
	return out
}

func (h *Helper) status(w http.ResponseWriter, _ *http.Request) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.resourceMu.RLock()
	host := h.resourceHost
	h.resourceMu.RUnlock()
	ports, _ := h.listPorts()
	heldEF := h.edgeFrontHeldPorts()
	for i := range ports {
		if ports[i].Proto == "tcp" && heldEF[ports[i].Port] {
			ports[i].Owner = &contracts.PortOwner{
				Kind:  "edgefront",
				ID:    strconv.Itoa(ports[i].Port),
				Label: "EdgeFront",
			}
		}
	}
	active := map[string]string{}
	for _, name := range helperKernels {
		if v := h.pointer(name); v != "" {
			active[name] = v
		}
	}
	writeJSON(w, 200, HelperStatus{BrowserTest: h.browserTestObservation(), Host: host, Installed: h.installed(), Active: active, Running: h.Sup.Running(), Instances: h.Sup.Instances(), Listening: ports, Certs: h.certs(), Firewall: h.firewall(), Events: h.peekKernelEvents()})
}

// certs 返回已安装证书的摘要，Agent 据此决定是否需要重新下载。
func (h *Helper) certs() map[string]string {
	out := map[string]string{}
	entries, _ := os.ReadDir(h.P.CertsDir)
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".crt")
		if !ok {
			continue
		}
		cert, err1 := os.ReadFile(filepath.Join(h.P.CertsDir, e.Name()))
		key, err2 := os.ReadFile(filepath.Join(h.P.CertsDir, id+".key"))
		if err1 == nil && err2 == nil {
			out[id] = contracts.CertSum(string(cert), string(key))
		}
	}
	return out
}

// healthy 等待内核进程存活且统计端口可连接（最多 8 秒）。
func (h *Helper) healthy(name string, port int) bool {
	return h.healthyPorts(name, []int{port})
}

func (h *Helper) healthyPorts(name string, ports []int) bool {
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if _, ok := h.Sup.Running()[name]; ok && len(ports) > 0 {
			ready := true
			for _, port := range ports {
				if port <= 0 {
					ready = false
					break
				}
				c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 300*time.Millisecond)
				if err != nil {
					ready = false
					break
				}
				c.Close()
			}
			if ready {
				return true
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	return false
}

func (h *Helper) requestHealthy(name string, req ApplyRequest) bool {
	ports := req.HealthPorts[name]
	if len(ports) == 0 {
		ports = []int{req.StatsPorts[name]}
	}
	return h.healthyPorts(name, ports)
}

func (h *Helper) stopManagedKernels() {
	for i := len(helperKernels) - 1; i >= 0; i-- {
		h.Sup.Stop(helperKernels[i])
	}
}

func (h *Helper) savedAuxiliaryHealth(name string) []int {
	body, _ := os.ReadFile(h.Sup.config(name))
	var doc map[string]any
	if json.Unmarshal(body, &doc) != nil {
		return nil
	}
	var ports []int
	key, portKey := "inbounds", "listen_port"
	if name == "mihomo" {
		key, portKey = "listeners", "port"
	}
	items, _ := doc[key].([]any)
	for _, raw := range items {
		in, _ := raw.(map[string]any)
		tag, _ := in["tag"].(string)
		if name != "mihomo" && !strings.HasPrefix(tag, "weir-bridge-") {
			continue
		}
		if p, ok := in[portKey].(float64); ok && p > 0 {
			ports = append(ports, int(p))
		}
	}
	return ports
}

func (h *Helper) apply(w http.ResponseWriter, r *http.Request) {
	var req ApplyRequest
	if json.NewDecoder(io.LimitReader(r.Body, 32<<20)).Decode(&req) != nil {
		writeJSON(w, 400, ApplyResult{Error: "invalid apply request"})
		return
	}
	res := h.Apply(r.Context(), req)
	code := 200
	if !res.OK {
		code = 422
	}
	writeJSON(w, code, res)
}

// Apply 先自检整批配置，再应用端口与内核；任一成员失败时恢复整批配置与版本。
func (h *Helper) Apply(ctx context.Context, req ApplyRequest) (result ApplyResult) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.disabled() {
		return ApplyResult{Error: errGateRevoked.Error()}
	}
	if h.isScout() {
		return ApplyResult{Error: "scout role cannot apply proxy configuration"}
	}
	if err := h.validateEdgeFrontApply(req); err != nil {
		return ApplyResult{Error: err.Error()}
	}
	_, pids := h.listPorts()
	ours := map[int]bool{}
	for _, pid := range h.Sup.Running() {
		ours[pid] = true
	}
	if pid := h.shaperPID(); pid > 0 {
		ours[pid] = true
	}
	if err := contracts.ValidateExitShapers(req.ExitShapers); err != nil {
		return ApplyResult{Error: err.Error()}
	}
	checkPorts := append([]int(nil), req.Ports...)
	for _, p := range contracts.ExitShaperPorts(req.ExitShapers) {
		if !slices.Contains(checkPorts, p) {
			checkPorts = append(checkPorts, p)
		}
	}
	if req.EdgeFront != nil {
		seen := map[int]bool{}
		for _, p := range checkPorts {
			seen[p] = true
		}
		for _, l := range req.EdgeFront.Listeners {
			if !seen[l.Port] {
				checkPorts = append(checkPorts, l.Port)
				seen[l.Port] = true
			}
			for _, r := range l.Routes {
				if !seen[r.BackendPort] {
					checkPorts = append(checkPorts, r.BackendPort)
					seen[r.BackendPort] = true
				}
			}
		}
	}
	exemptEdgeFrontPorts := h.exemptEdgeFrontPorts(req.EdgeFront)
	if port := conflicts(checkPorts, pids, ours, exemptEdgeFrontPorts); port != 0 {
		return ApplyResult{Error: fmt.Sprintf("端口 %d 已被其他程序占用", port), ConflictPort: port}
	}
	if err := os.MkdirAll(h.P.CoresDir, 0750); err != nil {
		return ApplyResult{Error: err.Error()}
	}
	// Validate every member before opening ports or changing a running member.
	for _, name := range helperKernels {
		body := req.Configs[name]
		if body == nil {
			continue
		}
		if !safeVer.MatchString(req.Kernels[name]) {
			return ApplyResult{Error: name + " version missing"}
		}
		if current, err := os.ReadFile(h.Sup.config(name)); err == nil && bytes.Equal(current, body) && h.pointer(name) == req.Kernels[name] && h.Sup.Running()[name] > 0 {
			continue
		}
		cand := strings.TrimSuffix(h.Sup.config(name), ".json") + ".preflight.json"
		if err := os.WriteFile(cand, body, 0640); err != nil {
			return ApplyResult{Error: err.Error()}
		}
		h.shareWithAgent(cand)
		err := h.Sup.Test(ctx, name, req.Kernels[name], cand, req.Args[name])
		_ = os.Remove(cand)
		if err != nil {
			return ApplyResult{Error: err.Error()}
		}
	}
	before, err := h.snapshotKernels()
	if err != nil {
		return ApplyResult{Error: err.Error()}
	}
	undoFirewall, err := h.prepareFirewall(ctx, req.Firewall)
	if err != nil {
		return ApplyResult{Error: err.Error()}
	}
	touched := map[string]bool{}
	previousProbe := h.probePlan
	probeTouched := false
	previousEdgeFront := cloneEdgeFrontConfig(h.edgeFrontCfg)
	edgeFrontTouched := false
	previousShaper := slices.Clone(h.shaperSpecs)
	shaperTouched := false
	defer func() {
		if result.OK {
			return
		}
		var probeErr error
		if probeTouched {
			probeErr = h.applyBrowserTest(previousProbe)
		}
		var efErr error
		if edgeFrontTouched {
			efErr = errors.Join(h.applyEdgeFront(previousEdgeFront), h.persistEdgeFront(previousEdgeFront))
		}
		var shaperErr error
		if shaperTouched {
			shaperErr = h.applyShaper(previousShaper)
		}
		kernelErr := h.restoreKernels(before, touched)
		firewallErr := undoFirewall()
		if rollbackErr := errors.Join(kernelErr, firewallErr, probeErr, efErr, shaperErr); rollbackErr != nil {
			result.Error += "；整体回滚未完成：" + rollbackErr.Error()
		} else if len(touched) > 0 || edgeFrontTouched || probeTouched || shaperTouched {
			result.Error += "；已恢复本批配置与防火墙规则"
		}
		result.PID = h.Sup.Running()
	}()
	// 准入器先于内核就位：内核一启动就可能拨改写后的回环端口。
	shaperTouched = true
	if err := h.applyShaper(req.ExitShapers); err != nil {
		res := ApplyResult{Error: err.Error()}
		var bindErr *shaperBindError
		if errors.As(err, &bindErr) {
			res.ConflictPort = bindErr.port
		}
		return res
	}
	res := ApplyResult{OK: true, Mode: contracts.ApplyUnchanged, PID: h.Sup.Running(), Disconnects: map[string]*int{}}
	for _, name := range helperKernels {
		cur := h.Sup.config(name)
		body, want := req.Configs[name], req.Kernels[name]
		if body == nil {
			if _, err := os.Stat(cur); err == nil {
				touched[name] = true
				h.Sup.Stop(name)
				if err := os.Rename(cur, cur+".prev"); err != nil {
					return ApplyResult{Error: err.Error()}
				}
			}
			continue
		}
		if !safeVer.MatchString(want) {
			return ApplyResult{Error: name + " version missing"}
		}
		old := h.pointer(name)
		existing, readErr := os.ReadFile(cur)
		_, running := h.Sup.Running()[name]
		if readErr == nil && old == want && bytes.Equal(existing, body) && running {
			if !h.requestHealthy(name, req) {
				return ApplyResult{Error: name + " 健康检查未通过"}
			}
			res.Mode = firstMode(res.Mode, contracts.ApplyUnchanged)
			continue
		}
		touched[name] = true
		if readErr == nil && old == want && running && req.HotUsers[name] && name == "xray" {
			added, removed, only := userDelta(existing, body)
			if only && (len(added) > 0 || len(removed) > 0) {
				if err := h.applyUserDelta(ctx, name, req.StatsPorts[name], added, removed); err != nil {
					res.Reason = name + " 热更新失败，改为重启：" + err.Error()
				} else if err = writeAtomic(cur, body); err != nil {
					return ApplyResult{Error: err.Error()}
				} else {
					pid := runningPID(h.Sup, name)
					h.noteKernel(name, "hot_users", req.TraceID, "hot_users", pid, nil)
					res.Mode = contracts.ApplyHotUsers
					res.PID = h.Sup.Running()
					res.Disconnects[name] = nil
					if req.ForceRestart[name] {
						oldPID := runningPID(h.Sup, name)
						h.noteKernel(name, "stop", req.TraceID, "force_disconnect", oldPID, nil)
						if err = h.Sup.Start(name); err != nil || !h.requestHealthy(name, req) {
							return ApplyResult{Error: name + " 撤权后重启失败：" + errString(err), Mode: contracts.ApplyRestart, Reason: "force_disconnect", Events: h.peekKernelEvents()}
						}
						h.noteKernel(name, "start", req.TraceID, "force_disconnect", runningPID(h.Sup, name), nil)
						res.Mode = contracts.ApplyRestart
						res.Reason = "force_disconnect"
						res.PID = h.Sup.Running()
					}
					continue
				}
			}
		}
		// 内核按扩展名识别配置格式，候选文件必须仍以 .json 结尾。
		cand := strings.TrimSuffix(cur, ".json") + ".candidate.json"
		if err := os.WriteFile(cand, body, 0640); err != nil {
			return ApplyResult{Error: err.Error()}
		}
		h.shareWithAgent(cand)
		_, hadPrev := os.Stat(cur)
		if hadPrev == nil {
			if err := os.Rename(cur, cur+".prev"); err != nil {
				_ = os.Remove(cand)
				return ApplyResult{Error: err.Error()}
			}
		}
		if err := os.Rename(cand, cur); err != nil {
			return ApplyResult{Error: err.Error()}
		}
		if err := h.setPointer(name, want); err != nil {
			return ApplyResult{Error: err.Error()}
		}
		if a := req.Args[name]; len(a.Run) > 0 {
			if err := h.Sup.SetArgs(name, a); err != nil {
				return ApplyResult{Error: err.Error()}
			}
		}
		oldPID := runningPID(h.Sup, name)
		if oldPID != nil {
			h.noteKernel(name, "stop", req.TraceID, "restart", oldPID, nil)
		}
		res.Mode = contracts.ApplyRestart
		if res.Reason == "" {
			res.Reason = "config_changed"
		}
		res.Disconnects[name] = nil
		if err := h.Sup.Start(name); err != nil || !h.requestHealthy(name, req) {
			// 先取日志再停：Stop 会丢掉这个进程的输出，失败原因要写进错误里。
			logs := h.Sup.Logs(name)
			msg := name + " 启动后健康检查未通过"
			if len(logs) > 0 {
				msg += "：" + logs[len(logs)-1]
			} else if p := req.StatsPorts[name]; p > 0 {
				msg += fmt.Sprintf("（统计端口 127.0.0.1:%d 在 8 秒内没有应答，内核没有输出）", p)
			}
			// 端口被出站连接的本地端口占着时，应用前的检查（只看监听）发现不了，内核绑定时才失败：
			// 同样按端口冲突交给中心换一个，不在原端口上一直重试。
			return ApplyResult{Error: msg, ConflictPort: boundPort(logs, req.Ports), Events: h.peekKernelEvents()}
		}
		h.noteKernel(name, "start", req.TraceID, "restart", runningPID(h.Sup, name), nil)
	}
	edgeFrontTouched = true
	if err := h.applyEdgeFront(req.EdgeFront); err != nil {
		res := ApplyResult{Error: "EdgeFront 应用失败：" + err.Error()}
		var bindErr *edgeFrontBindError
		if errors.As(err, &bindErr) {
			res.ConflictPort = bindErr.port
		}
		return res
	}
	probeTouched = true
	if err := h.applyBrowserTest(req.BrowserTest); err != nil {
		return ApplyResult{Error: "浏览器测试服务应用失败：" + err.Error()}
	}
	if err := h.persistEdgeFront(req.EdgeFront); err != nil {
		return ApplyResult{Error: "EdgeFront 状态保存失败：" + err.Error()}
	}
	if err := h.persistFirewall(req.Firewall); err != nil {
		return ApplyResult{Error: "防火墙状态保存失败：" + err.Error()}
	}
	res.PID = h.Sup.Running()
	res.Events = h.takeKernelEvents()
	return res
}

func runningPID(sup *Supervisor, name string) *int {
	if sup == nil {
		return nil
	}
	pid, ok := sup.Running()[name]
	if !ok || pid <= 0 {
		return nil
	}
	return &pid
}

// shareWithAgent 把文件属组设为内核运行账号，使降权后的内核能读取配置与证书。
func (h *Helper) shareWithAgent(path string) {
	if os.Geteuid() != 0 || h.P.RunAs == "" {
		return
	}
	if g, err := user.LookupGroup(h.P.RunAs); err == nil {
		gid, _ := strconv.Atoi(g.Gid)
		_ = os.Chown(path, 0, gid)
	}
}

func (h *Helper) restart(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.disabled() {
		writeJSON(w, 403, ApplyResult{Error: errGateRevoked.Error()})
		return
	}
	name := r.URL.Query().Get("name")
	if !known(name) {
		writeJSON(w, 400, ApplyResult{Error: "unknown kernel"})
		return
	}
	if err := h.Sup.Start(name); err != nil {
		writeJSON(w, 422, ApplyResult{Error: err.Error()})
		return
	}
	writeJSON(w, 200, ApplyResult{OK: true})
}

func (h *Helper) cert(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.URL.Query().Get("id"))
	var body struct {
		Cert string `json:"cert_pem"`
		Key  string `json:"key_pem"`
	}
	if err != nil || id <= 0 || json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body) != nil || !strings.Contains(body.Cert, "BEGIN CERTIFICATE") || !strings.Contains(body.Key, "PRIVATE KEY") {
		writeJSON(w, 400, ApplyResult{Error: "invalid certificate"})
		return
	}
	if err = h.installCertFiles(id, body.Cert, body.Key); err != nil {
		writeJSON(w, 500, ApplyResult{Error: err.Error()})
		return
	}
	h.mu.Lock()
	if h.edgeFront != nil {
		err = h.edgeFront.ReloadCerts()
	}
	h.mu.Unlock()
	if err != nil {
		writeJSON(w, 500, ApplyResult{Error: err.Error()})
		return
	}
	writeJSON(w, 200, ApplyResult{OK: true})
}

func isIPTokenChar(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F') || b == ':' || b == '.'
}

func maskIPToken(tok string) string {
	// 去除首尾非地址标点（如 "2001:db8::1."），保留原位置字符。
	start, end := 0, len(tok)
	for start < end && tok[start] == '.' {
		start++
	}
	for end > start && (tok[end-1] == '.' || tok[end-1] == ':') {
		end--
	}
	if start >= end {
		return tok
	}
	core := tok[start:end]
	if addr, err := netip.ParseAddr(core); err == nil {
		mask := "x:x::x"
		if addr.Is4() {
			mask = "x.x.x.x"
		}
		return tok[:start] + mask + tok[end:]
	}
	if ap, err := netip.ParseAddrPort(core); err == nil {
		mask := "x:x::x"
		if ap.Addr().Is4() {
			mask = "x.x.x.x"
		}
		return tok[:start] + mask + ":" + strconv.Itoa(int(ap.Port())) + tok[end:]
	}
	return tok
}

func maskIPs(line string) string {
	var b strings.Builder
	b.Grow(len(line))
	for i := 0; i < len(line); {
		if !isIPTokenChar(line[i]) {
			b.WriteByte(line[i])
			i++
			continue
		}
		j := i + 1
		for j < len(line) && isIPTokenChar(line[j]) {
			j++
		}
		b.WriteString(maskIPToken(line[i:j]))
		i = j
	}
	return b.String()
}

// diagnostics 只返回本地分类计数与最近 50 行（IP 地址已遮盖），不回传完整原始日志。
func (h *Helper) diagnostics(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("name")
	if !known(name) {
		writeJSON(w, 400, ApplyResult{Error: "unknown kernel"})
		return
	}
	logs := h.Sup.Logs(name)
	counts := map[string]int{}
	for _, line := range logs {
		lower := strings.ToLower(line)
		switch {
		case strings.Contains(lower, "error") || strings.Contains(lower, "fatal"):
			counts["error"]++
		case strings.Contains(lower, "warn"):
			counts["warning"]++
		default:
			counts["info"]++
		}
	}
	if len(logs) > 50 {
		logs = logs[len(logs)-50:]
	}
	masked := make([]string, 0, len(logs))
	for _, line := range logs {
		masked = append(masked, maskIPs(line))
	}
	_, running := h.Sup.Running()[name]
	writeJSON(w, 200, map[string]any{"running": running, "version": h.pointer(name), "counts": counts, "tail": masked, "truncated": len(h.Sup.Logs(name)) > 50})
}

// release 安装新版本程序到 releases/<版本>，切换 current 并保留 previous，然后重启 Gate 服务。
func (h *Helper) release(w http.ResponseWriter, r *http.Request) {
	ctx := releasefiles.WithTrace(r.Context(), r.Header.Get("traceparent"))
	w.Header().Set("traceparent", releasefiles.Traceparent(ctx))
	w.Header().Set("X-Trace-Id", releasefiles.Trace(ctx))
	version, want := r.Header.Get("X-Version"), r.Header.Get("X-SHA256")
	if !releasefiles.Version(version) || len(want) != 64 {
		log.Printf("release trace=%s stage=validate error=invalid_release", releasefiles.Trace(ctx))
		writeJSON(w, 400, ApplyResult{Error: "invalid release"})
		return
	}
	stageDir := h.P.Root
	if filepath.Clean(h.P.Root) == "/opt/weir" || stageDir == "" {
		stageDir = os.TempDir()
	}
	tmpPath, err := streamBodyToTempFile(stageDir, "weir-release-*.new", r.Body, releaseMaxSize, want, 0755)
	if err != nil {
		log.Printf("release trace=%s version=%s stage=validate error=checksum_mismatch", releasefiles.Trace(ctx), version)
		if err.Error() == "checksum mismatch" {
			writeJSON(w, 422, ApplyResult{Error: "release checksum mismatch"})
		} else {
			writeJSON(w, 500, ApplyResult{Error: err.Error()})
		}
		return
	}
	defer os.Remove(tmpPath)
	if filepath.Clean(h.P.Root) == "/opt/weir" {
		// The helper cannot run the installer inside its filesystem sandbox. The
		// fixed host unit independently downloads and verifies the official release.
		if !regexp.MustCompile(`^[0-9]{1,3}\.[0-9]{1,3}\.[0-9]{1,4}$`).MatchString(version) {
			writeJSON(w, 400, ApplyResult{Error: "invalid release version"})
			return
		}
		if err := exec.CommandContext(ctx, "systemctl", "start", "--no-block", "weir-gate-update@"+version+".service").Run(); err != nil {
			writeJSON(w, 503, ApplyResult{Error: "host_update_service_unavailable: requires host installer migration"})
			return
		}
		writeJSON(w, 200, ApplyResult{OK: true})
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	unlock, err := lockfile.TryAcquire(h.releaseLock())
	if err != nil {
		writeJSON(w, 409, ApplyResult{Error: err.Error()})
		return
	}
	defer unlock()
	log.Printf("release trace=%s version=%s stage=install", releasefiles.Trace(ctx), version)
	if err = h.storeReleaseFile(version, tmpPath); err != nil {
		log.Printf("release trace=%s version=%s stage=install error=%q", releasefiles.Trace(ctx), version, err)
		writeJSON(w, 500, ApplyResult{Error: err.Error()})
		return
	}
	h.pruneReleases(ctx, version)
	writeJSON(w, 200, ApplyResult{OK: true})
	if h.releaseRestart != nil {
		h.releaseRestart()
		return
	}
	go func() {
		time.Sleep(time.Second)
		_ = exec.Command("systemctl", "restart", "--no-block", "weir-helper.service", agentUnit()).Run()
	}()
}

func (h *Helper) storeReleaseFile(version, srcPath string) error {
	src, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer src.Close()
	return h.storeReleaseStream(version, src)
}

func (h *Helper) storeReleaseStream(version string, src io.Reader) error {
	if !releasefiles.Version(version) {
		return errors.New("invalid release")
	}
	root, err := releasefiles.Open(h.P.Root)
	if err != nil {
		return err
	}
	defer root.Close()
	if _, e := root.Lstat("current"); e == nil {
		if _, err = releasefiles.Pointers(h.P.Root); err != nil {
			return err
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return e
	}
	if st, e := root.Lstat("releases"); e == nil && (!st.IsDir() || st.Mode()&os.ModeSymlink != 0) {
		return errors.New("unsafe releases directory")
	}
	if err = root.MkdirAll("releases", 0755); err != nil {
		return err
	}
	rel := filepath.Join("releases", version)
	if st, e := root.Lstat(rel); e == nil && (!st.IsDir() || st.Mode()&os.ModeSymlink != 0) {
		return errors.New("unsafe release directory")
	}
	if err = root.MkdirAll(rel, 0755); err != nil {
		return err
	}
	if st, e := root.Lstat(filepath.Join(rel, "weir.new")); e == nil && !st.Mode().IsRegular() {
		return errors.New("unsafe release staging file")
	}
	_ = root.Remove(filepath.Join(rel, "weir.new"))
	f, err := root.OpenFile(filepath.Join(rel, "weir.new"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0755)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, src)
	err = errors.Join(err, f.Close())
	if err == nil {
		err = root.Rename(filepath.Join(rel, "weir.new"), filepath.Join(rel, "weir"))
	}
	if err == nil {
		current := filepath.Join(h.P.Root, "current")
		if link, e := os.Readlink(current); e == nil && filepath.Base(link) != version {
			if _, e = releasefiles.Pointers(h.P.Root); e != nil {
				return e
			}
			_ = os.Remove(filepath.Join(h.P.Root, "previous"))
			if e = os.Symlink(link, filepath.Join(h.P.Root, "previous")); e != nil {
				return e
			}
		}
		_ = os.Remove(current + ".new")
		if err = os.Symlink(filepath.Join("releases", version), current+".new"); err == nil {
			err = os.Rename(current+".new", current)
		}
	}
	return err
}

func (h *Helper) releaseLock() string {
	if filepath.Clean(h.P.Root) == "/opt/weir" {
		return "/run/lock/weir-install.lock"
	}
	return h.P.Root + ".install.lock"
}

func (h *Helper) pruneReleases(ctx context.Context, version string) error {
	stats, err := releasefiles.PruneReleases(h.P.Root, h.ProcRoot)
	if err != nil {
		log.Printf("WARN release cleanup trace=%s version=%s %s error=%q", releasefiles.Trace(ctx), version, stats, err)
	} else {
		log.Printf("release cleanup trace=%s version=%s %s", releasefiles.Trace(ctx), version, stats)
	}
	return err
}

func (h *Helper) maintainReleases(ctx context.Context) {
	if h.P.Root == "" {
		return
	}
	ctx = releasefiles.WithTrace(ctx, "")
	for {
		unlock, err := lockfile.TryAcquire(h.releaseLock())
		if err == nil {
			err = h.pruneReleases(ctx, "startup")
			unlock()
			if err == nil {
				return
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Minute):
		}
	}
}

// agentUnit 是运行 Agent 的服务：单机角色的本机 Gate 在中心进程里运行，其他是独立的 weir-gate。
func agentUnit() string {
	if role, _ := os.ReadFile("/etc/weir/role"); strings.TrimSpace(string(role)) == "standalone" {
		return "weir-center.service"
	}
	return "weir-gate.service"
}

// uninstall 只在本机角色为 Gate 时执行，调用安装器全部删除：与删除 VPS 时给出的手动卸载命令一致，
// VPS 已从中心删除后，这台机器上的配置、数据与内核缓存不再有用。
func (h *Helper) uninstall(w http.ResponseWriter, _ *http.Request) {
	role, _ := os.ReadFile("/etc/weir/role")
	if strings.TrimSpace(string(role)) != "gate" {
		writeJSON(w, 409, ApplyResult{Error: "only a gate-only machine can be uninstalled remotely"})
		return
	}
	writeJSON(w, 200, ApplyResult{OK: true})
	go func() {
		time.Sleep(time.Second)
		if out, err := exec.Command("sh", "/usr/local/lib/weir/install.sh", "uninstall", "--purge").CombinedOutput(); err != nil {
			log.Printf("remote uninstall failed: %v: %s", err, strings.TrimSpace(string(out)))
		}
	}()
}

// ServeHelper 在本机套接字上提供辅助接口：属组 weir-gate、权限 0660，只有 Agent 能访问。
func ServeHelper(ctx context.Context, h *Helper) error {
	if err := os.MkdirAll(filepath.Dir(h.P.Socket), 0750); err != nil {
		return err
	}
	_ = os.Remove(h.P.Socket)
	ln, err := net.Listen("unix", h.P.Socket)
	if err != nil {
		return err
	}
	_ = os.Chmod(h.P.Socket, 0660)
	h.shareWithAgent(h.P.Socket)
	h.Boot()
	resourceCtx, stopResources := context.WithCancel(ctx)
	var resources sync.WaitGroup
	defer func() { stopResources(); resources.Wait() }()
	resources.Go(func() { h.maintainReleases(resourceCtx) })
	resources.Go(func() {
		sampler := hoststats.Sampler{ProcRoot: h.ProcRoot, CertDir: h.P.CertsDir, DNS: hoststats.CompareDNS}
		sampler.Run(resourceCtx, "/", func() map[string]int {
			pids := h.Sup.Running()
			for _, name := range helperKernels {
				if _, ok := pids[name]; !ok {
					pids[name] = 0
				}
			}
			return pids
		}, func(host *contracts.HostSample) { h.resourceMu.Lock(); h.resourceHost = host; h.resourceMu.Unlock() })
	})
	srv := &http.Server{Handler: h.Handler(), ReadHeaderTimeout: 5 * time.Second}
	resources.Go(func() {
		<-resourceCtx.Done()
		h.mu.Lock()
		h.closeEdgeFront()
		h.closeShaper()
		h.closeBrowserTest()
		h.mu.Unlock()
		for _, name := range helperKernels {
			h.Sup.Stop(name)
		}
		_ = srv.Close()
	})
	if err = srv.Serve(ln); errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

var bindInUse = regexp.MustCompile(`:(\d{1,5}): bind: address already in use`)

// boundPort 从内核日志里找出绑定失败的端口（必须是这次要用的端口之一，否则为 0）。
func boundPort(logs []string, ports []int) int {
	for i := len(logs) - 1; i >= 0; i-- {
		if m := bindInUse.FindStringSubmatch(logs[i]); m != nil {
			p, _ := strconv.Atoi(m[1])
			for _, want := range ports {
				if p == want {
					return p
				}
			}
		}
	}
	return 0
}

func (h *Helper) isScout() bool {
	if h == nil || strings.TrimSpace(h.P.Config) == "" {
		return false
	}
	role, err := LoadRole(h.P.Config)
	return err == nil && role == contracts.GateRoleScout
}

func (h *Helper) netbucketDir() string {
	if strings.TrimSpace(h.P.Data) == "" {
		return ""
	}
	return filepath.Join(h.P.Data, "netbucket")
}

func (h *Helper) edgeFrontPath() string {
	if strings.TrimSpace(h.P.CoresDir) == "" {
		return ""
	}
	return filepath.Join(h.P.CoresDir, "edgefront.json")
}

func (h *Helper) geoipDir() string {
	if strings.TrimSpace(h.P.Data) == "" {
		return ""
	}
	return filepath.Join(h.P.Data, "geoip")
}

func (h *Helper) ensureEdgeFront() *edgeFrontService {
	if h.edgeFront == nil {
		h.edgeFront = newEdgeFrontService(h.P.CertsDir, h.netbucketDir(), h.edgeFrontListenHost)
		if dir := h.netbucketDir(); dir != "" {
			h.edgeFront.ReloadNetbucket(dir)
		}
		if gdir := h.geoipDir(); gdir != "" {
			_ = h.edgeFront.ReloadGeoIP(gdir)
		}
	}
	return h.edgeFront
}

func (h *Helper) edgeFrontHeldPorts() map[int]bool {
	if h.edgeFront == nil {
		return nil
	}
	return h.edgeFront.HeldPorts()
}

func (h *Helper) exemptEdgeFrontPorts(plan *contracts.EdgeFrontConfig) map[int]bool {
	held := h.edgeFrontHeldPorts()
	if len(held) == 0 || plan == nil || len(plan.Listeners) == 0 {
		return nil
	}
	exempt := map[int]bool{}
	for _, l := range plan.Listeners {
		if held[l.Port] {
			exempt[l.Port] = true
		}
	}
	return exempt
}

func (h *Helper) validateEdgeFrontApply(req ApplyRequest) error {
	if req.EdgeFront == nil || len(req.EdgeFront.Listeners) == 0 {
		return nil
	}
	if err := h.ensureEdgeFront().ValidateConfig(req.EdgeFront); err != nil {
		return err
	}
	reserved := map[int]bool{}
	for _, p := range req.StatsPorts {
		if p > 0 {
			reserved[p] = true
		}
	}
	for _, ports := range req.HealthPorts {
		for _, p := range ports {
			if p > 0 {
				reserved[p] = true
			}
		}
	}
	if req.BrowserTest != nil {
		if req.BrowserTest.Port > 0 {
			reserved[req.BrowserTest.Port] = true
		}
		if req.BrowserTest.RTCPort > 0 {
			reserved[req.BrowserTest.RTCPort] = true
		}
	}
	for _, l := range req.EdgeFront.Listeners {
		if reserved[l.Port] {
			return fmt.Errorf("edgefront 端口 %d 与辅助或测试端口冲突", l.Port)
		}
		for _, r := range l.Routes {
			if reserved[r.BackendPort] {
				return fmt.Errorf("edgefront 后端端口 %d 与辅助或测试端口冲突", r.BackendPort)
			}
		}
	}
	return nil
}

func (h *Helper) applyEdgeFront(plan *contracts.EdgeFrontConfig) error {
	if plan == nil || len(plan.Listeners) == 0 {
		if h.edgeFront != nil {
			if err := h.edgeFront.Apply(nil); err != nil {
				return err
			}
		}
		h.edgeFrontCfg = cloneEdgeFrontConfig(plan)
		return nil
	}
	if err := h.ensureEdgeFront().Apply(plan); err != nil {
		return err
	}
	h.edgeFrontCfg = cloneEdgeFrontConfig(plan)
	return nil
}

func (h *Helper) persistEdgeFront(plan *contracts.EdgeFrontConfig) error {
	path := h.edgeFrontPath()
	if path == "" {
		return nil
	}
	if plan == nil || len(plan.Listeners) == 0 {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	b, err := json.Marshal(plan)
	if err != nil {
		return err
	}
	return writeAtomic(path, b)
}

func (h *Helper) bootEdgeFront() error {
	if h.isScout() {
		return nil
	}
	path := h.edgeFrontPath()
	if path == "" {
		return nil
	}
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var plan contracts.EdgeFrontConfig
	if err := json.Unmarshal(b, &plan); err != nil {
		return err
	}
	return h.applyEdgeFront(&plan)
}

func (h *Helper) closeEdgeFront() {
	if h.edgeFront != nil {
		h.edgeFront.Close()
		h.edgeFront = nil
	}
	h.edgeFrontCfg = nil
}

func (h *Helper) edgeFrontDrainObs(w http.ResponseWriter, _ *http.Request) {
	h.mu.Lock()
	ef := h.edgeFront
	h.mu.Unlock()
	if ef == nil {
		writeJSON(w, 200, []contracts.EdgeObsBucketReport{})
		return
	}
	reports := ef.DrainObs()
	if reports == nil {
		reports = []contracts.EdgeObsBucketReport{}
	}
	writeJSON(w, 200, reports)
}

func (h *Helper) edgeFrontReloadNetbucket(w http.ResponseWriter, _ *http.Request) {
	h.mu.Lock()
	ef := h.edgeFront
	dir := h.netbucketDir()
	h.mu.Unlock()
	if ef != nil && dir != "" {
		ef.ReloadNetbucket(dir)
	}
	writeJSON(w, 200, ApplyResult{OK: true})
}

func (h *Helper) edgeFrontReloadGeoIP(w http.ResponseWriter, _ *http.Request) {
	h.mu.Lock()
	ef := h.edgeFront
	dir := h.geoipDir()
	h.mu.Unlock()
	if ef != nil && dir != "" {
		if err := ef.ReloadGeoIP(dir); err != nil {
			writeJSON(w, 500, ApplyResult{Error: err.Error()})
			return
		}
	}
	writeJSON(w, 200, ApplyResult{OK: true})
}

func (h *Helper) edgeFrontLiveClientGeo(w http.ResponseWriter, _ *http.Request) {
	h.mu.Lock()
	ef := h.edgeFront
	h.mu.Unlock()
	if ef == nil {
		writeJSON(w, 200, contracts.EdgeFrontClientGeoReply{WindowMS: contracts.ClientGeoLiveWindowMS})
		return
	}
	writeJSON(w, 200, ef.LiveClientGeo())
}

func (h *Helper) edgeFrontDrainClientGeo(w http.ResponseWriter, _ *http.Request) {
	h.mu.Lock()
	ef := h.edgeFront
	h.mu.Unlock()
	if ef == nil {
		writeJSON(w, 200, contracts.EdgeFrontClientGeoReply{WindowMS: contracts.ClientGeoBatchWindowMS})
		return
	}
	writeJSON(w, 200, ef.DrainClientGeo())
}
