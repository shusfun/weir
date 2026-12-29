package center

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store/ent"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/internal/store/ent/route"
	"github.com/shusfun/weir/internal/taskqueue"
	"github.com/shusfun/weir/packages/contracts"
)

// 第二档出口连接治理：max_concurrency > 0 的 SOCKS5 出口经每台入口 Gate 的回环准入器连上游。
// 一个出口的总并发由引用它的入口 Gate 分摊：pinned 出口整份给绑定 Gate；不限入口的按近 1 小时
// 实际需求比例分，每台至少一个下限。分摊快照持久化，只有成员或配置变化、或份额变化 ≥ 20% 且
// 距上次重算 ≥ 10 分钟时才重算并推进相关 Gate 的配置版本，避免需求抖动引起频繁下发。
const (
	exitShaperPortKind          = "gate-exit-shaper-ports"
	exitShaperQuotaKind         = "exit-shaper-quota"
	exitShaperMinShare          = 2
	exitShaperRebalanceCooldown = 10 * time.Minute
	// 份额相对变化达到 1/exitShaperRebalanceDivisor（20%）才值得重新下发。
	exitShaperRebalanceDivisor = 5
	ruleOutboundIDBase         = int64(1) << 40
)

var exitShaperKeys = []string{"max_concurrency", "queue_ms", "idle_evict_sec"}

type exitShaperFields struct {
	MaxConcurrency int
	QueueMS        int
	IdleEvictSec   int
}

func exitShaperFieldsOf(e *ent.Exit) exitShaperFields {
	if e == nil {
		return exitShaperFields{QueueMS: contracts.DefaultExitShaperQueueMS, IdleEvictSec: contracts.DefaultExitShaperIdleSec}
	}
	return exitShaperFields{MaxConcurrency: e.MaxConcurrency, QueueMS: e.QueueMs, IdleEvictSec: e.IdleEvictSec}
}

func hasExitShaperKey(req map[string]json.RawMessage) bool {
	for _, k := range exitShaperKeys {
		if _, ok := req[k]; ok {
			return true
		}
	}
	return false
}

// parseExitShaperInput 把请求里的三个字段合并到现值上并校验；kind 是保存后的出口类型。
// 返回的错误是 failErr 可识别的「代码: 说明」形式。
func parseExitShaperInput(req map[string]json.RawMessage, cur exitShaperFields, kind string) (exitShaperFields, error) {
	next := cur
	for key, dst := range map[string]*int{"max_concurrency": &next.MaxConcurrency, "queue_ms": &next.QueueMS, "idle_evict_sec": &next.IdleEvictSec} {
		raw, ok := req[key]
		if !ok {
			continue
		}
		if err := json.Unmarshal(raw, dst); err != nil {
			slog.Warn("parse exit shaper field failed", "field", key, "err", sanitizeReasonError(err))
			return cur, wrapErrCause(fmt.Sprintf("invalid_shaper_config: %s 必须是整数", key), err)
		}
	}
	return next, validateExitShaperFields(next, kind)
}

func validateExitShaperFields(f exitShaperFields, kind string) error {
	switch {
	case f.MaxConcurrency < 0 || f.MaxConcurrency > contracts.MaxExitShaperConcurrency:
		return fmt.Errorf("invalid_shaper_config: 并发上限 max_concurrency 必须是 0–%d（0 表示不限制）", contracts.MaxExitShaperConcurrency)
	case f.QueueMS < contracts.MinExitShaperQueueMS || f.QueueMS > contracts.MaxExitShaperQueueMS:
		return fmt.Errorf("invalid_shaper_config: 排队等待 queue_ms 必须是 %d–%d 毫秒（须小于内核 %d 毫秒拨号超时）", contracts.MinExitShaperQueueMS, contracts.MaxExitShaperQueueMS, contracts.SingboxTCPConnectTimeoutMS)
	case f.IdleEvictSec < contracts.MinExitShaperIdleSec || f.IdleEvictSec > contracts.MaxExitShaperIdleSec:
		return fmt.Errorf("invalid_shaper_config: 空闲驱逐 idle_evict_sec 必须是 %d–%d 秒", contracts.MinExitShaperIdleSec, contracts.MaxExitShaperIdleSec)
	case f.MaxConcurrency > 0 && kind != string(entexit.KindSocks5):
		return errors.New("shaper_unsupported_kind: 只有 SOCKS5 出口支持建连并发上限")
	}
	return nil
}

