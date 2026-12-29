package center

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"runtime"
	"slices"
	"sort"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/shusfun/weir/internal/selfupdate"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/packages/contracts"
	"github.com/shusfun/weir/packages/laya"
)

// 官方 Laya 托管容器默认内存上限为 2 GiB，宿主机总内存低于 2.25 GiB（如 1G/2G 小机）容易 OOM；
// 首次部署需拉取镜像与模型卷，至少需要 3 GiB 可用磁盘空间。
const (
	layaMinMemoryBytes   uint64 = 2304 << 20
	layaMinDiskFreeBytes uint64 = 3 << 30
)

type layaTarget struct {
	ID          string `json:"id"`
	Mode        string `json:"mode"` // "center" | "gate"
	GateID      int    `json:"gate_id,omitempty"`
	Name        string `json:"name"`
	Host        string `json:"host,omitempty"`
	Online      bool   `json:"online"`
	Arch        string `json:"arch,omitempty"`
	MemTotal    uint64 `json:"mem_total,omitempty"`
	DiskFree    uint64 `json:"disk_free,omitempty"`
	Status      string `json:"status"` // "active" | "ready" | "stopped" | "prepared" | "deploying" | "can_deploy" | "ineligible" | "unknown"
	StatusLabel string `json:"status_label"`
	Reason      string `json:"reason,omitempty"`
	CanActivate bool   `json:"can_activate"`
	CanDeploy   bool   `json:"can_deploy"`
	Active      bool   `json:"active"`
	Selected    bool   `json:"selected"`
	Deployed    bool   `json:"deployed"`
	Prepared    bool   `json:"prepared"`
	Version     string `json:"version,omitempty"`
	Model       string `json:"model,omitempty"`
	Endpoint    string `json:"endpoint,omitempty"`
}

func hostUint64(m map[string]any, key string) uint64 {
	if m == nil {
		return 0
	}
	switch v := m[key].(type) {
	case float64:
		if v > 0 {
			return uint64(v)
		}
	case int64:
		if v > 0 {
			return uint64(v)
		}
	case uint64:
		return v
	case int:
		if v > 0 {
			return uint64(v)
		}
	case json.Number:
		if n, err := v.Int64(); err == nil && n > 0 {
			return uint64(n)
		}
	}
	return 0
}

func humanGiB(bytes uint64) string {
	const gib = float64(1 << 30)
	return fmt.Sprintf("%.1fG", float64(bytes)/gib)
}

func layaArchSupported(arch string) bool {
	return arch == "amd64" || arch == "arm64"
}

func layaTargetRank(status string) int {
	switch status {
	case "active":
		return 0
	case "ready":
		return 1
	case "deploying":
		return 2
	case "stopped", "prepared":
		return 3
	case "can_deploy":
		return 4
	case "unknown":
		return 5
	default:
		return 6
	}
}

