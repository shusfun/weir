package center

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/ai"
	"github.com/shusfun/weir/internal/kernelconf/model"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/setting"
	"github.com/shusfun/weir/internal/subout"
	"github.com/shusfun/weir/packages/contracts"
)

// AI 草稿：托管的 dsh 通过 Weir 的 MCP 工具提交草稿 → 系统按内核版本试生成并在 Gate 本机实测 →
// 实测结果交回 dsh（未通过时它可以修改后再交）→ 控制台弹出 Weir 自己的确认窗，管理员确认后才写入。
// dsh 拿到的节点参数不含任何密码、UUID、密钥与订阅令牌；dsh 的令牌只能提交草稿，不能确认。

const (
	draftTTL       = time.Hour
	draftPrefix    = "ai-draft:"
	draftApplying  = "ai-draft-applying:"
	maxDraftsLimit = 50
)

func (s *Server) aiRoutes(admin *gin.RouterGroup) {
	admin.GET("/ai/drafts", s.listDrafts)
	admin.GET("/ai/drafts/:id", s.getDraft)
	admin.POST("/ai/drafts/:id/apply", s.asJob("确认 dsh 草稿", "已取消，草稿没有执行", s.applyDraft))
	admin.DELETE("/ai/drafts/:id", s.discardDraft)
	admin.POST("/nodes/:id/test", s.testNodeHandler)
}