func applyExitShaperFieldsToUpdate(upd *ent.ExitUpdateOne, f exitShaperFields) {
	upd.SetMaxConcurrency(f.MaxConcurrency).SetQueueMs(f.QueueMS).SetIdleEvictSec(f.IdleEvictSec)
}

// —— 分摊 ——

type exitShaperQuotaSnapshot struct {
	Total        int            `json:"total"`
	QueueMS      int            `json:"queue_ms"`
	IdleEvictSec int            `json:"idle_evict_sec"`
	Pinned       bool           `json:"pinned"`
	Members      []int          `json:"members"`
	Quotas       map[string]int `json:"quotas"`
	At           time.Time      `json:"at"`
}

func (s exitShaperQuotaSnapshot) quota(gid int) (int, bool) {
	q, ok := s.Quotas[itoa(gid)]
	return q, ok
}

// sameShape 报告两份快照的成员与配置是否一致（只有需求变化）。
func (s exitShaperQuotaSnapshot) sameShape(o exitShaperQuotaSnapshot) bool {
	return s.Total == o.Total && s.QueueMS == o.QueueMS && s.IdleEvictSec == o.IdleEvictSec && s.Pinned == o.Pinned && slices.Equal(s.Members, o.Members)
}

// allocateExitShaperQuota 把 total 条并发分给 members（已升序去重）。pinned 时唯一成员独得；
// 否则每台先得下限 min(2, total/n)（至少 1），余下按需求比例用最大余数法分配，需求全为 0 时均分；
// 并列时 Gate ID 小者优先，结果确定。成员多于 total 时每台仍得 1，保证每台入口都能出站。
func allocateExitShaperQuota(total int, pinned bool, members []int, demand map[int]int) map[int]int {
	out := make(map[int]int, len(members))
	n := len(members)
	if n == 0 || total <= 0 {
		return out
	}
	if pinned || n == 1 {
		for _, g := range members {
			out[g] = total
		}
		return out
	}
	floor := max(1, min(exitShaperMinShare, total/n))
	rest := total - floor*n
	for _, g := range members {
		out[g] = floor
	}
	if rest <= 0 {
		return out
	}
	weights := make([]int, n)
	sum := 0
	for i, g := range members {
		weights[i] = max(0, demand[g])
		sum += weights[i]
	}
	if sum == 0 {
		for i := range weights {
			weights[i] = 1
		}
		sum = n
	}
	type rem struct {
		idx  int
		frac int
	}
	rems := make([]rem, n)
	given := 0
	for i, g := range members {
		share := rest * weights[i] / sum
		out[g] += share
		given += share
		rems[i] = rem{i, rest * weights[i] % sum}
	}
	sort.SliceStable(rems, func(a, b int) bool { return rems[a].frac > rems[b].frac })
	for i := 0; given < rest; i++ {
		out[members[rems[i%n].idx]]++
		given++
	}
	return out
}

// shouldRebalanceExitShaper：成员或配置变化立即重算；否则只有冷却期已过且某台份额相对变化 ≥ 20% 才重算。
func shouldRebalanceExitShaper(prev *exitShaperQuotaSnapshot, next exitShaperQuotaSnapshot, now time.Time) bool {
	if prev == nil || !prev.sameShape(next) {
		return true
	}
	if now.Sub(prev.At) < exitShaperRebalanceCooldown {
		return false
	}
	for gid, q := range next.Quotas {
		old := prev.Quotas[gid]
		if old <= 0 {
			return true
		}
		diff := q - old
		if diff < 0 {
			diff = -diff
		}
		if diff*exitShaperRebalanceDivisor >= old {
			return true
		}
	}
	return false
}

