package gate

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/shusfun/weir/packages/contracts"
)

// Counter 是某凭据的累计字节数。
type Counter struct {
	Up   int64 `json:"up"`
	Down int64 `json:"down"`
}

// State 是 Agent 的本地状态，原子写入 <Data>/state.json。中心离线时依靠它继续执行额度与到期。
type State struct {
	CoreLast             map[string]map[string]Counter          `json:"core_last,omitempty"`
	MeterTrace           string                                 `json:"meter_trace,omitempty"`
	Domains              map[string]contracts.DomainObservation `json:"domains,omitempty"`
	DomainCoverage       map[string]contracts.DomainCoverage    `json:"domain_coverage,omitempty"`
	RuleCounters         map[string]RuleCounter                 `json:"rule_counters,omitempty"`
	CoreInstances        map[string]string                      `json:"core_instances,omitempty"`
	Revoked              bool                                   `json:"revoked,omitempty"`
	CorePIDs             map[string]int                         `json:"core_pids,omitempty"`
	PendingMeter         *contracts.MeterReport                 `json:"pending_meter,omitempty"`
	AcknowledgedEpoch    string                                 `json:"acknowledged_epoch,omitempty"`
	Acknowledged         map[string]Counter                     `json:"acknowledged,omitempty"`
	Config               *contracts.GateConfig                  `json:"config,omitempty"` // 最后一份成功应用的配置
	Applied              int64                                  `json:"applied"`
	Epoch                string                                 `json:"epoch"` // 本地计量纪元；状态丢失时换新，中心据此从零起算
	Seq                  int64                                  `json:"seq"`
	Totals               map[string]Counter                     `json:"totals"`   // 本纪元内各凭据累计（单调递增）
	Last                 map[string]Counter                     `json:"last"`     // 上一次的内核原始读数
	Baseline             map[string]int64                       `json:"baseline"` // 收到配置时各用户的本地累计
	Signature            string                                 `json:"signature"`
	CorruptReportedEpoch string                                 `json:"corrupt_reported_epoch,omitempty"` // 损坏上报被中心确认时对应的本地纪元；确认后保留隔离文件留档但不再重复触发恢复
	corruptRecovery      bool                                   `json:"-"`                                // 不落盘：本次启动处于状态损坏恢复流程，确认前禁止应用配置
	corruptReason        string                                 `json:"-"`                                // 不落盘：待上报的损坏原因（脱敏摘要）
}

func (st *State) absorbKernel(name string, pid int, instance string, raw map[string]Counter) bool {
	if st.CorePIDs == nil {
		st.CorePIDs = map[string]int{}
	}
	if st.CoreInstances == nil {
		st.CoreInstances = map[string]string{}
	}
	previous := st.CorePIDs[name]
	changed := previous != 0 && previous != pid
	if prior := st.CoreInstances[name]; prior != "" && instance != "" {
		changed = prior != instance
	}
	if st.CoreLast == nil {
		st.CoreLast = map[string]map[string]Counter{}
	}
	if st.CoreLast[name] == nil {
		st.CoreLast[name] = map[string]Counter{}
	}
	st.absorbInto(raw, changed, st.CoreLast[name])
	st.CorePIDs[name] = pid
	st.CoreInstances[name] = instance
	return changed
}

// A report remains immutable until the center acknowledges its exact epoch
// and sequence. Baselines survive restarts alongside the pending report.
func (st *State) prepareMeter(fresh bool) contracts.MeterReport {
	if st.PendingMeter != nil {
		return *st.PendingMeter
	}
	rep := contracts.MeterReport{Protocol: 2, Revision: st.Applied, Epoch: st.Epoch, Seq: st.Seq, Status: "fresh"}
	if !fresh {
		rep.Status = "unavailable"
	}
	rep.Partial = st.AcknowledgedEpoch == st.Epoch
	for key, total := range st.Totals {
		previous, ok := st.Acknowledged[key]
		if rep.Partial && ok && previous == total {
			continue
		}
		rep.Usage = append(rep.Usage, contracts.MeterSample{StatsKey: key, Up: total.Up, Down: total.Down})
	}
	for _, row := range st.RuleCounters {
		rep.Rules = append(rep.Rules, row.Sample)
	}
	st.domainReport(&rep)
	sort.Slice(rep.Rules, func(i, j int) bool {
		if rep.Rules[i].Engine == rep.Rules[j].Engine {
			return rep.Rules[i].RuleID < rep.Rules[j].RuleID
		}
		return rep.Rules[i].Engine < rep.Rules[j].Engine
	})
	sort.Slice(rep.Usage, func(i, j int) bool { return rep.Usage[i].StatsKey < rep.Usage[j].StatsKey })
	st.PendingMeter = &rep
	return rep
}