func (s *Server) buildCenterLayaTarget(ctx context.Context, configured layaSettings, cfgOK bool, localGate *ent.Gate) layaTarget {
	t := layaTarget{
		ID:     "center",
		Mode:   "center",
		Name:   "中心本机",
		Online: true,
		Arch:   runtime.GOARCH,
	}
	if localGate != nil {
		t.GateID = localGate.ID
		if localGate.Name != "" && localGate.Name != "本机" {
			t.Name = localGate.Name + "（中心）"
		} else {
			t.Name = "本机（中心）"
		}
		t.Host = localGate.PublicHost
		if localGate.Arch != "" {
			t.Arch = localGate.Arch
		}
	}
	s.resources.RLock()
	centerHost := s.resources.host
	s.resources.RUnlock()
	var diskTotal uint64
	if centerHost != nil {
		if centerHost.MemTotal != nil {
			t.MemTotal = *centerHost.MemTotal
		}
		if centerHost.DiskTotal != nil {
			diskTotal = *centerHost.DiskTotal
			if centerHost.DiskUsed != nil && *centerHost.DiskTotal > *centerHost.DiskUsed {
				t.DiskFree = *centerHost.DiskTotal - *centerHost.DiskUsed
			}
		}
	} else if localGate != nil && localGate.Host != nil {
		t.MemTotal = hostUint64(localGate.Host, "mem_total")
		diskTotal = hostUint64(localGate.Host, "disk_total")
		diskUsed := hostUint64(localGate.Host, "disk_used")
		if diskTotal > diskUsed {
			t.DiskFree = diskTotal - diskUsed
		}
	}

	doc, docErr := s.layaHostDeployment()
	if docErr == nil {
		t.Prepared = true
		t.CanDeploy = true
		t.Version = doc.Version
		t.Model = doc.Model
		t.Endpoint = fmt.Sprintf("http://127.0.0.1:%d", doc.Spec.HostPort)
		t.Selected = cfgOK && configured.Mode != "gate" && configured.URL == t.Endpoint
		probeCtx, cancel := context.WithTimeout(ctx, 600*time.Millisecond)
		st, callErr := s.layaHostCall(probeCtx, doc, "status")
		cancel()
		if callErr == nil && st.Status.State == laya.StateRunning {
			t.Deployed = true
			if t.Selected && configured.Enabled {
				t.Active = true
				t.Status = "active"
				t.StatusLabel = "全局推理中"
				t.Reason = "当前全局 Laya 判断正由中心本机托管容器执行"
			} else {
				t.Status = "ready"
				t.StatusLabel = "已就绪 · 待启用"
				t.CanActivate = true
				t.Reason = "中心托管容器正在运行，可直接切换并实测启用"
			}
		} else {
			t.Status = "stopped"
			t.StatusLabel = "容器未运行"
			t.Reason = "已取得部署档案但容器未运行，可在下方管理面板启动或重装"
		}
		return t
	}

	if st, ok := selfupdate.ReadStatus(); ok && st.Action == "prepare-laya" && st.Active(time.Now()) {
		t.Status = "deploying"
		t.StatusLabel = "正在准备"
		t.CanDeploy = true
		t.Reason = "正在准备中心本机 Laya 部署权限与固定镜像"
		return t
	}
	if runtime.GOOS != "linux" || !layaArchSupported(runtime.GOARCH) {
		t.Status = "ineligible"
		t.StatusLabel = "不可部署"
		t.Reason = fmt.Sprintf("当前中心平台（%s/%s）不支持托管容器，仅支持接入外部实例", runtime.GOOS, runtime.GOARCH)
		return t
	}
	if t.MemTotal > 0 && t.MemTotal < layaMinMemoryBytes {
		t.Status = "ineligible"
		t.StatusLabel = "不可部署"
		t.Reason = fmt.Sprintf("内存不足（%s / 建议 ≥ 2.5G）", humanGiB(t.MemTotal))
		return t
	}
	if diskTotal > 0 && t.DiskFree < layaMinDiskFreeBytes {
		t.Status = "ineligible"
		t.StatusLabel = "不可部署"
		t.Reason = fmt.Sprintf("磁盘可用空间不足（%s / 建议 ≥ 3.0G）", humanGiB(t.DiskFree))
		return t
	}
	if blocker := selfUpdateBlocker(); blocker != "" {
		t.Status = "ineligible"
		t.StatusLabel = "不可部署"
		t.Reason = "中心本机未就绪 root 部署服务，请检查宿主安装或直接接入外部实例"
		return t
	}
	t.Status = "can_deploy"
	t.StatusLabel = "可部署"
	t.CanDeploy = true
	t.Reason = "硬件与宿主条件满足要求，可准备权限并安装官方模型"
	return t
}