// exitShaperRuleTags 返回各 Gate 上指向该出口的分流规则计量副本 Tag（rule-<id>）。
func (s *Server) exitShaperRuleTags(ctx context.Context, exitID int) (map[int][]string, error) {
	rules, err := s.Store.Ent.Route.Query().Where(route.ExitIDEQ(exitID), route.EnabledEQ(true)).All(ctx)
	if err != nil {
		return nil, err
	}
	out := map[int][]string{}
	for _, r := range rules {
		out[r.GateID] = append(out[r.GateID], "rule-"+itoa(r.ID))
	}
	return out, nil
}

// exitShaperDemand 是近 1 小时各 Gate 对该出口的峰值需求：出口本身与它的规则副本相加。
func (s *Server) exitShaperDemand(e *ent.Exit, ruleTags map[int][]string, now time.Time) map[int]int {
	demand := s.exitRecentDemandAt(e.Tag, now)
	seen := map[string]bool{}
	for _, tags := range ruleTags {
		for _, tag := range tags {
			if seen[tag] {
				continue
			}
			seen[tag] = true
			for gid, v := range s.exitRecentDemandAt(tag, now) {
				demand[gid] += v
			}
		}
	}
	return demand
}

// exitShaperMembers 是分摊该出口的入口 Gate：pinned 只有绑定 Gate；不限入口时是引用它的全部启用中的 Gate。
// 不按在线筛：与中心断联的 Gate 仍可能在服务用户，排除它会让总并发超出上限；它的需求在 1 小时内归零，
// 只保留下限份额。成员只随引用关系变化，配置编译与周期重算看到同一组成员，不会来回抖动。
func (s *Server) exitShaperMembers(ctx context.Context, e *ent.Exit) ([]int, error) {
	switch e.PinMode {
	case entexit.PinModePinned:
		if e.PinnedGateID == nil {
			return nil, nil
		}
		return []int{*e.PinnedGateID}, nil
	case entexit.PinModePendingRebind:
		return nil, nil
	}
	ids, err := s.referencingGates(ctx, e.ID)
	if err != nil {
		return nil, err
	}
	ids = dedupe(ids)
	if len(ids) == 0 {
		return nil, nil
	}
	gates, err := s.Store.Ent.Gate.Query().Where(gate.IDIn(ids...), gate.StatusEQ(gate.StatusActive)).IDs(ctx)
	if err != nil {
		return nil, err
	}
	slices.Sort(gates)
	return gates, nil
}

func (s *Server) loadExitShaperQuota(ctx context.Context, exitID int) (*ent.Resource, *exitShaperQuotaSnapshot, error) {
	row, err := s.Store.Ent.Resource.Query().Where(resource.KindEQ(exitShaperQuotaKind), resource.KeyEQ(itoa(exitID))).Only(ctx)
	if ent.IsNotFound(err) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	var snap exitShaperQuotaSnapshot
	if err = decodeResource(row, &snap); err != nil {
		return nil, nil, err
	}
	return row, &snap, nil
}