func (st *State) acknowledgeMeter(ack contracts.MeterAck) error {
	pending := st.PendingMeter
	if pending == nil || !ack.Accepted || ack.Epoch != pending.Epoch || ack.Seq != pending.Seq {
		return errors.New("meter acknowledgement does not match pending report")
	}
	if !pending.Partial || st.AcknowledgedEpoch != pending.Epoch || st.Acknowledged == nil {
		st.Acknowledged = map[string]Counter{}
	}
	for _, sample := range pending.Usage {
		st.Acknowledged[sample.StatsKey] = Counter{Up: sample.Up, Down: sample.Down}
	}
	st.AcknowledgedEpoch = pending.Epoch
	st.PendingMeter = nil
	return nil
}

func newEpoch() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return time.Now().UTC().Format("20060102") + "-" + hex.EncodeToString(b)
}

func newCenterAndState(cfg Config, path string) (*centerClient, State, error) {
	cc, err := newCenterClient(cfg)
	if err != nil {
		return nil, State{}, err
	}
	st, err := loadState(path)
	if err != nil {
		return nil, State{}, err
	}
	return cc, st, nil
}

func loadState(path string) (State, error) {
	var st State
	b, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			if qPath, ok := existingQuarantinedState(path); ok {
				log.Printf("operation=gate.state.load outcome=corrupt quarantined=%q reason=%q", filepath.Base(qPath), "prior_quarantine_present")
				return newCorruptRecoveryState(contracts.GateStateCorruptPrefix + "检测到隔离文件 " + filepath.Base(qPath) + "，已以新计量纪元继续运行"), nil
			}
			st = State{Epoch: newEpoch()}
		} else {
			log.Printf("operation=gate.state.load outcome=read_failed reason=%q", err.Error())
			return State{}, fmt.Errorf("gate state load: read failed: %w", err)
		}
	} else if err = json.Unmarshal(b, &st); err != nil {
		reason := redactStateCorruptReason(err)
		qPath, qErr := quarantineStateFile(path)
		if qErr != nil {
			log.Printf("operation=gate.state.load outcome=corrupt quarantine_error=%q reason=%q", redactStateCorruptReason(qErr), reason)
			return newCorruptRecoveryState(contracts.GateStateCorruptPrefix + "state.json 解码失败（隔离失败：" + redactStateCorruptReason(qErr) + "），已以新计量纪元继续运行"), nil
		}
		log.Printf("operation=gate.state.load outcome=corrupt quarantined=%q reason=%q", filepath.Base(qPath), reason)
		return newCorruptRecoveryState(contracts.GateStateCorruptPrefix + "已隔离为 " + filepath.Base(qPath) + "，并以新计量纪元继续运行（" + reason + "）"), nil
	} else if st.CorruptReportedEpoch == "" {
		if qPath, ok := existingQuarantinedState(path); ok {
			// A bare state.json may have been saved before the center acknowledged the corrupt report.
			log.Printf("operation=gate.state.load outcome=corrupt quarantined=%q reason=%q", filepath.Base(qPath), "prior_quarantine_unreported")
			st.corruptRecovery = true
			st.corruptReason = contracts.GateStateCorruptPrefix + "检测到未确认上报的隔离文件 " + filepath.Base(qPath) + "，继续运行，待中心确认"
		}
	}
	if st.Epoch == "" {
		st = State{
			Epoch:           newEpoch(),
			Revoked:         st.Revoked,
			corruptRecovery: st.corruptRecovery,
			corruptReason:   st.corruptReason,
		}
	}
	if st.Totals == nil {
		st.Totals = map[string]Counter{}
	}
	if st.Last == nil {
		st.Last = map[string]Counter{}
	}
	if st.CoreLast == nil {
		st.CoreLast = map[string]map[string]Counter{}
		if st.Config != nil {
			engines := map[int64]string{}
			for _, in := range st.Config.Inbounds {
				engines[in.ID] = in.Kernel
			}
			for _, c := range st.Config.Credentials {
				engine := engines[c.InboundID]
				if engine == "" {
					continue
				}
				if st.CoreLast[engine] == nil {
					st.CoreLast[engine] = map[string]Counter{}
				}
				if last, ok := st.Last[c.StatsKey]; ok {
					st.CoreLast[engine][c.StatsKey] = last
				}
			}
		}
	}
	if st.Baseline == nil {
		st.Baseline = map[string]int64{}
	}
	return st, nil
}

