package center

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/chain"
	entexit "github.com/shusfun/weir/internal/store/ent/exit"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/gateaction"
	"github.com/shusfun/weir/internal/store/ent/node"
	"github.com/shusfun/weir/internal/store/ent/resource"
	"github.com/shusfun/weir/internal/store/ent/route"
	"github.com/shusfun/weir/packages/contracts"
)

const (
	exitRevokeKind      = "exit-revoke"
	exitCenterProbeKind = "exit-center-probe"
)

func failWithPinError(c *gin.Context, fallbackStatus int, err error) {
	var pe *exitPinError
	if errors.As(err, &pe) {
		var extra gin.H
		if len(pe.GateIDs) > 0 {
			extra = gin.H{"gate_ids": pe.GateIDs}
		}
		failDetail(c, pe.Status, pe.Code, pe.Detail, extra)
		return
	}
	failErr(c, fallbackStatus, err)
}

type exitPinCtxKey string

const probeExitIDCtxKey exitPinCtxKey = "probe_exit_id"

// withProbeExitID 把这次连通性探测针对的已保存出口 ID 放进 ctx，
// 只用来给中心自己的 GateAction 元数据落库与做并发策略锁，不进入发往 Worker 的密封载荷。
func withProbeExitID(ctx context.Context, exitID int) context.Context {
	if exitID <= 0 {
		return ctx
	}
	return context.WithValue(ctx, probeExitIDCtxKey, exitID)
}

func probeExitIDFrom(ctx context.Context) int {
	if ctx == nil {
		return 0
	}
	v, _ := ctx.Value(probeExitIDCtxKey).(int)
	if v <= 0 {
		return 0
	}
	return v
}

func exitPolicyLockKey(exitID int) string { return "exit-policy:" + itoa(exitID) }
func exitRevokeKey(exitID, gateID int) string {
	return "exit:" + itoa(exitID) + ":gate:" + itoa(gateID)
}

func parseExitOwnerID(owner string) int {
	raw, ok := strings.CutPrefix(strings.TrimSpace(owner), "exit:")
	if !ok {
		return 0
	}
	id, err := strconv.Atoi(raw)
	if err != nil || id <= 0 {
		return 0
	}
	return id
}

func intPtrEqual(a, b *int) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

type exitPinError struct {
	Status  int
	Code    string
	Detail  string
	GateIDs []int
}

func (e *exitPinError) Error() string { return e.Code + ": " + e.Detail }

func newExitPinError(status int, code, detail string, gateIDs ...int) *exitPinError {
	return &exitPinError{Status: status, Code: code, Detail: detail, GateIDs: dedupeSortedInts(gateIDs)}
}

func gatePinLabel(gid int, name string) string {
	trimmed := strings.TrimSpace(name)
	if trimmed != "" {
		return trimmed
	}
	if gid > 0 {
		return "VPS #" + itoa(gid)
	}
	return "目标 VPS"
}

// checkExitPinPolicy 校验出口在 gateID 上的单源绑定策略（仅允许无限制，或与 pinned_gate_id 一致的入口）。
func checkExitPinPolicy(e *ent.Exit, gateID int) error {
	if e == nil {
		return nil
	}
	switch e.PinMode {
	case entexit.PinModePendingRebind:
		detail := "原绑定入口 VPS 已删除，请先重新绑定新入口 VPS 或解除单源绑定"
		if trimmed := strings.TrimSpace(e.PinnedGateName); trimmed != "" {
			detail = fmt.Sprintf("原绑定入口 VPS「%s」已删除，请先重新绑定新入口 VPS 或解除单源绑定", trimmed)
		}
		return newExitPinError(409, "exit_pending_rebind", detail)
	case entexit.PinModePinned:
		if e.PinnedGateID == nil || *e.PinnedGateID <= 0 {
			return newExitPinError(409, "exit_pending_rebind", "单源出口缺少绑定的入口 VPS，请先选择或重新绑定入口 VPS")
		}
		if gateID <= 0 || *e.PinnedGateID != gateID {
			return newExitPinError(409, "exit_pinned_to_other_gate", fmt.Sprintf("这个出口已锁定单源出口 IP，仅允许在「%s」上使用或实测", gatePinLabel(*e.PinnedGateID, e.PinnedGateName)), *e.PinnedGateID)
		}
	}
	return nil
}