// ensureExitShaperQuota 返回该出口当前生效的分摊快照，必要时重算并保存；changed 是份额变化的 Gate。
// demandRebalance 为假（编译配置时）只在成员或配置变化时重算；为真（周期巡检）时还按需求变化重算。
func (s *Server) ensureExitShaperQuota(ctx context.Context, e *ent.Exit, now time.Time, demandRebalance bool) (snap exitShaperQuotaSnapshot, changed []int, err error) {
	err = s.Store.Lock.Do(ctx, "exit-shaper-quota:"+itoa(e.ID), func(ctx context.Context) error {
		row, prev, err := s.loadExitShaperQuota(ctx, e.ID)
		if err != nil {
			return err
		}
		members, err := s.exitShaperMembers(ctx, e)
		if err != nil {
			return err
		}
		next := exitShaperQuotaSnapshot{Total: e.MaxConcurrency, QueueMS: e.QueueMs, IdleEvictSec: e.IdleEvictSec, Pinned: e.PinMode == entexit.PinModePinned, Members: members, At: now}
		if prev != nil && prev.sameShape(next) && !demandRebalance {
			snap = *prev
			return nil
		}
		ruleTags, err := s.exitShaperRuleTags(ctx, e.ID)
		if err != nil {
			return err
		}
		quotas := allocateExitShaperQuota(next.Total, next.Pinned, members, s.exitShaperDemand(e, ruleTags, now))
		next.Quotas = make(map[string]int, len(quotas))
		for gid, q := range quotas {
			next.Quotas[itoa(gid)] = q
		}
		if !shouldRebalanceExitShaper(prev, next, now) {
			snap = *prev
			return nil
		}
		for _, gid := range members {
			old := -1
			if prev != nil {
				if q, ok := prev.quota(gid); ok {
					old = q
				}
			}
			if q, _ := next.quota(gid); q != old {
				changed = append(changed, gid)
			}
		}
		if prev != nil {
			for _, gid := range prev.Members {
				if !slices.Contains(members, gid) {
					changed = append(changed, gid)
				}
			}
		}
		data, encErr := toMap(next)
		if encErr != nil {
			return encErr
		}
		if row != nil {
			err = s.Store.Ent.Resource.UpdateOneID(row.ID).SetData(data).Exec(ctx)
		} else {
			err = s.Store.Ent.Resource.Create().SetKind(exitShaperQuotaKind).SetKey(itoa(e.ID)).SetOwnerID(e.ID).SetData(data).Exec(ctx)
		}
		if err != nil {
			return err
		}
		snap = next
		return nil
	})
	return snap, changed, err
}

// rebalanceExitShaperQuotas 由周期维护调用：按近 1 小时需求与在线成员重算各限流出口的分摊，
// 只推进份额真正变化的 Gate；没有变化时零写入。
func (s *Server) rebalanceExitShaperQuotas(ctx context.Context, now time.Time) (err error) {
	finish := operationStage(ctx, "exit.shaper.rebalance")
	defer func() { finish(err) }()
	exits, err := s.Store.Ent.Exit.Query().Where(entexit.MaxConcurrencyGT(0), entexit.EnabledEQ(true), entexit.KindEQ(entexit.KindSocks5)).All(ctx)
	if err != nil {
		return err
	}
	live := make([]string, 0, len(exits))
	for _, e := range exits {
		live = append(live, itoa(e.ID))
	}
	// 回收不再限流（删除、停用、取消上限）的出口的分摊快照；没有残留时不写库。
	stale := s.Store.Ent.Resource.Delete().Where(resource.KindEQ(exitShaperQuotaKind))
	if len(live) > 0 {
		stale.Where(resource.KeyNotIn(live...))
	}
	if _, err = stale.Exec(ctx); err != nil {
		return err
	}
	var bump []int
	for _, e := range exits {
		_, changed, qErr := s.ensureExitShaperQuota(ctx, e, now, true)
		if qErr != nil {
			err = errors.Join(err, fmt.Errorf("exit %d: %w", e.ID, qErr))
			continue
		}
		bump = append(bump, changed...)
	}
	if len(bump) > 0 {
		err = errors.Join(err, s.bumpGates(ctx, bump))
	}
	return err
}

// bumpExitShaperGates 在出口的建连并发设置变化后，让引用它的 Gate 重新编译并下发准入计划。
func (s *Server) bumpExitShaperGates(ctx context.Context, exitID int) error {
	ids, err := s.referencingGates(ctx, exitID)
	if err != nil {
		return err
	}
	return s.bumpGates(ctx, ids)
}

// —— 端口与配置编译 ——

