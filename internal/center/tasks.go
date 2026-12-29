package center

import (
	"errors"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"
)

// taskLog 记录周期任务的失败：同一项任务原因不变时只记一次日志，原因变了或恢复了再记一次，每分钟运行也不刷屏。
// 正在失败的任务同时进管理员通知（写原因与从什么时候开始失败），恢复后通知自动消失。
// 订阅源刷新、自动备份、证书续签的结果记在各自的对象上并显示，不重复进通知。
type taskLog struct {
	mu      sync.Mutex
	failing map[string]taskFailure
	healthy map[string]time.Time
}

type taskFailure struct {
	msg     string
	since   time.Time
	updated time.Time
}

// taskAlertTTL 登记一次性/低频事件告警的过期时长（自最近一次失败 updated 起算）。
// 没有固定周期复跑、也没有必定触发的恢复动作的键在此登记，防止单次失败后告警永挂。
var taskAlertTTL = map[string]time.Duration{
	"auto-optimize-adoption-save":   24 * time.Hour,
	"auto-optimize-alert-delivery":  24 * time.Hour,
	"auto-optimize-exec":            24 * time.Hour,
	"auto-optimize-outcome":         24 * time.Hour,
	"auto-optimize-save":            24 * time.Hour,
	"certificate-alert-delivery":    24 * time.Hour,
	"edge-offer-record":             24 * time.Hour,
	"subscription-source-refresh":   24 * time.Hour,
	"subscription-source-reprobe":   24 * time.Hour,
	"worker-communication-shutdown": 24 * time.Hour,
	"client-geo-reject-audit":       24 * time.Hour,
}

func (t *taskLog) lockAndPrune(now time.Time) {
	t.mu.Lock()
	t.pruneExpiredLocked(now)
}

func (t *taskLog) pruneExpiredLocked(now time.Time) {
	for task, f := range t.failing {
		ttl, ok := taskAlertTTL[task]
		if !ok || ttl <= 0 {
			continue
		}
		last := f.updated
		if last.IsZero() {
			last = f.since
		}
		if now.Sub(last) >= ttl {
			delete(t.failing, task)
		}
	}
}

// taskLabels 是要进通知的周期任务（没有别的地方显示它们的结果）。
var taskLabels = map[string]string{
	"worker.maintenance":              "VPS 任务维护",
	"worker-projection":               "同步 VPS 任务结果",
	"worker-leases":                   "回收 VPS 任务租约",
	"legacy-action-expiry":            "处理已超时的 VPS 动作",
	"legacy-running-orphan-reconcile": "对账失去关联的 VPS 动作",
	"worker-retention":                "清理 VPS 任务历史",
	"worker-communication":            "保存 VPS 通信统计",
	"retention-policy":                "读取运维保留策略",
	"expired-kv":                      "清理过期键值",
	"credential-reconcile":            "对账节点凭据",
	"automatic-protection-notify":     "通知管理员安全临时收紧",
	"subscription-timeline":           "保存订阅处理时间线",
	"subscription-cache-invalidation": "更新订阅组缓存版本",
	"subscription-source-result":      "保存订阅源处理结果",
	"account-grant-sync":              "同步账户套餐授权",
	"resource-samples":                "保存资源观测",
	"gate-presence-checkpoint":        "保存 VPS 离线时间",
	"reset-usage":                     "按月清零用量",
	"check-alerts":                    "离线与额度提醒",
	"observe-security":                "整理安全事件",
	"observe-text":                    "观察点判断与分析",
	"observation-producer":            "保存观察点事件",
	"reclaim-budgets":                 "回收离线 VPS 的额度",
	"prune-samples":                   "清理过期的观测记录",
	"maintenance-lock":                "获取周期任务锁",
	"ops-record-read":                 "读取运维记录",
	"ops-record-save":                 "保存运维记录",
	"auto-optimize-revoke-save":       "保存自优化撤销结果",
	"auto-optimize-audit":             "保存自优化审计",
	"draft-read":                      "读取待确认草稿",
	"draft-audit":                     "保存草稿撤回审计",
	"draft-lock-release":              "释放草稿执行标记",
	"ops-audit":                       "保存运维自动处置审计",
	"auto-block-index":                "更新自动封禁索引",
	"ai-route-patrol":                 "巡检 AI 线路",
	"asset-distribution-record":       "保存资源分发记录",
	"asset-relay-close":               "关闭资源中继会话",
	"auto-optimize-adoption-save":     "保存自优化采纳记录",
	"auto-optimize-alert-delivery":    "投递自优化告警",
	"auto-optimize-exec":              "执行自优化任务",
	"auto-optimize-outcome":           "保存自优化结果",
	"auto-optimize-save":              "保存自优化记录",
	"certificate-alert-delivery":      "投递证书告警",
	"client-geo-reject-audit":         "保存客户端地区拦截审计",
	"daily-traffic":                   "保存每日流量统计",
	"edge-offer-record":               "保存优选入口下发记录",
	"gate-config-audit-dedupe":        "保存 VPS 配置审计去重标记",
	"gate-config-record":              "保存 VPS 配置应用记录",
	"gate-confirm-budgets":            "确认 VPS 流量预算",
	"gate-rebalance-user":             "重平衡 VPS 用户预算",
	"kernel-catalog":                  "读取内核目录",
	"node-probe-history":              "保存节点实测历史",
	"node-rates":                      "保存节点速率观测",
	"observe-path-probes":             "保存节点路径探测观测",
	"proxy-group-prune":               "清理订阅组失效成员",
	"refresh-source-exits":            "刷新订阅源出口",
	"rollout-advance":                 "推进灰度发布",
	"subscription-output-cache":       "保存订阅输出缓存",
	"subscription-raw-cache":          "保存订阅源原始缓存",
	"subscription-source-empty":       "更新订阅源空节点提醒",
	"subscription-source-refresh":     "后台刷新订阅源",
	"subscription-source-reprobe":     "后台补测订阅源",
	"tombstone-applied":               "标记已应用删除墓碑",
	"uot-drain-cred-sync":             "UoT 排空后同步节点凭据",
	"worker-communication-shutdown":   "关停前刷写 VPS 通信统计",
	"driver-read":                     "读取内核驱动",
	"object-health-exit":              "保存出口健康状态",
	"exit-notify":                     "通知 VPS 刷新出口配置",
	"exit-probe-save":                 "保存出口探测结果",
	"object-health-probe":             "保存探测健康状态",
	"asset-prepare":                   "准备资源分发文件",
	"revoke-cred-sync":                "撤销 VPS 后同步凭据",
	"route-cred-sync":                 "路由变更后同步凭据",
	"source-notify":                   "通知 VPS 刷新订阅源出口",
	"source-exit":                     "刷新订阅源出口",
	"observe-edge-rates":              "评估优选入口速率观测",
	"materialize-edge-scores":         "汇总优选入口评分",
	"sync-edge-feeds":                 "同步优选入口数据源",
	"ai-optimization":                 "执行 AI 优化巡检",
	"admin-all-nodes":                 "同步管理员全节点授权",
	"internal-test-credentials":       "清理内部实测凭据",
	"rollup-history":                  "汇总历史统计",
	"rollout-timeout":                 "检查灰度发布超时",
	"migrate-group-interval-300":      "迁移分组测速间隔",
	"migrate-scenario-v2-groups":      "迁移场景分组配置",
	"exit-shaper-rebalance":           "重平衡出口限速配额",
	"prune-orphan-sub-snapshots":      "清理孤儿订阅快照",
	"cf-ranges-refresh":               "刷新 Cloudflare IP 段",
	"observation-analysis-retention":  "清理观测分析历史",
	"audit-retention":                 "清理审计日志历史",
	"subscription-cache-retention":    "清理订阅缓存预留",
	"laya-host-retention":             "清理 Laya 托管历史",
	"asset-relay-retention":           "清理资源中继会话",
	"kernel-archive-retention":        "清理内核归档缓存",
	"observation-text-retention":      "清理文本观测历史",
	"ai-usage-retention":              "清理 AI 用量历史",
	"object-health-retention":         "清理对象健康历史",
}

