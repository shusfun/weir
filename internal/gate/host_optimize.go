package gate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/shusfun/weir/packages/contracts"
)

type optimizeRollback struct {
	key  string
	undo func(context.Context) error
}

// optimizeHost 先全量白名单校验，再在 sysctlMu 下顺序执行「备份 → 应用 → 复测」。
// 任一项失败即按倒序回退已应用的全部项（回退写原值，不过白名单），最后附现场体检。
func (h *Helper) optimizeHost(ctx context.Context, task contracts.HostOptimizeTask) contracts.HostOptimizeResult {
	res := contracts.HostOptimizeResult{
		Applied: []contracts.HostOptimizeStep{},
	}
	if len(task.Items) == 0 || len(task.Items) > len(contracts.HostNetworkProfile)+1 {
		res.Errors = append(res.Errors, contracts.HostOptimizeError{
			Stage: "apply",
			Error: "调优项数量无效",
		})
		return res
	}
	seen := make(map[string]bool, len(task.Items))
	for _, it := range task.Items {
		if !contracts.HostRepairAllowed(it.Key, it.Value) || it.Key == "dns.resolvers" || it.Key == "dns.recheck" {
			res.Errors = append(res.Errors, contracts.HostOptimizeError{
				Key:   it.Key,
				Stage: "apply",
				Error: fmt.Sprintf("不允许修改 %s", it.Key),
			})
			return res
		}
		if seen[it.Key] {
			res.Errors = append(res.Errors, contracts.HostOptimizeError{
				Key:   it.Key,
				Stage: "apply",
				Error: fmt.Sprintf("重复的调优项 %s", it.Key),
			})
			return res
		}
		seen[it.Key] = true
	}

	h.sysctlMu.Lock()
	defer h.sysctlMu.Unlock()

	var rollbacks []optimizeRollback
	var sysctlToPersist []contracts.HostRepairTask

	// 回退不能跟着请求超时一起被取消，否则会把已改的项留在半成品状态。
	undoCtx := context.WithoutCancel(ctx)
	rollbackAll := func() {
		for i := len(rollbacks) - 1; i >= 0; i-- {
			rb := rollbacks[i]
			if err := rb.undo(undoCtx); err != nil {
				res.Errors = append(res.Errors, contracts.HostOptimizeError{
					Key:   rb.key,
					Stage: "rollback",
					Error: err.Error(),
				})
			}
			res.RolledBack = append(res.RolledBack, rb.key)
		}
	}

	for _, it := range task.Items {
		switch it.Key {
		case "tc.qdisc":
			prev, after, backup, stage, err := h.applyQdisc(ctx, it.Value)
			if err != nil {
				res.Errors = append(res.Errors, contracts.HostOptimizeError{
					Key:   it.Key,
					Stage: stage,
					Error: err.Error(),
				})
				rollbackAll()
				res.Health = readHostHealth()
				return res
			}
			res.Applied = append(res.Applied, contracts.HostOptimizeStep{
				Key:    it.Key,
				Before: prev,
				After:  after,
				Live:   true,
			})
			bk := backup
			rollbacks = append(rollbacks, optimizeRollback{
				key:  it.Key,
				undo: func(c context.Context) error { return rollbackQdisc(c, bk) },
			})

		case "net.tcpmss":
			prev, after, backup, stage, err := h.applyTCPMSS(ctx, it.Value)
			// 中心按上次样本的 MTU 决定是否追加钳制；网卡实际 MTU 已不小于 1500 时跳过这一项，不能拖累整单回退。
			var notNeeded *tcpmssNotNeededError
			if errors.As(err, &notNeeded) {
				continue
			}
			if err != nil {
				res.Errors = append(res.Errors, contracts.HostOptimizeError{
					Key:   it.Key,
					Stage: stage,
					Error: err.Error(),
				})
				rollbackAll()
				res.Health = readHostHealth()
				return res
			}
			res.Applied = append(res.Applied, contracts.HostOptimizeStep{
				Key:    it.Key,
				Before: prev,
				After:  after,
				Live:   true,
			})
			bk := backup
			rollbacks = append(rollbacks, optimizeRollback{
				key:  it.Key,
				undo: func(c context.Context) error { return rollbackTCPMSS(c, bk) },
			})

		default:
			if it.Key == "net.ipv4.tcp_congestion_control" && it.Value == "bbr" {
				avail, err := os.ReadFile(h.sysctlPath("net.ipv4.tcp_available_congestion_control"))
				if err != nil || !slices.Contains(strings.Fields(string(avail)), "bbr") {
					if modErr := h.loadKernelModule(ctx, "tcp_bbr"); modErr != nil {
						res.Errors = append(res.Errors, contracts.HostOptimizeError{
							Key:   it.Key,
							Stage: "apply",
							Error: fmt.Sprintf("加载内核模块 tcp_bbr 失败：%v", modErr),
						})
						rollbackAll()
						res.Health = readHostHealth()
						return res
					}
				}
			}
			if it.Key == "net.core.default_qdisc" && it.Value == "fq" {
				_ = h.loadKernelModule(ctx, "sch_fq")
			}

			sysFile := h.sysctlPath(it.Key)
			current, err := os.ReadFile(sysFile)
			if err != nil {
				res.Errors = append(res.Errors, contracts.HostOptimizeError{
					Key:   it.Key,
					Stage: "apply",
					Error: fmt.Sprintf("读不到当前值：%v", err),
				})
				rollbackAll()
				res.Health = readHostHealth()
				return res
			}
			if h.P.Data != "" {
				if err := os.MkdirAll(h.P.Data, 0750); err != nil {
					res.Errors = append(res.Errors, contracts.HostOptimizeError{
						Key:   it.Key,
						Stage: "apply",
						Error: err.Error(),
					})
					rollbackAll()
					res.Health = readHostHealth()
					return res
				}
				backupFile := filepath.Join(h.P.Data, "sysctl-backup-"+strings.ReplaceAll(it.Key, ".", "-"))
				if err := os.WriteFile(backupFile, current, 0600); err != nil {
					res.Errors = append(res.Errors, contracts.HostOptimizeError{
						Key:   it.Key,
						Stage: "apply",
						Error: err.Error(),
					})
					rollbackAll()
					res.Health = readHostHealth()
					return res
				}
			}
			if err := os.WriteFile(sysFile, []byte(it.Value+"\n"), 0644); err != nil {
				_ = os.WriteFile(sysFile, current, 0644)
				res.Errors = append(res.Errors, contracts.HostOptimizeError{
					Key:   it.Key,
					Stage: "apply",
					Error: err.Error(),
				})
				rollbackAll()
				res.Health = readHostHealth()
				return res
			}
			time.Sleep(50 * time.Millisecond)
			got, err := os.ReadFile(sysFile)
			if err != nil || normalizeSysctlValue(string(got)) != normalizeSysctlValue(it.Value) {
				_ = os.WriteFile(sysFile, current, 0644)
				msg := ""
				if err != nil {
					msg = err.Error()
				} else {
					msg = fmt.Sprintf("复测仍是 %s", strings.TrimSpace(string(got)))
				}
				res.Errors = append(res.Errors, contracts.HostOptimizeError{
					Key:   it.Key,
					Stage: "verify",
					Error: msg,
				})
				rollbackAll()
				res.Health = readHostHealth()
				return res
			}
			res.Applied = append(res.Applied, contracts.HostOptimizeStep{
				Key:    it.Key,
				Before: strings.TrimSpace(string(current)),
				After:  strings.TrimSpace(string(got)),
				Live:   true,
			})
			sysctlToPersist = append(sysctlToPersist, it)
			orig := append([]byte(nil), current...)
			path := sysFile
			rollbacks = append(rollbacks, optimizeRollback{
				key:  it.Key,
				undo: func(context.Context) error { return os.WriteFile(path, orig, 0644) },
			})
		}
	}

	if err := h.persistSysctlBatch(sysctlToPersist); err != nil {
		res.Errors = append(res.Errors, contracts.HostOptimizeError{
			Stage: "apply",
			Error: fmt.Sprintf("写入持久配置失败：%v", err),
		})
		rollbackAll()
		res.Health = readHostHealth()
		return res
	}

	res.OK = true
	res.Health = readHostHealth()
	return res
}

// hostHealth 经 helper 现场重读一次宿主网络体检，返回 {"health": contracts.HealthCheck}。
func (a *Agent) hostHealth(ctx context.Context) (map[string]any, error) {
	if a.helper == nil {
		return nil, errors.New("helper unavailable")
	}
	h, err := a.helper.HostHealth(ctx)
	if err != nil {
		return nil, err
	}
	return map[string]any{"health": h}, nil
}

// hostOptimize 把 HostOptimizeTask 交给 helper（root）执行，返回 contracts.HostOptimizeResult 的 map 形式。
func (a *Agent) hostOptimize(ctx context.Context, p map[string]any) (map[string]any, error) {
	if a.helper == nil {
		return nil, errors.New("helper unavailable")
	}
	var task contracts.HostOptimizeTask
	if err := convert(p, &task); err != nil {
		return nil, err
	}
	res, err := a.helper.OptimizeHost(ctx, task)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(res)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	if !res.OK {
		msg := "调优失败，已按备份回退"
		if len(res.Errors) > 0 && res.Errors[0].Error != "" {
			msg = res.Errors[0].Error
		}
		return out, errors.New(msg)
	}
	return out, nil
}