func loadExitShaperPorts(ctx context.Context, db *ent.Client, gid int) (*ent.Resource, map[string]int, error) {
	row, err := db.Resource.Query().Where(resource.KindEQ(exitShaperPortKind), resource.KeyEQ(itoa(gid))).Only(ctx)
	if ent.IsNotFound(err) {
		return nil, map[string]int{}, nil
	}
	if err != nil {
		return nil, nil, err
	}
	var data struct {
		Items map[string]int `json:"items"`
	}
	if err = decodeResource(row, &data); err != nil {
		return nil, nil, err
	}
	if data.Items == nil {
		data.Items = map[string]int{}
	}
	return row, data.Items, nil
}

func saveExitShaperPorts(ctx context.Context, db *ent.Client, gid int, row *ent.Resource, items map[string]int) error {
	if len(items) == 0 {
		if row == nil {
			return nil
		}
		return db.Resource.DeleteOneID(row.ID).Exec(ctx)
	}
	data, encErr := toMap(struct {
		Items map[string]int `json:"items"`
	}{items})
	if encErr != nil {
		return encErr
	}
	if row != nil {
		return db.Resource.UpdateOneID(row.ID).SetData(data).Exec(ctx)
	}
	return db.Resource.Create().SetKind(exitShaperPortKind).SetKey(itoa(gid)).SetOwnerID(gid).SetData(data).Exec(ctx)
}

// exitShaperManagedPorts 是这台 Gate 上为准入器保留的回环端口，计入本项目占用的端口。
func exitShaperManagedPorts(ctx context.Context, db *ent.Client, gid int) ([]int, error) {
	_, items, err := loadExitShaperPorts(ctx, db, gid)
	if err != nil {
		return nil, err
	}
	out := make([]int, 0, len(items))
	for _, p := range items {
		out = append(out, p)
	}
	return out, nil
}

// releaseExitShaperPortDB 在 Gate 报告某准入端口被其他程序占用时丢弃它，下次编译重新分配。
func releaseExitShaperPortDB(ctx context.Context, db *ent.Client, gid, port int) (bool, error) {
	row, items, err := loadExitShaperPorts(ctx, db, gid)
	if err != nil {
		return false, err
	}
	hit := false
	for k, p := range items {
		if p == port {
			delete(items, k)
			hit = true
		}
	}
	if !hit {
		return false, nil
	}
	if err = saveExitShaperPorts(ctx, db, gid, row, items); err != nil {
		return false, err
	}
	return true, db.Gate.UpdateOneID(gid).AddConfigRevision(1).Exec(ctx)
}

// ensureExitShaperPorts 为本 Gate 上每个限流出口分配一个稳定的回环端口，丢弃不再限流的出口的端口。
func (s *Server) ensureExitShaperPorts(ctx context.Context, g *ent.Gate, exitIDs []int) (map[int]int, error) {
	tx, err := s.Store.Ent.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = lockActiveGates(ctx, tx.Client(), g.ID); err != nil {
		return nil, err
	}
	current, err := tx.Gate.Get(ctx, g.ID)
	if err != nil {
		return nil, err
	}
	row, items, err := loadExitShaperPorts(ctx, tx.Client(), g.ID)
	if err != nil {
		return nil, err
	}
	own, err := s.gateOwnPortsDB(ctx, tx.Client(), current)
	if err != nil {
		return nil, err
	}
	foreign := foreignPorts(current, own)
	want := map[string]bool{}
	for _, id := range exitIDs {
		want[itoa(id)] = true
	}
	changed := false
	for k := range items {
		if !want[k] {
			delete(items, k)
			changed = true
		}
	}
	out := make(map[int]int, len(exitIDs))
	for _, id := range exitIDs {
		key := itoa(id)
		port, ok := items[key]
		if !ok || port <= 0 || foreign[port] {
			if port, err = pickPort(own, foreign); err != nil {
				return nil, err
			}
			items[key], own[port], changed = port, true, true
		}
		out[id] = port
	}
	if changed {
		if err = saveExitShaperPorts(ctx, tx.Client(), g.ID, row, items); err != nil {
			return nil, err
		}
	}
	return out, tx.Commit()
}