func (t *taskLog) note(task string, err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now()
	if t.failing == nil {
		t.failing = map[string]taskFailure{}
	}
	t.pruneExpiredLocked(now)
	prev, failing := t.failing[task]
	if err == nil {
		if t.healthy == nil {
			t.healthy = map[string]time.Time{}
		}
		t.healthy[task] = now
	}
	switch {
	case err == nil && failing:
		delete(t.failing, task)
		slog.Info("task recovered", "task", task)
	case err != nil:
		msg := sanitizeReasonError(err)
		if !failing {
			prev.since = now
		}
		if msg != prev.msg {
			slog.Error("task failed", "task", task, "err", msg)
		}
		t.failing[task] = taskFailure{msg: msg, since: prev.since, updated: now}
	}
}

// notices 返回正在失败的周期任务。通知 id 带开始失败的时间：恢复后再失败会重新提示。
func (t *taskLog) notices() []Notice {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.pruneExpiredLocked(time.Now())
	var out []Notice
	for task, f := range t.failing {
		label, ok := taskLabels[task]
		if !ok {
			continue
		}
		out = append(out, Notice{
			ID: "task-failed:" + task + ":" + f.since.UTC().Format(time.RFC3339), Level: "warn",
			Title:  "周期任务「" + label + "」失败",
			Detail: f.msg,
			Extra:  map[string]any{"reason": "从 " + f.since.Local().Format("01-02 15:04") + " 开始失败，每分钟重试一次；恢复后这条通知自动消失。", "since": f.since.UTC()},
		})
	}
	sort.Slice(out, func(i, k int) bool { return out[i].ID < out[k].ID })
	return out
}

type maintenanceSteps struct {
	report *taskLog
	failed []string
	err    error
}

func (s *maintenanceSteps) note(name string, err error) {
	s.report.note(name, err)
	if err != nil {
		s.failed = append(s.failed, name)
		s.err = errors.Join(s.err, err)
	}
}

func (s *maintenanceSteps) failedSteps() slog.Value {
	if len(s.failed) == 0 {
		return slog.AnyValue([]string{})
	}
	return slog.AnyValue(s.failed)
}

func (t *taskLog) taskRecovered(alertID string, since time.Time) bool {
	name := strings.TrimPrefix(alertID, alertTask+":task:")
	t.mu.Lock()
	defer t.mu.Unlock()
	t.pruneExpiredLocked(time.Now())
	_, failing := t.failing[name]
	return !failing && !t.healthy[name].Before(since)
}

func workerMaintenanceStep(name string) bool {
	switch name {
	case "worker-projection", "worker-leases", "legacy-action-expiry", "legacy-running-orphan-reconcile", "worker-retention", "worker-communication", "retention-policy":
		return true
	}
	return false
}