// editableFields 是草稿可以修改的入站字段：构建器认识的字段，去掉系统管理与机密字段。
var editableFields = func() []string {
	var out []string
	t := reflect.TypeOf(model.Inbound{})
	for i := 0; i < t.NumField(); i++ {
		name := strings.Split(t.Field(i).Tag.Get("json"), ",")[0]
		if name == "" || name == "-" || lockedSettings[name] || ai.IsSecret(name) {
			continue
		}
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}()

func editable(field string) bool {
	i := sort.SearchStrings(editableFields, field)
	return i < len(editableFields) && editableFields[i] == field
}

// 首次接入时需要先下载两个内核；连接实测本身仍由 Gate 限时执行。
const nodeTestTimeout = 5 * time.Minute

// testNode 让节点所在 Gate 用给定参数实测：内核自检 + 本机回环真实连接下载。
func (s *Server) testNode(ctx context.Context, n *ent.Node, settings map[string]any) (map[string]any, error) {
	return s.testNodeWith(ctx, n, settings, nil)
}

// testNodeWith 同 testNode，drivers 非空时用其中的驱动（展开后的全文）代替当前驱动——保存驱动前实测用。
func (s *Server) testNodeWith(ctx context.Context, n *ent.Node, settings map[string]any, drivers map[string]string) (map[string]any, error) {
	g, err := s.Store.Ent.Gate.Get(ctx, n.GateID)
	if err != nil {
		return nil, err
	}
	supported, err := s.gateSupportsTask(ctx, g, contracts.ActionNodeTest)
	if err != nil {
		return nil, err
	}
	if !supported {
		return nil, errors.New("这台 VPS 尚不支持完整客户端实测，请先升级 Gate 并等待心跳")
	}
	kernels, profiles, err := s.gateKernels(ctx, g, map[string]bool{n.Kernel: true, "mihomo": true})
	if err != nil {
		return nil, err
	}
	for k, text := range drivers {
		profiles[k] = text
	}
	id, password := newSecret(n.Protocol)
	in := contracts.Inbound{ID: 1, Tag: "test", Kernel: n.Kernel, Protocol: n.Protocol, Network: n.Network, Security: n.Security, Settings: kernelNodeSettings(settings)}
	cfg := contracts.GateConfig{Kernels: kernels, Drivers: profiles, Inbounds: []contracts.Inbound{in},
		Credentials: []contracts.Credential{{ID: 1, InboundID: 1, StatsKey: "test", UserKey: "test", UUID: id, Password: password, Internal: true}}, Budgets: map[string]contracts.GateBudget{"test": {Unlimited: true}}}
	var cert *ent.Certificate
	if n.CertID != nil {
		if cert, err = s.Store.Ent.Certificate.Get(ctx, *n.CertID); err != nil {
			return nil, err
		}
		cfg.Inbounds[0].CertID = int64(cert.ID)
		cfg.Certs = []contracts.CertRef{{ID: int64(cert.ID), SHA256: cert.Sha256}}
		if cert.Source == "panel" {
			cfg.Certs[0].SHA256, cfg.Certs[0].Panel = "", cert.Domain
		}
		// 节点可能尚未保存（建节点前实测）：短时允许该 Gate 下载这张证书。
		_ = s.Store.KV.Set(ctx, fmt.Sprintf("cert-grant:%d:%d", g.ID, cert.ID), "1", nodeTestTimeout+time.Minute)
	}
	probe, probePort := *n, 1
	probe.Settings, probe.Port = settings, &probePort
	link, err := shareLink(&probe, subscriptionDial{server: "127.0.0.1"}, &ent.Credential{ID: 1, UUID: id, Password: password}, "test", cert)
	if err != nil {
		return nil, err
	}
	proxy, err := subout.ClashProxy(link)
	if err != nil {
		return nil, fmt.Errorf("客户端配置无法生成：%w", err)
	}
	doc := contracts.NodeTestClient{Proxies: []map[string]any{proxy}, Target: proxy["name"].(string)}
	var payload map[string]any
	raw, _ := json.Marshal(map[string]any{"config": cfg, "client": doc})
	_ = json.Unmarshal(raw, &payload)
	return s.gateProbe(ctx, g, contracts.ActionNodeTest, payload, nodeTestTimeout)
}

func (s *Server) testNodeHandler(c *gin.Context) {
	s.startDeployedNodeTest(c)
}

// Draft 是一份待确认的草稿（保存在 KV，1 小时后过期）：能力目录里的多步草稿（见 action_drafts.go），
// 在通用确认窗里按 Steps 的参数说明逐步展示；驱动草稿另附逐行差异。
type Draft struct {
	ID        string            `json:"id"`
	Kind      string            `json:"kind"`
	Origin    DraftOrigin       `json:"origin"`
	Status    string            `json:"status"` // passed
	Explain   string            `json:"explain"`
	CreatedAt time.Time         `json:"created_at"`
	Steps     []DraftStep       `json:"steps"`
	Versions  map[string]string `json:"versions,omitempty"` // 所依据的数据版本
	Danger    bool              `json:"danger,omitempty"`   // 有危险步骤：确认窗里标出
	// Drawer 是提交时的 dsh 会话（浏览器标签）：只有同一个会话能撤回。
	Drawer string `json:"drawer,omitempty"`
	// 运维草稿：按状态和 VPS 筛选。执行前复判不通过时 OpsStatus 为 blocked，没有强制执行入口。
	OpsStatus      string  `json:"ops_status,omitempty"`
	GateID         int     `json:"gate_id,omitempty"`
	Confidence     float64 `json:"confidence,omitempty"`
	ConfigRevision int64   `json:"config_revision,omitempty"`
	TraceID        string  `json:"trace_id,omitempty"`
	// OpsBefore 是确认后、写入前重新采集的当前状态。执行后复测不能拿旧说明代替它。
	OpsBefore string `json:"ops_before,omitempty"`
	// OpsRecord 是系统自动起草时的触发记录（见 ops_auto.go）；确认、放弃、拦下、回退都回写到这条记录。
	OpsRecord string `json:"ops_record,omitempty"`
	// Impact 是由 Steps 映射能力目录元信息确定性派生的只读影响摘要（不落库）。
	Impact *DraftImpact `json:"impact,omitempty"`
}

// DraftImpact 描述草稿对内核、影响范围与回退方式的结构化影响摘要。
// RestartsKernel 为 nil 表示无法判定（前端显「未知」）。
type DraftImpact struct {
	RestartsKernel *bool  `json:"restarts_kernel"`
	Scope          string `json:"scope"`
	Rollback       string `json:"rollback"`
}

func computeDraftImpact(d *Draft) *DraftImpact {
	if d == nil {
		return nil
	}
	if len(d.Steps) == 0 {
		return &DraftImpact{RestartsKernel: nil, Scope: "未知", Rollback: "未知"}
	}
	policy, policyErr := draftPolicy(d.Origin)
	scopeName := func(obj string) string {
		switch obj {
		case "gate":
			return "VPS"
		case "node":
			return "节点"
		case "user":
			return "用户"
		case "link":
			return "订阅链接"
		case "exit":
			return "出口"
		case "route":
			return "分流规则"
		case "chain":
			return "链式代理"
		case "edge_pool":
			return "CF 优选池"
		case "driver":
			return "内核驱动"
		case "kernel":
			return "内核版本"
		case "event":
			return "安全事件"
		case "account_plan":
			return "账户套餐"
		case "source":
			return "订阅源"
		case "profile":
			return "订阅组"
		default:
			return ""
		}
	}
	var restarts *bool
	hasUnknown := false
	hasIrreversible := false
	hasDriverSave := false
	hasHostRepair := false
	seenScopes := map[string]bool{}
	var scopes []string
	addScope := func(label string) {
		if label != "" && !seenScopes[label] {
			seenScopes[label] = true
			scopes = append(scopes, label)
		}
	}
	for _, st := range d.Steps {
		action := strings.TrimSpace(st.Action)
		if action == "driver.save" {
			hasDriverSave = true
		}
		if action == "host.repair" {
			hasHostRepair = true
		}
		if policyErr == nil {
			if capb, ok := findCap(policy.CapScope, action); ok {
				if capb.Last {
					hasIrreversible = true
				}
				addScope(scopeName(capb.Object))
			}
		}
		switch {
		case action == "host.repair",
			strings.HasPrefix(action, "user."),
			strings.HasPrefix(action, "link."),
			strings.HasPrefix(action, "proxy."),
			strings.HasPrefix(action, "account."),
			strings.HasPrefix(action, "defense."),
			strings.HasPrefix(action, "ai."),
			strings.HasPrefix(action, "worker."),
			strings.HasPrefix(action, "source."),
			strings.HasPrefix(action, "profile."),
			strings.HasPrefix(action, "subscription."):
			if restarts == nil && !hasUnknown {
				f := false
				restarts = &f
			}
		case action == "driver.save",
			action == "driver.rollback",
			action == "driver.restore",
			strings.HasPrefix(action, "node."),
			strings.HasPrefix(action, "gate."),
			strings.HasPrefix(action, "exit."),
			strings.HasPrefix(action, "route."),
			strings.HasPrefix(action, "kernel."):
			tr := true
			restarts = &tr
		case strings.HasPrefix(action, "edge."):
			if action == "edge.pool.update_policy" || action == "edge.pool.retire_candidate" || action == "edge.pool.promote_candidate" || action == "edge.candidate.update" {
				if restarts == nil && !hasUnknown {
					f := false
					restarts = &f
				}
			} else {
				hasUnknown = true
				if restarts != nil && !*restarts {
					restarts = nil
				}
			}
		default:
			hasUnknown = true
			if restarts != nil && !*restarts {
				restarts = nil
			}
		}
	}
	scopeText := "未知"
	if len(scopes) > 0 {
		scopeText = strings.Join(scopes, " / ")
	}
	if d.GateID > 0 {
		if scopeText == "未知" {
			scopeText = "VPS #" + itoa(d.GateID)
		} else {
			scopeText += "（VPS #" + itoa(d.GateID) + "）"
		}
	}
	rollback := "未知"
	switch {
	case hasIrreversible:
		rollback = "含不可撤回步骤，执行前请核对影响范围"
	case hasHostRepair:
		rollback = "执行后复测未改善会自动回退；修改前备份保留在 VPS"
	case hasDriverSave:
		rollback = "保留旧驱动版本，可在驱动页一键回退"
	case restarts != nil && *restarts:
		rollback = "VPS 保留上一版生效配置，异常时可回滚或重新下发"
	case restarts != nil && !*restarts:
		rollback = "可在控制台直接修改还原或重新提交草稿"
	}
	return &DraftImpact{RestartsKernel: restarts, Scope: scopeText, Rollback: rollback}
}

// DraftOrigin 定义草稿的五态来源枚举，彻底取代旧的双源 source 字符串。
type DraftOrigin string

const (
	DraftOriginAdminChat       DraftOrigin = "admin_chat"
	DraftOriginConsole         DraftOrigin = "console"
	DraftOriginSecurityEvent   DraftOrigin = "security_event"
	DraftOriginOpsAnalysis     DraftOrigin = "ops_analysis"
	DraftOriginLayaRemediation DraftOrigin = "laya_remediation"
)

var errInvalidDraftOrigin = errors.New("invalid_draft_origin")

type draftOriginPolicy struct {
	CapScope         string
	NeedsLayaRejudge bool
	AllowAutoApply   bool
}

// draftPolicy 是 Draft.Origin 权限范围、执行前 Laya 复判与自动执行资格的唯一真源。
// 空值或未知 origin 一律硬拒绝 invalid_draft_origin，绝不默认回落。
func draftPolicy(origin DraftOrigin) (draftOriginPolicy, error) {
	switch origin {
	case DraftOriginAdminChat:
		return draftOriginPolicy{CapScope: "dsh", NeedsLayaRejudge: false, AllowAutoApply: false}, nil
	case DraftOriginConsole:
		return draftOriginPolicy{CapScope: "dsh", NeedsLayaRejudge: false, AllowAutoApply: false}, nil
	case DraftOriginSecurityEvent:
		return draftOriginPolicy{CapScope: "analysis", NeedsLayaRejudge: true, AllowAutoApply: true}, nil
	case DraftOriginOpsAnalysis:
		return draftOriginPolicy{CapScope: "observation", NeedsLayaRejudge: true, AllowAutoApply: false}, nil
	case DraftOriginLayaRemediation:
		return draftOriginPolicy{CapScope: "laya_remediation", NeedsLayaRejudge: true, AllowAutoApply: false}, nil
	default:
		return draftOriginPolicy{}, fmt.Errorf("%w: %q", errInvalidDraftOrigin, string(origin))
	}
}

func canApplyDraft(d *Draft) error {
	if d == nil {
		return errInvalidDraftOrigin
	}
	if _, err := draftPolicy(d.Origin); err != nil {
		return err
	}
	if d.Status != "passed" {
		return errors.New("draft_not_passed")
	}
	return nil
}

func settingsHash(m map[string]any) string {
	b, _ := json.Marshal(m)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func (s *Server) saveDraft(ctx context.Context, d *Draft) error {
	if d == nil {
		return errInvalidDraftOrigin
	}
	if _, err := draftPolicy(d.Origin); err != nil {
		return err
	}
	b, err := json.Marshal(d)
	if err != nil {
		return err
	}
	if err := s.Store.KV.Set(ctx, draftPrefix+d.ID, string(b), draftTTL); err != nil {
		return err
	}
	s.notifyConsole("drafts", "")
	return nil
}

func (s *Server) loadDraft(ctx context.Context, id string) (*Draft, error) {
	if id == "" || len(id) > 64 {
		return nil, errors.New("draft_not_found")
	}
	raw, ok, err := s.Store.KV.Get(ctx, draftPrefix+id)
	if err != nil || !ok {
		return nil, errors.New("draft_not_found")
	}
	var d Draft
	if err = json.Unmarshal([]byte(raw), &d); err != nil {
		return nil, err
	}
	if _, err := draftPolicy(d.Origin); err != nil {
		return nil, err
	}
	return &d, nil
}

// pendingDrafts 返回等待确认的草稿（旧到新），控制台据此依次弹出确认窗。
func (s *Server) pendingDrafts(ctx context.Context) ([]*Draft, error) {
	keys, err := s.Store.KV.Keys(ctx, draftPrefix, 500)
	if err != nil {
		return nil, err
	}
	var out []*Draft
	for _, k := range keys {
		d, err := s.loadDraft(ctx, strings.TrimPrefix(k, draftPrefix))
		if err != nil || d.Status != "passed" {
			continue
		}
		// 正在执行的草稿不再弹确认窗
		if _, applying, _ := s.Store.KV.Get(ctx, draftApplying+d.ID); !applying {
			out = append(out, d)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	if len(out) > maxDraftsLimit {
		out = out[:maxDraftsLimit]
	}
	return out, nil
}

func (s *Server) listDrafts(c *gin.Context) {
	list, err := s.pendingDrafts(c.Request.Context())
	if err != nil {
		failInternal(c, 503, "draft_unavailable", err)
		return
	}
	if list == nil {
		list = []*Draft{}
	}
	status, gateID := c.Query("ops_status"), 0
	if raw := c.Query("gate_id"); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v <= 0 {
			failure(c, 400, "invalid_query")
			return
		}
		gateID = v
	}
	if status != "" || gateID > 0 {
		filtered := make([]*Draft, 0, len(list))
		for _, d := range list {
			if status != "" && d.OpsStatus != status {
				continue
			}
			if gateID > 0 && d.GateID != gateID {
				continue
			}
			filtered = append(filtered, d)
		}
		list = filtered
	}
	for _, d := range list {
		d.Impact = computeDraftImpact(d)
	}
	c.JSON(200, gin.H{"drafts": list})
}

func (s *Server) getDraft(c *gin.Context) {
	d, err := s.loadDraft(c.Request.Context(), c.Param("id"))
	if err != nil {
		if errors.Is(err, errInvalidDraftOrigin) {
			failDetail(c, 422, "invalid_draft_origin", "草稿来源无效或已失效，请重新生成", nil)
			return
		}
		failure(c, 404, "draft_not_found")
		return
	}
	d.Impact = computeDraftImpact(d)
	c.JSON(200, d)
}

func (s *Server) discardDraft(c *gin.Context) {
	ctx := c.Request.Context()
	d, err := s.loadDraft(ctx, c.Param("id"))
	if err != nil {
		if errors.Is(err, errInvalidDraftOrigin) {
			failDetail(c, 422, "invalid_draft_origin", "草稿来源无效或已失效，请重新生成", nil)
			return
		}
		failure(c, 404, "draft_not_found")
		return
	}
	if _, applying, err := s.Store.KV.Get(ctx, draftApplying+d.ID); err != nil {
		failInternal(c, 503, "draft_unavailable", err)
		return
	} else if applying {
		failDetail(c, 409, "draft_applying", "这份草稿正在执行，结束后会提示结果", nil)
		return
	}
	if err := s.Store.KV.Del(ctx, draftPrefix+d.ID); err != nil {
		failInternal(c, 503, "draft_unavailable", err)
		return
	}
	s.notifyConsole("drafts", "")
	s.markOpsRecord(ctx, d, "discarded", "管理员放弃了草稿")
	for _, st := range d.Steps {
		if st.Action == "defense.block" {
			s.markEvent(ctx, intArg(st.Args, "event_id"), "dismissed", "")
		}
	}
	s.audit(c, "ai.discard", d.Kind+":"+d.ID, "ok")
	s.recordDraft(ctx, d, draftDiscarded, "", nil, nil)
	c.Status(204)
}

// applyDraft 只接受已通过试运行且 origin 合法的草稿，按拓扑顺序执行。
func (s *Server) applyDraft(c *gin.Context) {
	d, err := s.loadDraft(c.Request.Context(), c.Param("id"))
	if err != nil {
		if errors.Is(err, errInvalidDraftOrigin) {
			failDetail(c, 422, "invalid_draft_origin", "草稿来源无效或已失效，请重新生成", nil)
			return
		}
		failure(c, 404, "draft_not_found")
		return
	}
	if err := canApplyDraft(d); err != nil {
		if errors.Is(err, errInvalidDraftOrigin) {
			failDetail(c, 422, "invalid_draft_origin", "草稿来源无效或已失效，请重新生成", nil)
			return
		}
		failure(c, 409, "draft_not_passed")
		return
	}
	// 确认在后台任务里执行，可能要几分钟：期间同一份草稿不能再确认一次（如刷新页面后确认窗又弹出来）
	key := draftApplying + d.ID
	if ok, err := s.Store.KV.SetNX(c.Request.Context(), key, "1", 30*time.Minute); err != nil || !ok {
		failDetail(c, 409, "draft_applying", "这份草稿正在执行，结束后会提示结果", nil)
		return
	}
	defer s.Store.KV.Del(context.WithoutCancel(c.Request.Context()), key)
	s.notifyConsole("drafts", "")
	s.applyActionDraft(c, d)
}

// TestNodeSettings 以给定参数实测某节点（不保存）；供端到端测试与内部调用。
func (s *Server) TestNodeSettings(ctx context.Context, nodeID int, settings map[string]any) (map[string]any, error) {
	n, err := s.Store.Ent.Node.Get(ctx, nodeID)
	if err != nil {
		return nil, err
	}
	return s.testNode(ctx, n, settings)
}

// dropLegacyAIProvider 删除旧版的 Claude / GPT 模型服务配置：AI 改由托管的 dsh 提供，Key 只保存在 dsh 里。
func (s *Server) dropLegacyAIProvider(ctx context.Context) {
	n, err := s.Store.Ent.Setting.Delete().Where(setting.KeyEQ("ai-provider")).Exec(ctx)
	if err == nil && n > 0 {
		_, _ = s.Store.Ent.Audit.Create().SetAction("ai.provider.delete").SetTarget("migrated-to-dsh").SetResult("ok").Save(ctx)
	}
}