func (s *Server) buildGateLayaTarget(ctx context.Context, g *ent.Gate, configured layaSettings, cfgOK bool, now time.Time) layaTarget {
	online := gateOnline(g)
	t := layaTarget{
		ID:       "gate:" + itoa(g.ID),
		Mode:     "gate",
		GateID:   g.ID,
		Name:     g.Name,
		Host:     g.PublicHost,
		Online:   online,
		Arch:     g.Arch,
		Selected: cfgOK && configured.Mode == "gate" && configured.GateID == g.ID,
	}
	var diskTotal uint64
	if g.Host != nil {
		t.MemTotal = hostUint64(g.Host, "mem_total")
		diskTotal = hostUint64(g.Host, "disk_total")
		diskUsed := hostUint64(g.Host, "disk_used")
		if diskTotal > diskUsed {
			t.DiskFree = diskTotal - diskUsed
		}
	}
	if g.Status == gate.StatusRevoked {
		t.Status = "ineligible"
		t.StatusLabel = "已撤销"
		t.Reason = "VPS 设备身份已撤销"
		return t
	}
	if !online {
		t.Status = "ineligible"
		t.StatusLabel = "离线"
		t.Reason = "VPS 当前离线，恢复在线后可部署或切换"
		return t
	}

	if raw, ok, _ := s.Store.KV.Get(ctx, "laya-gate-job:"+itoa(g.ID)); ok {
		var op layaGateOperation
		if err := json.Unmarshal([]byte(raw), &op); err != nil { // json-err-tolerated: skip unreadable optional laya gate job cache when computing target status
			slog.WarnContext(ctx, "decode laya gate job failed", "gate_id", g.ID, "err", sanitizeReasonError(err))
		} else if op.TaskID != "" {
			if rec, err := s.Store.Tasks.Get(ctx, op.TaskID); err == nil && slices.Contains([]string{"pending", "leased", "cancelling"}, rec.Status) {
				t.Status = "deploying"
				t.StatusLabel = "部署中"
				t.CanDeploy = true
				t.Reason = "正在执行 Laya 部署或权限准备任务"
				return t
			}
		}
	}

	obs, obsErr := s.gateLayaObservation(ctx, g.ID)
	canPrepare, _ := s.gateSupportsTask(ctx, g, contracts.TaskLayaPrepare)
	canInstall, _ := s.gateSupportsTask(ctx, g, contracts.TaskLayaInstall)
	fresh := obsErr == nil && freshObservation(obs.ObservedAt, now, 2*time.Minute)

	if fresh && obs.ImageDigest != "" && obs.DeploymentVersion != "" {
		t.Prepared = true
		t.CanDeploy = true
		t.Version = firstNonEmpty(obs.Version, obs.DeploymentVersion)
		t.Model = firstNonEmpty(obs.Model, laya.DefaultModel)
		if obs.State == "available" {
			t.Deployed = true
			if t.Selected && configured.Enabled {
				t.Active = true
				t.Status = "active"
				t.StatusLabel = "全局推理中"
				t.Reason = "当前全局 Laya 判断正由这台 VPS 执行"
			} else {
				t.Status = "ready"
				t.StatusLabel = "已就绪 · 待启用"
				t.CanActivate = true
				t.Reason = "Laya 模型检查已通过，可直接切换并实测启用"
			}
			return t
		}
		t.Status = "prepared"
		t.StatusLabel = "待安装或启动"
		t.Reason = "已准备部署权限，可安装模型或重新启动容器"
		return t
	}

	if g.Arch != "" && !layaArchSupported(g.Arch) {
		t.Status = "ineligible"
		t.StatusLabel = "不可部署"
		t.Reason = fmt.Sprintf("架构不支持（%s / 需要 amd64 或 arm64）", g.Arch)
		return t
	}
	if t.MemTotal > 0 && t.MemTotal < layaMinMemoryBytes {
		t.Status = "ineligible"
		t.StatusLabel = "不可部署"
		t.Reason = fmt.Sprintf("内存不足（%s / 建议 ≥ 2.5G）", humanGiB(t.MemTotal))
		return t
	}
	if diskTotal > 0 && t.DiskFree < layaMinDiskFreeBytes {
		t.Status = "ineligible"
		t.StatusLabel = "不可部署"
		t.Reason = fmt.Sprintf("磁盘可用空间不足（%s / 建议 ≥ 3.0G）", humanGiB(t.DiskFree))
		return t
	}
	if !canPrepare && !canInstall {
		t.Status = "ineligible"
		t.StatusLabel = "不可部署"
		t.Reason = "VPS 未声明 Laya 宿主部署能力，请检查 weir-laya 宿主服务"
		return t
	}
	t.Status = "can_deploy"
	t.StatusLabel = "可部署"
	t.CanDeploy = true
	t.Reason = "硬件与宿主能力满足要求，可准备权限并安装官方模型"
	return t
}

func (s *Server) listLayaTargets(c *gin.Context) {
	ctx := c.Request.Context()
	gates, err := s.Store.Ent.Gate.Query().Order(ent.Asc(gate.FieldID)).All(ctx)
	if err != nil {
		failInternal(c, 503, "gates_unavailable", err)
		return
	}
	configured, _, cfgErr := s.readLayaSettings(ctx)
	cfgOK := cfgErr == nil
	now := time.Now()

	var localGate *ent.Gate
	for _, g := range gates {
		if colocated(g) {
			localGate = g
			break
		}
	}
	targets := make([]layaTarget, 0, len(gates)+1)
	centerTarget := s.buildCenterLayaTarget(ctx, configured, cfgOK, localGate)
	targets = append(targets, centerTarget)

	for _, g := range gates {
		if colocated(g) {
			continue
		}
		targets = append(targets, s.buildGateLayaTarget(ctx, g, configured, cfgOK, now))
	}

	sort.SliceStable(targets, func(i, j int) bool {
		ri, rj := layaTargetRank(targets[i].Status), layaTargetRank(targets[j].Status)
		if ri != rj {
			return ri < rj
		}
		if targets[i].Mode != targets[j].Mode {
			return targets[i].Mode == "center"
		}
		return targets[i].GateID < targets[j].GateID
	})

	activeID := ""
	for _, t := range targets {
		if t.Active {
			activeID = t.ID
			break
		}
	}
	var external gin.H
	if cfgOK && configured.Mode != "gate" && configured.URL != "" && configured.URL != centerTarget.Endpoint {
		external = gin.H{"url": configured.URL, "model": configured.Model, "enabled": configured.Enabled}
		if configured.Enabled {
			activeID = "external"
		}
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(200, gin.H{"targets": targets, "active_id": activeID, "external": external})
}