// recordExitRevokePendingTx 在某台入口 Gate 移除对 exitID 的使用或禁用出口并推进配置版本时，
// 登记待撤回版本 rev，直到 Gate 回报 AppliedRevision >= rev 才确认旧配置已撤回。
func recordExitRevokePendingTx(ctx context.Context, tx *ent.Tx, exitID, gateID int, rev int64) error {
	if tx == nil || exitID <= 0 || gateID <= 0 || rev <= 0 {
		return nil
	}
	data := map[string]any{
		"exit_id":     exitID,
		"gate_id":     gateID,
		"revision":    rev,
		"recorded_at": time.Now().UTC().Format(time.RFC3339Nano),
	}
	return tx.Resource.Create().
		SetKind(exitRevokeKind).
		SetKey(exitRevokeKey(exitID, gateID)).
		SetOwnerID(gateID).
		SetData(data).
		OnConflictColumns(resource.FieldKind, resource.FieldKey).
		UpdateNewValues().
		Exec(ctx)
}

// clearExitRevokeOnAck 在 Gate 锁和事务内按已确认版本清理旧撤回登记，避免删掉并发写入的更高撤回版本。
func clearExitRevokeOnAck(ctx context.Context, db *ent.Client, gateID int, ackRev int64) error {
	if db == nil || gateID <= 0 || ackRev <= 0 {
		return nil
	}
	tx, err := db.Tx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := lockGateAnyStatus(ctx, tx.Client(), gateID); err != nil {
		return err
	}
	rows, err := tx.Resource.Query().
		Where(resource.KindEQ(exitRevokeKind), resource.OwnerIDEQ(gateID)).
		All(ctx)
	if err != nil {
		return err
	}
	var ids []int
	for _, row := range rows {
		if anyInt64(row.Data["revision"]) <= ackRev {
			ids = append(ids, row.ID)
		}
	}
	if len(ids) > 0 {
		if _, err = tx.Resource.Delete().Where(resource.IDIn(ids...)).Exec(ctx); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// beginCenterExitProbe 在策略锁内复核单源策略并登记在途中心实测，防止探测期间并发切换到单源绑定。
// 返回的 probeCtx 会在登记到期前提前结束，保证在途探测不会越过登记窗口后继续出网。
func beginCenterExitProbe(ctx context.Context, locker store.Locker, db *ent.Client, exitID int, leaseTTL time.Duration) (context.Context, func(), error) {
	if db == nil || exitID <= 0 {
		return ctx, func() {}, nil
	}
	if leaseTTL <= 0 {
		leaseTTL = defaultExitCenterProbeTTL
	}
	margin := 5 * time.Second
	if leaseTTL <= 10*time.Second {
		margin = leaseTTL / 2
	}
	probeTTL := leaseTTL - margin
	if probeTTL <= 0 {
		probeTTL = leaseTTL
	}
	var rowID int
	fn := func(lockCtx context.Context) error {
		e, err := db.Exit.Get(lockCtx, exitID)
		if err != nil {
			return err
		}
		if policyErr := checkExitPinPolicy(e, 0); policyErr != nil {
			return policyErr
		}
		var nonce [6]byte
		_, _ = rand.Read(nonce[:])
		row, err := db.Resource.Create().
			SetKind(exitCenterProbeKind).
			SetKey(fmt.Sprintf("exit:%d:%s", exitID, hex.EncodeToString(nonce[:]))).
			SetOwnerID(exitID).
			SetData(map[string]any{
				"exit_id":    exitID,
				"expires_at": time.Now().Add(leaseTTL).UTC().Format(time.RFC3339Nano),
			}).
			Save(lockCtx)
		if err != nil {
			return err
		}
		rowID = row.ID
		return nil
	}
	if locker != nil {
		if err := locker.Do(ctx, exitPolicyLockKey(exitID), fn); err != nil {
			return nil, nil, err
		}
	} else if err := fn(ctx); err != nil {
		return nil, nil, err
	}
	probeCtx, cancel := context.WithTimeout(ctx, probeTTL)
	var once sync.Once
	stop := func() {
		once.Do(func() {
			cancel()
			endCenterExitProbe(db, rowID)
		})
	}
	return probeCtx, stop, nil
}

func endCenterExitProbe(db *ent.Client, rowID int) {
	if db == nil || rowID <= 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = db.Resource.DeleteOneID(rowID).Exec(ctx)
}

func referencingGatesWithDB(ctx context.Context, db *ent.Client, exitID int) ([]int, error) {
	seen := map[int]struct{}{}
	ns, err := db.Node.Query().Where(node.ExitIDEQ(exitID)).All(ctx)
	if err != nil {
		return nil, err
	}
	for _, n := range ns {
		seen[n.GateID] = struct{}{}
	}
	chs, err := db.Chain.Query().Where(chain.ExitIDEQ(exitID)).All(ctx)
	if err != nil {
		return nil, err
	}
	if len(chs) > 0 {
		entryIDs := make([]int, 0, len(chs))
		for _, ch := range chs {
			entryIDs = append(entryIDs, ch.EntryNodeID)
		}
		entries, err := db.Node.Query().Where(node.IDIn(entryIDs...)).All(ctx)
		if err != nil {
			return nil, err
		}
		for _, n := range entries {
			seen[n.GateID] = struct{}{}
		}
	}
	rs, err := db.Route.Query().Where(route.ExitIDEQ(exitID)).All(ctx)
	if err != nil {
		return nil, err
	}
	for _, r := range rs {
		seen[r.GateID] = struct{}{}
	}
	out := make([]int, 0, len(seen))
	for gid := range seen {
		out = append(out, gid)
	}
	slices.Sort(out)
	return out, nil
}

// checkExitSwitchClearance 在将已保存出口锁定/切换到 targetGateID 前校验非目标 Gate 是否已真正清空：
// 1. 不得仍有任何 Node / Chain / Route 引用该出口（不可强切绕过）；
// 2. 非目标 Gate 上若仍有未确认撤回的 exit-revoke 或未到达远端终态的 chain_probe GateAction：
//   - 在线 Gate 严格阻止并要求等待 ACK / 远端探测结束；
//   - 离线或已吊销 Gate 要求显式传入 confirmOfflineSwitch。
func checkExitSwitchClearance(ctx context.Context, db *ent.Client, e *ent.Exit, targetGateID int, confirmOfflineSwitch bool) error {
	if db == nil || e == nil || e.ID <= 0 || targetGateID <= 0 {
		return nil
	}
	refGates, err := referencingGatesWithDB(ctx, db, e.ID)
	if err != nil {
		return err
	}
	var otherRefs []int
	for _, gid := range refGates {
		if gid != targetGateID {
			otherRefs = append(otherRefs, gid)
		}
	}
	if len(otherRefs) > 0 {
		return newExitPinError(409, "exit_in_use_by_other_gates", fmt.Sprintf("仍有其他入口 VPS 引用这个出口（%s），请先停用或切换后再绑定单源入口", formatGateIDList(otherRefs)), otherRefs...)
	}

	pendingRevokes, err := db.Resource.Query().
		Where(resource.KindEQ(exitRevokeKind), resource.OwnerIDNEQ(targetGateID)).
		All(ctx)
	if err != nil {
		return err
	}
	revokeGates := map[int]int64{}
	for _, row := range pendingRevokes {
		if int(anyInt64(row.Data["exit_id"])) != e.ID {
			continue
		}
		rev := anyInt64(row.Data["revision"])
		if cur, ok := revokeGates[row.OwnerID]; !ok || rev > cur {
			revokeGates[row.OwnerID] = rev
		}
	}

	actions, err := db.GateAction.Query().
		Where(
			gateaction.KindEQ(contracts.ActionChainProbe),
			gateaction.StatusIn(gateaction.StatusPending, gateaction.StatusRunning),
			gateaction.GateIDNEQ(targetGateID),
		).
		All(ctx)
	if err != nil {
		return err
	}
	probeGates := map[int]struct{}{}
	for _, a := range actions {
		if int(anyInt64(a.Payload["exit_id"])) != e.ID {
			continue
		}
		probeGates[a.GateID] = struct{}{}
	}

	centerProbeRows, err := db.Resource.Query().
		Where(resource.KindEQ(exitCenterProbeKind), resource.OwnerIDEQ(e.ID)).
		All(ctx)
	if err != nil {
		return err
	}
	now := time.Now()
	var expiredCenterProbeIDs []int
	hasActiveCenterProbe := false
	for _, row := range centerProbeRows {
		rawExp, _ := row.Data["expires_at"].(string)
		exp, perr := time.Parse(time.RFC3339Nano, rawExp)
		if perr != nil || !exp.After(now) {
			expiredCenterProbeIDs = append(expiredCenterProbeIDs, row.ID)
			continue
		}
		hasActiveCenterProbe = true
	}
	if len(expiredCenterProbeIDs) > 0 {
		_, _ = db.Resource.Delete().Where(resource.IDIn(expiredCenterProbeIDs...)).Exec(ctx)
	}
	if hasActiveCenterProbe {
		return newExitPinError(409, "exit_switch_waiting_clear", "控制中心正在实测这个出口，请等待探测结束后再启用单源绑定")
	}

	gateSet := map[int]struct{}{}
	for gid := range revokeGates {
		gateSet[gid] = struct{}{}
	}
	for gid := range probeGates {
		gateSet[gid] = struct{}{}
	}
	if len(gateSet) == 0 {
		return nil
	}

	gateIDs := make([]int, 0, len(gateSet))
	for gid := range gateSet {
		gateIDs = append(gateIDs, gid)
	}
	slices.Sort(gateIDs)
	gates, err := db.Gate.Query().Where(gate.IDIn(gateIDs...)).All(ctx)
	if err != nil {
		return err
	}
	gateMap := make(map[int]*ent.Gate, len(gates))
	for _, g := range gates {
		gateMap[g.ID] = g
	}

	var onlineBlockers, offlineBlockers []int
	for _, gid := range gateIDs {
		g := gateMap[gid]
		revRequired, hasRevoke := revokeGates[gid]
		_, hasProbe := probeGates[gid]
		if g == nil {
			continue
		}
		if hasRevoke && g.AppliedRevision >= revRequired {
			hasRevoke = false
		}
		if !hasRevoke && !hasProbe {
			continue
		}
		if g.Status == gate.StatusActive && gateOnline(g) {
			onlineBlockers = append(onlineBlockers, gid)
		} else {
			offlineBlockers = append(offlineBlockers, gid)
		}
	}
	if len(onlineBlockers) > 0 {
		return newExitPinError(409, "exit_switch_waiting_clear", fmt.Sprintf("原入口 VPS（%s）仍在确认撤回旧配置或执行在途探测，请稍等配置同步与探测结束后再切换", formatGateIDList(onlineBlockers)), onlineBlockers...)
	}
	if len(offlineBlockers) > 0 && !confirmOfflineSwitch {
		return newExitPinError(409, "exit_pin_confirm_offline", fmt.Sprintf("原入口 VPS（%s）当前离线或已吊销，尚有未确认的撤回或探测任务；若确认旧机已停用，请勾选强制离线切换", formatGateIDList(offlineBlockers)), offlineBlockers...)
	}
	return nil
}

func formatGateIDList(ids []int) string {
	sorted := dedupeSortedInts(ids)
	parts := make([]string, 0, len(sorted))
	for _, id := range sorted {
		parts = append(parts, "#"+itoa(id))
	}
	return strings.Join(parts, "、")
}

func dedupeSortedInts(ids []int) []int {
	if len(ids) == 0 {
		return nil
	}
	seen := make(map[int]struct{}, len(ids))
	out := make([]int, 0, len(ids))
	for _, id := range ids {
		if id <= 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	slices.Sort(out)
	return out
}

func anyInt64(v any) int64 {
	switch n := v.(type) {
	case int:
		return int64(n)
	case int64:
		return n
	case int32:
		return int64(n)
	case float64:
		return int64(n)
	case json.Number:
		i, _ := n.Int64()
		return i
	case string:
		i, _ := strconv.ParseInt(strings.TrimSpace(n), 10, 64)
		return i
	default:
		return 0
	}
}