// compileExitShapers 为本 Gate 上引用限流出口的出站（出口本身与分流规则副本）生成准入计划。
// Gate 没有声明准入能力时，这些出站改为阻断并写明原因：宁可拒绝也不让流量绕过并发上限。
func (s *Server) compileExitShapers(ctx context.Context, g *ent.Gate, cfg *contracts.GateConfig) (err error) {
	cfg.ExitShapers = nil
	finish := operationStage(ctx, "exit.shaper.plan", "gate_id", g.ID)
	defer func() { finish(err) }()
	rules, err := s.Store.Ent.Route.Query().Where(route.GateIDEQ(g.ID), route.EnabledEQ(true)).All(ctx)
	if err != nil {
		return err
	}
	ruleExit := make(map[int64]int, len(rules))
	for _, r := range rules {
		ruleExit[ruleOutboundIDBase+int64(r.ID)] = r.ExitID
	}
	exitOf := func(o contracts.Outbound) int {
		if o.RuleID > 0 {
			return ruleExit[o.ID]
		}
		if o.ID > 0 && o.ID < ruleOutboundIDBase {
			return int(o.ID)
		}
		return 0
	}
	candidates := map[int]bool{}
	for _, o := range cfg.Outbounds {
		if id := exitOf(o); id > 0 && o.Protocol == "socks" {
			candidates[id] = true
		}
	}
	ids := make([]int, 0, len(candidates))
	for id := range candidates {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	var shaped []*ent.Exit
	if len(ids) > 0 {
		shaped, err = s.Store.Ent.Exit.Query().Where(entexit.IDIn(ids...), entexit.MaxConcurrencyGT(0), entexit.KindEQ(entexit.KindSocks5)).Order(ent.Asc(entexit.FieldID)).All(ctx)
		if err != nil {
			return err
		}
	}
	if len(shaped) == 0 {
		_, err = s.ensureExitShaperPorts(ctx, g, nil)
		return err
	}
	byID := make(map[int]*ent.Exit, len(shaped))
	shapedIDs := make([]int, 0, len(shaped))
	for _, e := range shaped {
		byID[e.ID] = e
		shapedIDs = append(shapedIDs, e.ID)
	}
	caps, capErr := s.Store.Tasks.Capabilities(ctx, g.ID)
	if capErr != nil && !errors.Is(capErr, taskqueue.ErrNotFound) {
		return capErr
	}
	if capErr != nil || caps.ConfigFeatures[contracts.ConfigExitShaper] < 1 {
		for i, o := range cfg.Outbounds {
			if e := byID[exitOf(o)]; e != nil {
				cfg.Meta[o.Tag] = "出口设置了建连并发上限，但这台 VPS 的 Gate 尚未支持建连准入器，请升级 Gate（Linux）"
				cfg.Outbounds[i] = contracts.Outbound{RuleID: o.RuleID, ID: o.ID, Tag: o.Tag, Protocol: "blackhole"}
			}
		}
		_, err = s.ensureExitShaperPorts(ctx, g, nil)
		return err
	}
	ports, err := s.ensureExitShaperPorts(ctx, g, shapedIDs)
	if err != nil {
		return err
	}
	now := time.Now()
	var bump []int
	quota := map[int]int{}
	for _, e := range shaped {
		snap, changed, qErr := s.ensureExitShaperQuota(ctx, e, now, false)
		if qErr != nil {
			return qErr
		}
		q, ok := snap.quota(g.ID)
		if !ok || q < 1 {
			// 引用关系与分摊成员不一致（例如 pinned 到别的 VPS）：阻断这个出口而不是让它不受限地出站。
			delete(byID, e.ID)
			for i, o := range cfg.Outbounds {
				if exitOf(o) == e.ID {
					cfg.Meta[o.Tag] = "出口设置了建连并发上限，但这台 VPS 不在它的分摊成员里"
					cfg.Outbounds[i] = contracts.Outbound{RuleID: o.RuleID, ID: o.ID, Tag: o.Tag, Protocol: "blackhole"}
				}
			}
			continue
		}
		quota[e.ID] = q
		for _, gid := range changed {
			if gid != g.ID {
				bump = append(bump, gid)
			}
		}
	}
	for _, o := range cfg.Outbounds {
		e := byID[exitOf(o)]
		if e == nil || o.Protocol != "socks" {
			continue
		}
		cfg.ExitShapers = append(cfg.ExitShapers, contracts.ExitShaperSpec{
			OutboundTag: o.Tag, ListenPort: ports[e.ID], UpstreamAddr: o.Address, UpstreamPort: o.Port,
			MaxConcurrency: quota[e.ID], QueueMS: e.QueueMs, IdleEvictSec: e.IdleEvictSec, MaxTotalConns: max(contracts.DefaultExitShaperMaxConns, quota[e.ID]),
		})
	}
	if err = contracts.ValidateExitShapers(cfg.ExitShapers); err != nil {
		return err
	}
	if len(bump) > 0 {
		return s.bumpGates(ctx, bump)
	}
	return nil
}

// —— 管理员视图 ——

// exitShaperAdminFields 附上连接直方图与分摊份额。没有任何 Gate 上报过该出口时 connections 为 null（未知），不填 0。
// 只给管理员：其中含 VPS 名称与各 VPS 的用量。
func (s *Server) exitShaperAdminFields(ctx context.Context, v gin.H, e *ent.Exit) error {
	v["connections"], v["shaper_quotas"] = nil, nil
	gids, err := s.referencingGates(ctx, e.ID)
	if err != nil {
		return err
	}
	ruleTags, err := s.exitShaperRuleTags(ctx, e.ID)
	if err != nil {
		return err
	}
	_, snap, err := s.loadExitShaperQuota(ctx, e.ID)
	if err != nil {
		return err
	}
	if snap != nil && e.MaxConcurrency > 0 {
		for _, id := range snap.Members {
			gids = append(gids, id)
		}
	}
	gids = dedupe(gids)
	slices.Sort(gids)
	names := map[int]string{}
	if len(gids) > 0 {
		gs, err := s.Store.Ent.Gate.Query().Where(gate.IDIn(gids...)).All(ctx)
		if err != nil {
			return err
		}
		for _, g := range gs {
			names[g.ID] = g.Name
		}
	}
	quotaOf := func(gid int) any {
		if snap == nil || e.MaxConcurrency <= 0 {
			return nil
		}
		if q, ok := snap.quota(gid); ok {
			return q
		}
		return nil
	}
	if snap != nil && e.MaxConcurrency > 0 {
		quotas := []gin.H{}
		for _, gid := range snap.Members {
			q, _ := snap.quota(gid)
			quotas = append(quotas, gin.H{"gate_id": gid, "gate_name": names[gid], "quota": q})
		}
		v["shaper_quotas"] = quotas
	}
	var activeTCP, idleTCP, udp int
	var reaped int64
	byGate := []gin.H{}
	for _, gid := range gids {
		tags := append([]string{e.Tag}, ruleTags[gid]...)
		found := false
		var a, i, u int
		var r int64
		for _, st := range s.gateExitConnStats(ctx, gid) {
			if slices.Contains(tags, st.OutboundTag) {
				found = true
				a, i, u, r = a+st.ActiveTCP, i+st.IdleTCP, u+st.UDP, r+st.ReapedTotal
			}
		}
		if !found {
			continue
		}
		activeTCP, idleTCP, udp, reaped = activeTCP+a, idleTCP+i, udp+u, reaped+r
		byGate = append(byGate, gin.H{"gate_id": gid, "gate_name": names[gid], "active_tcp": a, "idle_tcp": i, "udp": u, "reaped_total": r, "shaper_quota": quotaOf(gid)})
	}
	if len(byGate) > 0 {
		v["connections"] = gin.H{"active_tcp": activeTCP, "idle_tcp": idleTCP, "udp": udp, "reaped_total": reaped, "by_gate": byGate}
	}
	return nil
}