func (st *State) save(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	if err = os.WriteFile(path+".new", b, 0600); err != nil {
		return err
	}
	return os.Rename(path+".new", path)
}

// absorb 把内核原始累计读数并入本地累计。restarted 为真（内核 PID 变化）或读数回退时，
// 说明内核已重启、计数从零开始，新读数整份计入。
func (st *State) absorb(raw map[string]Counter, restarted bool) {
	st.absorbInto(raw, restarted, st.Last)
}
func (st *State) absorbInto(raw map[string]Counter, restarted bool, baseline map[string]Counter) {
	for key, r := range raw {
		last, tot := baseline[key], st.Totals[key]
		if restarted || r.Up < last.Up || r.Down < last.Down {
			tot.Up += r.Up
			tot.Down += r.Down
		} else {
			tot.Up += r.Up - last.Up
			tot.Down += r.Down - last.Down
		}
		st.Totals[key], baseline[key] = tot, r
	}
}

// localUsage 是该用户在本 Gate 上全部凭据的本地累计。
func (st *State) localUsage(cfg contracts.GateConfig, user string) int64 {
	var sum int64
	for _, c := range cfg.Credentials {
		if c.UserKey == user {
			t := st.Totals[c.StatsKey]
			sum += t.Up + t.Down
		}
	}
	return sum
}

// resetBaseline 在应用新配置时记录各用户的本地累计：此后本地新增用量叠加在中心下发的 Used 之上。
func (st *State) resetBaseline(cfg contracts.GateConfig) {
	st.Baseline = map[string]int64{}
	for user := range cfg.Budgets {
		st.Baseline[user] = st.localUsage(cfg, user)
	}
}

// 额度通知里的 Used 已包含中心刚确认的本地流量。只推进这部分基线，
// 保留尚未上报的本地增量；直接重置到当前计数会漏掉在途用量。
func (st *State) advanceBaseline(cfg contracts.GateConfig) {
	next := make(map[string]int64, len(cfg.Budgets))
	for user, budget := range cfg.Budgets {
		local := st.localUsage(cfg, user)
		previous, ok := st.Config.Budgets[user]
		if !ok || budget.Used < previous.Used {
			next[user] = local
			continue
		}
		base := min(local, st.Baseline[user])
		next[user] = base + min(local-base, budget.Used-previous.Used)
	}
	st.Baseline = next
}

// exhausted 返回在本 Gate 上额度已用尽的用户（中心已记账用量 + 收到配置后的本地新增 ≥ 已分配额度）。
func (st *State) exhausted(cfg contracts.GateConfig) map[string]bool {
	out := map[string]bool{}
	for user, b := range cfg.Budgets {
		if b.Unlimited {
			continue
		}
		used := b.Used + st.localUsage(cfg, user) - st.Baseline[user]
		if used >= b.Allocated {
			out[user] = true
		}
	}
	return out
}

// signature 标识「此刻应下发的凭据集合」：到了生效 / 到期时间或额度变化导致集合变化时，Agent 在本地重建配置。
func signature(cfg contracts.GateConfig, now time.Time, exhausted map[string]bool) string {
	var keys []string
	for _, c := range cfg.Credentials {
		if c.Revoke != "" || !c.InWindow(now) {
			continue
		}
		if !c.Internal && exhausted[c.UserKey] {
			continue
		}
		keys = append(keys, c.StatsKey)
	}
	sort.Strings(keys)
	return strings.Join(keys, ",")
}
