package center

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/buildinfo"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/gate"
	"github.com/shusfun/weir/internal/store/ent/setting"
	"github.com/shusfun/weir/packages/contracts"
)

const (
	gateRolloutSettingKey    = "gate-rollout"
	kernelRolloutSettingKey  = "kernel-rollout"
	defaultRolloutTimeoutSec = 300

	rolloutModeAuto   = "auto"
	rolloutModeManual = "manual"

	rolloutStateIdle            = "idle"
	rolloutStateRunning         = "running"
	rolloutStatePaused          = "paused"
	rolloutStatePausedOnFailure = "paused_on_failure"
	rolloutStateCompleted       = "completed"
	rolloutStateSuperseded      = "superseded"
)

var (
	errRolloutConflict = errors.New("rollout state conflict")
)

type rolloutAPIError struct {
	status int
	code   string
	detail string
}

func (e *rolloutAPIError) Error() string {
	if e.detail != "" {
		return e.code + ": " + e.detail
	}
	return e.code
}

// GateRolloutState 是 Gate 程序灰度滚动升级的持久化状态机（Setting key: "gate-rollout"）。
type GateRolloutState struct {
	Revision       int64             `json:"revision"`
	Mode           string            `json:"mode"`
	TargetVersion  string            `json:"target_version"`
	Batches        [][]int           `json:"batches"`
	Cursor         int               `json:"cursor"`
	State          string            `json:"state"`
	PauseReason    string            `json:"pause_reason"`
	TimeoutSec     int               `json:"timeout_sec"`
	BatchStartedAt time.Time         `json:"batch_started_at,omitempty"`
	DispatchedAt   map[int]time.Time `json:"dispatched_at"`
	CompletedGates []int             `json:"completed_gates"`
	FailedGates    map[int]string    `json:"failed_gates"`
	UpdatedAt      time.Time         `json:"updated_at"`
}

// GateRolloutView 是 GET /rollout/gate 及写接口返回给控制台的视图，附带只读硬闸门状态。
type GateRolloutView struct {
	GateRolloutState
	HardPaused      bool   `json:"hard_paused"`
	HardPauseReason string `json:"hard_pause_reason,omitempty"`
	CenterVersion   string `json:"center_version"`
}

// KernelRolloutState 是内核滚动升级的持久化状态机（Setting key: "kernel-rollout"）。
type KernelRolloutState struct {
	Revision       int64             `json:"revision"`
	Kernel         string            `json:"kernel"`
	TargetVersion  string            `json:"target_version"`
	Batches        [][]int           `json:"batches"`
	Cursor         int               `json:"cursor"`
	State          string            `json:"state"`
	PauseReason    string            `json:"pause_reason"`
	TimeoutSec     int               `json:"timeout_sec"`
	DispatchedAt   map[int]time.Time `json:"dispatched_at"`
	CompletedGates []int             `json:"completed_gates"`
	FailedGates    map[int]string    `json:"failed_gates"`
	UpdatedAt      time.Time         `json:"updated_at"`
}

func defaultGateRolloutState() GateRolloutState {
	return GateRolloutState{
		Mode:           rolloutModeAuto,
		Batches:        [][]int{},
		State:          rolloutStateIdle,
		TimeoutSec:     defaultRolloutTimeoutSec,
		DispatchedAt:   map[int]time.Time{},
		CompletedGates: []int{},
		FailedGates:    map[int]string{},
	}
}

func (st *GateRolloutState) normalize() {
	if st.Mode != rolloutModeAuto && st.Mode != rolloutModeManual {
		st.Mode = rolloutModeAuto
	}
	if st.State == "" {
		st.State = rolloutStateIdle
	}
	if st.TimeoutSec <= 0 {
		st.TimeoutSec = defaultRolloutTimeoutSec
	}
	if st.Batches == nil {
		st.Batches = [][]int{}
	}
	if st.DispatchedAt == nil {
		st.DispatchedAt = map[int]time.Time{}
	}
	if st.CompletedGates == nil {
		st.CompletedGates = []int{}
	}
	if st.FailedGates == nil {
		st.FailedGates = map[int]string{}
	}
}

func (st GateRolloutState) isInProgress() bool {
	return st.State == rolloutStateRunning || st.State == rolloutStatePaused || st.State == rolloutStatePausedOnFailure
}

func defaultKernelRolloutState() KernelRolloutState {
	return KernelRolloutState{
		Batches:        [][]int{},
		State:          rolloutStateIdle,
		TimeoutSec:     defaultRolloutTimeoutSec,
		DispatchedAt:   map[int]time.Time{},
		CompletedGates: []int{},
		FailedGates:    map[int]string{},
	}
}

func (st *KernelRolloutState) normalize() {
	if st.State == "" {
		st.State = rolloutStateIdle
	}
	if st.TimeoutSec <= 0 {
		st.TimeoutSec = defaultRolloutTimeoutSec
	}
	if st.Batches == nil {
		st.Batches = [][]int{}
	}
	if st.DispatchedAt == nil {
		st.DispatchedAt = map[int]time.Time{}
	}
	if st.CompletedGates == nil {
		st.CompletedGates = []int{}
	}
	if st.FailedGates == nil {
		st.FailedGates = map[int]string{}
	}
}

func (st KernelRolloutState) isInProgress() bool {
	return st.State == rolloutStateRunning || st.State == rolloutStatePaused || st.State == rolloutStatePausedOnFailure
}

type semverVersion struct {
	major int
	minor int
	patch int
	pre   []string
}

func parseSemver(raw string) (semverVersion, bool) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "v")
	if s == "" {
		return semverVersion{}, false
	}
	core, _, _ := strings.Cut(s, "+")
	verPart, prePart, hasPre := strings.Cut(core, "-")
	parts := strings.Split(verPart, ".")
	if len(parts) != 3 {
		return semverVersion{}, false
	}
	var nums [3]int
	for i, p := range parts {
		if p == "" || (len(p) > 1 && p[0] == '0') {
			return semverVersion{}, false
		}
		for j := 0; j < len(p); j++ {
			if p[j] < '0' || p[j] > '9' {
				return semverVersion{}, false
			}
		}
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return semverVersion{}, false
		}
		nums[i] = n
	}
	var pre []string
	if hasPre {
		if prePart == "" {
			return semverVersion{}, false
		}
		pre = strings.Split(prePart, ".")
		for _, id := range pre {
			if id == "" {
				return semverVersion{}, false
			}
			allDigits := true
			for j := 0; j < len(id); j++ {
				ch := id[j]
				isDigit := ch >= '0' && ch <= '9'
				isAlpha := (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || ch == '-'
				if !isDigit && !isAlpha {
					return semverVersion{}, false
				}
				if !isDigit {
					allDigits = false
				}
			}
			if allDigits && len(id) > 1 && id[0] == '0' {
				return semverVersion{}, false
			}
		}
	}
	return semverVersion{major: nums[0], minor: nums[1], patch: nums[2], pre: pre}, true
}

// compareSemver 按 SemVer 2.0.0 比较版本号；任一侧非合法 semver（如 development）时返回 0（不触发覆盖或让渡）。
func compareSemver(a, b string) int {
	va, okA := parseSemver(a)
	vb, okB := parseSemver(b)
	if !okA || !okB {
		return 0
	}
	if va.major != vb.major {
		return cmpNum(va.major, vb.major)
	}
	if va.minor != vb.minor {
		return cmpNum(va.minor, vb.minor)
	}
	if va.patch != vb.patch {
		return cmpNum(va.patch, vb.patch)
	}
	if len(va.pre) == 0 && len(vb.pre) == 0 {
		return 0
	}
	if len(va.pre) == 0 {
		return 1
	}
	if len(vb.pre) == 0 {
		return -1
	}
	n := min(len(va.pre), len(vb.pre))
	for i := 0; i < n; i++ {
		if c := comparePreID(va.pre[i], vb.pre[i]); c != 0 {
			return c
		}
	}
	return cmpNum(len(va.pre), len(vb.pre))
}

func comparePreID(a, b string) int {
	na, errA := strconv.Atoi(a)
	nb, errB := strconv.Atoi(b)
	numA, numB := errA == nil && isDigits(a), errB == nil && isDigits(b)
	switch {
	case numA && numB:
		return cmpNum(na, nb)
	case numA:
		return -1
	case numB:
		return 1
	default:
		return strings.Compare(a, b)
	}
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func cmpNum(a, b int) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

func (s *Server) loadGateRolloutState(ctx context.Context) (GateRolloutState, int64, bool, error) {
	st := defaultGateRolloutState()
	row, err := s.Store.Ent.Setting.Query().Where(setting.KeyEQ(gateRolloutSettingKey)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return st, 0, false, nil
		}
		return GateRolloutState{}, 0, false, err
	}
	raw, err := json.Marshal(row.Value)
	if err != nil {
		return GateRolloutState{}, 0, false, err
	}
	if err := json.Unmarshal(raw, &st); err != nil {
		return GateRolloutState{}, 0, false, err
	}
	st.normalize()
	return st, row.Revision, true, nil
}

func (s *Server) loadKernelRolloutState(ctx context.Context) (KernelRolloutState, int64, bool, error) {
	st := defaultKernelRolloutState()
	row, err := s.Store.Ent.Setting.Query().Where(setting.KeyEQ(kernelRolloutSettingKey)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return st, 0, false, nil
		}
		return KernelRolloutState{}, 0, false, err
	}
	raw, err := json.Marshal(row.Value)
	if err != nil {
		return KernelRolloutState{}, 0, false, err
	}
	if err := json.Unmarshal(raw, &st); err != nil {
		return KernelRolloutState{}, 0, false, err
	}
	st.normalize()
	return st, row.Revision, true, nil
}

func (s *Server) saveRolloutSetting(ctx context.Context, key string, doc any, nextRev, expectedDBRev int64, exists bool, now time.Time) error {
	val, encErr := toMap(doc)
	if encErr != nil {
		return encErr
	}
	if !exists {
		err := s.Store.Ent.Setting.Create().
			SetKey(key).
			SetValue(val).
			SetRevision(nextRev).
			SetUpdatedAt(now).
			Exec(ctx)
		if err != nil {
			if ent.IsConstraintError(err) {
				return errRolloutConflict
			}
			return err
		}
		s.notifyConsole("rollout", key)
		return nil
	}
	affected, err := s.Store.Ent.Setting.Update().
		Where(setting.KeyEQ(key), setting.RevisionEQ(expectedDBRev)).
		SetValue(val).
		SetRevision(nextRev).
		SetUpdatedAt(now).
		Save(ctx)
	if err != nil {
		return err
	}
	if affected == 0 {
		return errRolloutConflict
	}
	s.notifyConsole("rollout", key)
	return nil
}

func checkExpectedRevision(expected *int64, current int64) error {
	if expected != nil && *expected != current {
		return errRolloutConflict
	}
	return nil
}

func (s *Server) gateRolloutView(st GateRolloutState) GateRolloutView {
	reason := ""
	if s.Config.GateUpdatesPaused {
		reason = "已通过配置 gate_updates_paused 启用只读硬暂停，禁止自动批量推进（仍允许单台手动更新）"
	}
	return GateRolloutView{
		GateRolloutState: st,
		HardPaused:       s.Config.GateUpdatesPaused,
		HardPauseReason:  reason,
		CenterVersion:    buildinfo.Version,
	}
}

func appendUniqueInt(list []int, v int) []int {
	if containsInt(list, v) {
		return list
	}
	return append(list, v)
}

func batchAllCompleted(batch []int, completed []int) bool {
	if len(batch) == 0 {
		return true
	}
	for _, id := range batch {
		if !containsInt(completed, id) {
			return false
		}
	}
	return true
}

func normalizeRolloutTimeout(raw int) (int, bool) {
	if raw == 0 {
		return defaultRolloutTimeoutSec, true
	}
	if raw < 30 || raw > 3600 {
		return 0, false
	}
	return raw, true
}

func (s *Server) validateRolloutBatches(ctx context.Context, batches [][]int, forbidColocated bool) ([][]int, map[int]*ent.Gate, error) {
	if len(batches) == 0 {
		return nil, nil, &rolloutAPIError{status: 400, code: "invalid_batches", detail: "至少需要一个更新批次"}
	}
	seen := map[int]bool{}
	normalized := make([][]int, 0, len(batches))
	allIDs := make([]int, 0)
	for _, b := range batches {
		if len(b) == 0 {
			return nil, nil, &rolloutAPIError{status: 400, code: "invalid_batches", detail: "批次不能为空"}
		}
		nb := make([]int, 0, len(b))
		for _, id := range b {
			if id <= 0 || seen[id] {
				return nil, nil, &rolloutAPIError{status: 400, code: "invalid_batches", detail: "批次中存在无效或重复的 VPS ID"}
			}
			seen[id] = true
			nb = append(nb, id)
			allIDs = append(allIDs, id)
		}
		normalized = append(normalized, nb)
	}
	gates, err := s.Store.Ent.Gate.Query().Where(gate.IDIn(allIDs...)).All(ctx)
	if err != nil {
		return nil, nil, err
	}
	byID := make(map[int]*ent.Gate, len(gates))
	for _, g := range gates {
		byID[g.ID] = g
	}
	for _, id := range allIDs {
		g, ok := byID[id]
		if !ok {
			return nil, nil, &rolloutAPIError{status: 404, code: "gate_not_found", detail: fmt.Sprintf("找不到 VPS %d", id)}
		}
		if g.Status == gate.StatusRevoked {
			return nil, nil, &rolloutAPIError{status: 409, code: "gate_revoked", detail: fmt.Sprintf("VPS %s 已吊销", g.Name)}
		}
		if forbidColocated && colocated(g) {
			return nil, nil, &rolloutAPIError{status: 409, code: "gate_colocated", detail: fmt.Sprintf("同机 VPS %s 随中心一起更新，不参与远程自动灰度", g.Name)}
		}
	}
	return normalized, byID, nil
}

// gateRolloutHeartbeatTarget 根据 Gate 灰度状态机决定心跳回复中是否携带更新目标。
func (s *Server) gateRolloutHeartbeatTarget(ctx context.Context, g *ent.Gate, gateVersion string, now time.Time) *contracts.ReleaseTarget {
	if s == nil || s.Store == nil || g == nil || s.Config.GateUpdatesPaused || colocated(g) {
		return nil
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	st, _, _, err := s.loadGateRolloutState(ctx)
	if err != nil {
		return nil
	}

	if st.TargetVersion != "" {
		cmp := compareSemver(buildinfo.Version, st.TargetVersion)
		if cmp < 0 && (st.isInProgress() || st.State == rolloutStateCompleted) {
			// 旧版本中心看到更高目标版本的批次时只读让渡：绝不修改批次，绝不下发降级目标。
			return nil
		}
		if cmp > 0 && st.isInProgress() {
			_ = s.Store.Lock.Do(ctx, gateRolloutSettingKey, func(ctx context.Context) error {
				cur, dbRev, exists, err := s.loadGateRolloutState(ctx)
				if err != nil || !cur.isInProgress() || cur.TargetVersion == "" {
					return err
				}
				if compareSemver(buildinfo.Version, cur.TargetVersion) <= 0 {
					return nil
				}
				cur.State = rolloutStateSuperseded
				cur.PauseReason = fmt.Sprintf("中心已升级到 %s，原目标 %s 已失效", buildinfo.Version, cur.TargetVersion)
				cur.UpdatedAt = now
				cur.Revision++
				return s.saveRolloutSetting(ctx, gateRolloutSettingKey, cur, cur.Revision, dbRev, exists, now)
			})
			return nil
		}
	}

	switch st.State {
	case rolloutStateRunning:
		targetVer := firstNonEmpty(st.TargetVersion, buildinfo.Version)
		if gateVersion == targetVer || containsInt(st.CompletedGates, g.ID) {
			return nil
		}
		if st.Cursor < 0 || st.Cursor >= len(st.Batches) || !containsInt(st.Batches[st.Cursor], g.ID) {
			return nil
		}
		if s.releaseMetadataPending(ctx, targetVer) {
			return nil
		}
		preRel := s.releaseTargetForVersion(ctx, g.Arch, targetVer, false)
		if preRel == nil {
			return nil
		}
		eligible := false
		var rolloutRev int64
		err := s.Store.Lock.Do(ctx, gateRolloutSettingKey, func(ctx context.Context) error {
			cur, dbRev, exists, err := s.loadGateRolloutState(ctx)
			if err != nil || cur.State != rolloutStateRunning {
				return err
			}
			if cur.TargetVersion != "" {
				if cmp := compareSemver(buildinfo.Version, cur.TargetVersion); cmp < 0 {
					return nil
				} else if cmp > 0 {
					cur.State = rolloutStateSuperseded
					cur.PauseReason = fmt.Sprintf("中心已升级到 %s，原目标 %s 已失效", buildinfo.Version, cur.TargetVersion)
					cur.UpdatedAt = now
					cur.Revision++
					return s.saveRolloutSetting(ctx, gateRolloutSettingKey, cur, cur.Revision, dbRev, exists, now)
				}
			}
			tv := firstNonEmpty(cur.TargetVersion, buildinfo.Version)
			if gateVersion == tv || containsInt(cur.CompletedGates, g.ID) {
				return nil
			}
			if cur.Cursor < 0 || cur.Cursor >= len(cur.Batches) || !containsInt(cur.Batches[cur.Cursor], g.ID) {
				return nil
			}
			if tv != targetVer {
				if s.releaseMetadataPending(ctx, tv) || s.releaseTargetForVersion(ctx, g.Arch, tv, false) == nil {
					return nil
				}
			}
			targetVer = tv
			eligible = true
			rolloutRev = cur.Revision
			if cur.DispatchedAt[g.ID].IsZero() {
				cur.DispatchedAt[g.ID] = now
				cur.UpdatedAt = now
				cur.Revision++
				rolloutRev = cur.Revision
				return s.saveRolloutSetting(ctx, gateRolloutSettingKey, cur, cur.Revision, dbRev, exists, now)
			}
			return nil
		})
		if err != nil || !eligible {
			return nil
		}
		rel := s.releaseTargetForVersion(ctx, g.Arch, targetVer, false)
		if rel != nil {
			rel.RolloutRevision = rolloutRev
		}
		return rel

	case rolloutStatePaused, rolloutStatePausedOnFailure, rolloutStateSuperseded:
		return nil

	case rolloutStateCompleted, rolloutStateIdle:
		if st.Mode == rolloutModeManual {
			return nil
		}
		if gateVersion == buildinfo.Version {
			return nil
		}
		if s.releaseMetadataPending(ctx, buildinfo.Version) {
			return nil
		}
		return s.releaseTarget(ctx, g.Arch, false)

	default:
		return nil
	}
}

// advanceRolloutsOnHeartbeat 在收到 Gate 心跳时同步推进 gate-rollout 与 kernel-rollout 状态机（供 W1-9 挂入 gate_heartbeat.go）。
func (s *Server) advanceRolloutsOnHeartbeat(ctx context.Context, g *ent.Gate, gateVersion string, kernelsRunning map[string]string, selfUpdate *contracts.SelfUpdateStatus, failedRevision int64, now time.Time) error {
	if s == nil || s.Store == nil || g == nil {
		return nil
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	gateErr := s.advanceGateRolloutOnHeartbeat(ctx, g, gateVersion, selfUpdate, now)
	kernelErr := s.advanceKernelRolloutOnHeartbeat(ctx, g, kernelsRunning, failedRevision, now)
	return errors.Join(gateErr, kernelErr)
}

func (s *Server) advanceGateRolloutOnHeartbeat(ctx context.Context, g *ent.Gate, gateVersion string, selfUpdate *contracts.SelfUpdateStatus, now time.Time) error {
	if colocated(g) {
		return nil
	}
	return s.Store.Lock.Do(ctx, gateRolloutSettingKey, func(ctx context.Context) error {
		st, dbRev, exists, err := s.loadGateRolloutState(ctx)
		if err != nil || !exists || !st.isInProgress() {
			return err
		}
		if st.TargetVersion != "" {
			cmp := compareSemver(buildinfo.Version, st.TargetVersion)
			if cmp < 0 {
				return nil
			}
			if cmp > 0 {
				st.State = rolloutStateSuperseded
				st.PauseReason = fmt.Sprintf("中心已升级到 %s，原目标 %s 已失效", buildinfo.Version, st.TargetVersion)
				st.UpdatedAt = now
				st.Revision++
				return s.saveRolloutSetting(ctx, gateRolloutSettingKey, st, st.Revision, dbRev, exists, now)
			}
		}
		if st.State != rolloutStateRunning || st.Cursor < 0 || st.Cursor >= len(st.Batches) {
			return nil
		}
		curBatch := st.Batches[st.Cursor]
		if !containsInt(curBatch, g.ID) || containsInt(st.CompletedGates, g.ID) {
			return nil
		}

		targetVer := firstNonEmpty(st.TargetVersion, buildinfo.Version)
		since := st.DispatchedAt[g.ID]
		if since.IsZero() {
			since = st.BatchStartedAt
		}
		if since.IsZero() {
			since = st.UpdatedAt
		}
		changed := false
		if gateVersion == targetVer {
			st.CompletedGates = appendUniqueInt(st.CompletedGates, g.ID)
			delete(st.DispatchedAt, g.ID)
			delete(st.FailedGates, g.ID)
			changed = true
			if batchAllCompleted(curBatch, st.CompletedGates) {
				if st.Cursor+1 >= len(st.Batches) {
					st.State = rolloutStateCompleted
					st.BatchStartedAt = time.Time{}
				} else {
					st.Cursor++
					st.BatchStartedAt = now
				}
				st.DispatchedAt = map[int]time.Time{}
			}
		} else if selfUpdate != nil && selfUpdate.State == "failed" && (selfUpdate.Version == "" || selfUpdate.Version == targetVer) && !selfUpdate.At.IsZero() && !selfUpdate.At.Before(since) {
			reason := strings.TrimSpace(selfUpdate.Error)
			if reason == "" {
				reason = "Gate 自更新失败"
			}
			st.FailedGates[g.ID] = reason
			st.State = rolloutStatePausedOnFailure
			st.PauseReason = fmt.Sprintf("VPS %s (%d) 更新到 %s 失败：%s", g.Name, g.ID, targetVer, reason)
			changed = true
		}

		if !changed {
			return nil
		}
		st.UpdatedAt = now
		st.Revision++
		return s.saveRolloutSetting(ctx, gateRolloutSettingKey, st, st.Revision, dbRev, exists, now)
	})
}

func (s *Server) advanceKernelRolloutOnHeartbeat(ctx context.Context, g *ent.Gate, kernelsRunning map[string]string, failedRevision int64, now time.Time) error {
	return s.Store.Lock.Do(ctx, kernelRolloutSettingKey, func(ctx context.Context) error {
		st, dbRev, exists, err := s.loadKernelRolloutState(ctx)
		if err != nil || !exists || st.State != rolloutStateRunning {
			return err
		}
		if st.Cursor < 0 || st.Cursor >= len(st.Batches) {
			return nil
		}
		curBatch := st.Batches[st.Cursor]
		if !containsInt(curBatch, g.ID) || containsInt(st.CompletedGates, g.ID) {
			return nil
		}

		if g.ConfigRevision > 0 && failedRevision >= g.ConfigRevision {
			reason := strings.TrimSpace(g.LastError)
			if reason == "" {
				reason = fmt.Sprintf("内核 %s 配置版本 %d 应用失败", st.Kernel, failedRevision)
			}
			st.FailedGates[g.ID] = reason
			st.State = rolloutStatePausedOnFailure
			st.PauseReason = fmt.Sprintf("VPS %s (%d) 内核 %s 升级到 %s 失败：%s", g.Name, g.ID, st.Kernel, st.TargetVersion, reason)
			st.UpdatedAt = now
			st.Revision++
			return s.saveRolloutSetting(ctx, kernelRolloutSettingKey, st, st.Revision, dbRev, exists, now)
		}

		if kernelsRunning[st.Kernel] != st.TargetVersion || g.AppliedRevision < g.ConfigRevision {
			return nil
		}

		st.CompletedGates = appendUniqueInt(st.CompletedGates, g.ID)
		delete(st.DispatchedAt, g.ID)
		delete(st.FailedGates, g.ID)
		if batchAllCompleted(curBatch, st.CompletedGates) {
			if st.Cursor+1 >= len(st.Batches) {
				st.State = rolloutStateCompleted
				st.DispatchedAt = map[int]time.Time{}
			} else {
				st.Cursor++
				st.DispatchedAt = map[int]time.Time{}
				if err := s.dispatchKernelBatch(ctx, st.Kernel, st.TargetVersion, st.Batches[st.Cursor], st.CompletedGates, st.DispatchedAt, now); err != nil {
					return err
				}
			}
		}
		st.UpdatedAt = now
		st.Revision++
		return s.saveRolloutSetting(ctx, kernelRolloutSettingKey, st, st.Revision, dbRev, exists, now)
	})
}

func (s *Server) dispatchKernelBatch(ctx context.Context, kernel, targetVersion string, batch []int, completed []int, dispatchedAt map[int]time.Time, now time.Time) error {
	for _, gid := range batch {
		if containsInt(completed, gid) {
			continue
		}
		g, err := s.Store.Ent.Gate.Get(ctx, gid)
		if err != nil {
			return err
		}
		pins := maps.Clone(g.KernelPins)
		if pins == nil {
			pins = map[string]string{}
		}
		pins[kernel] = targetVersion
		if err := s.Store.Ent.Gate.UpdateOneID(gid).SetKernelPins(pins).Exec(ctx); err != nil {
			return err
		}
		if _, err := s.bumpGate(ctx, gid); err != nil {
			return err
		}
		dispatchedAt[gid] = now
	}
	return nil
}

// CheckRolloutTimeouts 检查 gate-rollout 与 kernel-rollout 当前批次中已下发但超时未完成上报的 Gate（供 W1-9 挂入 maintenance）。
func (s *Server) CheckRolloutTimeouts(ctx context.Context, now time.Time) error {
	if s == nil || s.Store == nil {
		return nil
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	var gateErr error
	if !s.Config.GateUpdatesPaused {
		gateErr = s.checkGateRolloutTimeout(ctx, now)
	}
	kernelErr := s.checkKernelRolloutTimeout(ctx, now)
	return errors.Join(gateErr, kernelErr)
}

func (s *Server) evaluateBatchTimeout(ctx context.Context, batch, completed []int, dispatchedAt map[int]time.Time, batchStartedAt, updatedAt time.Time, timeout time.Duration, now time.Time, failedGates map[int]string) ([]int, error) {
	pendingIDs := make([]int, 0, len(batch))
	for _, gid := range batch {
		if !containsInt(completed, gid) {
			pendingIDs = append(pendingIDs, gid)
		}
	}
	if len(pendingIDs) == 0 {
		return nil, nil
	}
	gates, err := s.Store.Ent.Gate.Query().Where(gate.IDIn(pendingIDs...)).All(ctx)
	if err != nil {
		return nil, err
	}
	byID := make(map[int]*ent.Gate, len(gates))
	for _, g := range gates {
		byID[g.ID] = g
	}
	var failedIDs []int
	for _, gid := range pendingIDs {
		g, ok := byID[gid]
		if !ok {
			failedGates[gid] = "VPS 已不存在"
			failedIDs = append(failedIDs, gid)
			continue
		}
		if g.Status == gate.StatusRevoked {
			failedGates[gid] = "VPS 已吊销"
			failedIDs = append(failedIDs, gid)
			continue
		}
		at, dispatched := dispatchedAt[gid]
		if dispatched && !at.IsZero() {
			if now.Sub(at) > timeout {
				failedGates[gid] = "更新后超时未上报目标版本"
				failedIDs = append(failedIDs, gid)
			}
			continue
		}
		since := batchStartedAt
		if since.IsZero() {
			since = updatedAt
		}
		if !since.IsZero() && now.Sub(since) > timeout {
			failedGates[gid] = "节点离线或超时未领取更新"
			failedIDs = append(failedIDs, gid)
		}
	}
	return failedIDs, nil
}

func (s *Server) checkGateRolloutTimeout(ctx context.Context, now time.Time) error {
	return s.Store.Lock.Do(ctx, gateRolloutSettingKey, func(ctx context.Context) error {
		st, dbRev, exists, err := s.loadGateRolloutState(ctx)
		if err != nil || !exists || !st.isInProgress() {
			return err
		}
		if st.TargetVersion != "" {
			cmp := compareSemver(buildinfo.Version, st.TargetVersion)
			if cmp < 0 {
				return nil
			}
			if cmp > 0 {
				st.State = rolloutStateSuperseded
				st.PauseReason = fmt.Sprintf("中心已升级到 %s，原目标 %s 已失效", buildinfo.Version, st.TargetVersion)
				st.UpdatedAt = now
				st.Revision++
				return s.saveRolloutSetting(ctx, gateRolloutSettingKey, st, st.Revision, dbRev, exists, now)
			}
		}
		if st.State != rolloutStateRunning || st.Cursor < 0 || st.Cursor >= len(st.Batches) {
			return nil
		}
		failedIDs, err := s.evaluateBatchTimeout(ctx, st.Batches[st.Cursor], st.CompletedGates, st.DispatchedAt, st.BatchStartedAt, st.UpdatedAt, time.Duration(st.TimeoutSec)*time.Second, now, st.FailedGates)
		if err != nil || len(failedIDs) == 0 {
			return err
		}
		st.State = rolloutStatePausedOnFailure
		st.PauseReason = fmt.Sprintf("批次 %d 中 VPS %v 更新超时或不可用", st.Cursor+1, failedIDs)
		st.UpdatedAt = now
		st.Revision++
		return s.saveRolloutSetting(ctx, gateRolloutSettingKey, st, st.Revision, dbRev, exists, now)
	})
}

func (s *Server) checkKernelRolloutTimeout(ctx context.Context, now time.Time) error {
	return s.Store.Lock.Do(ctx, kernelRolloutSettingKey, func(ctx context.Context) error {
		st, dbRev, exists, err := s.loadKernelRolloutState(ctx)
		if err != nil || !exists || st.State != rolloutStateRunning {
			return err
		}
		if st.Cursor < 0 || st.Cursor >= len(st.Batches) {
			return nil
		}
		failedIDs, err := s.evaluateBatchTimeout(ctx, st.Batches[st.Cursor], st.CompletedGates, st.DispatchedAt, time.Time{}, st.UpdatedAt, time.Duration(st.TimeoutSec)*time.Second, now, st.FailedGates)
		if err != nil || len(failedIDs) == 0 {
			return err
		}
		st.State = rolloutStatePausedOnFailure
		st.PauseReason = fmt.Sprintf("批次 %d 中 VPS %v 内核升级超时或不可用", st.Cursor+1, failedIDs)
		st.UpdatedAt = now
		st.Revision++
		return s.saveRolloutSetting(ctx, kernelRolloutSettingKey, st, st.Revision, dbRev, exists, now)
	})
}

// rolloutRoutes 注册 Gate 与内核灰度滚动升级管理路由（供 W1-9 挂入 server.go）。
func (s *Server) rolloutRoutes(admin *gin.RouterGroup) {
	admin.GET("/rollout/gate", s.getGateRollout)
	admin.PUT("/rollout/gate/mode", s.putGateRolloutMode)
	admin.POST("/rollout/gate/start", s.startGateRollout)
	admin.POST("/rollout/gate/pause", s.pauseGateRollout)
	admin.POST("/rollout/gate/resume", s.resumeGateRollout)
	admin.POST("/rollout/gate/abort", s.abortGateRollout)

	admin.GET("/rollout/kernel", s.getKernelRollout)
	admin.POST("/rollout/kernel/start", s.startKernelRollout)
	admin.POST("/rollout/kernel/pause", s.pauseKernelRollout)
	admin.POST("/rollout/kernel/resume", s.resumeKernelRollout)
	admin.POST("/rollout/kernel/abort", s.abortKernelRollout)
}

func bindOptional(c *gin.Context, v any) bool {
	if c.Request.Body == nil || c.Request.ContentLength == 0 {
		return true
	}
	raw, err := io.ReadAll(io.LimitReader(c.Request.Body, 1<<20+1))
	if err != nil || len(raw) > 1<<20 {
		failure(c, 400, "invalid_request")
		return false
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return true
	}
	if err := json.Unmarshal(raw, v); err != nil {
		failure(c, 400, "invalid_request")
		return false
	}
	return true
}

func respondRolloutErr(c *gin.Context, err error) {
	if errors.Is(err, errRolloutConflict) {
		failure(c, 409, "rollout_conflict")
		return
	}
	var apiErr *rolloutAPIError
	if errors.As(err, &apiErr) {
		if apiErr.detail != "" {
			failDetail(c, apiErr.status, apiErr.code, apiErr.detail, nil)
		} else {
			failure(c, apiErr.status, apiErr.code)
		}
		return
	}
	failInternal(c, 503, "rollout_unavailable", err)
}

func (s *Server) getGateRollout(c *gin.Context) {
	ctx := c.Request.Context()
	st, _, _, err := s.loadGateRolloutState(ctx)
	if err != nil {
		failInternal(c, 503, "rollout_unavailable", err)
		return
	}
	if st.isInProgress() && st.TargetVersion != "" && compareSemver(buildinfo.Version, st.TargetVersion) > 0 {
		now := time.Now().UTC()
		_ = s.Store.Lock.Do(ctx, gateRolloutSettingKey, func(ctx context.Context) error {
			cur, dbRev, exists, err := s.loadGateRolloutState(ctx)
			if err != nil || !cur.isInProgress() || cur.TargetVersion == "" {
				return err
			}
			if compareSemver(buildinfo.Version, cur.TargetVersion) <= 0 {
				st = cur
				return nil
			}
			cur.State = rolloutStateSuperseded
			cur.PauseReason = fmt.Sprintf("中心已升级到 %s，原目标 %s 已失效", buildinfo.Version, cur.TargetVersion)
			cur.UpdatedAt = now
			cur.Revision++
			if err := s.saveRolloutSetting(ctx, gateRolloutSettingKey, cur, cur.Revision, dbRev, exists, now); err != nil {
				return err
			}
			st = cur
			return nil
		})
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(200, s.gateRolloutView(st))
}

func (s *Server) putGateRolloutMode(c *gin.Context) {
	var req struct {
		Mode             string `json:"mode"`
		ExpectedRevision *int64 `json:"expected_revision,omitempty"`
	}
	if !bind(c, &req) {
		return
	}
	if req.Mode != rolloutModeAuto && req.Mode != rolloutModeManual {
		failure(c, 400, "invalid_mode")
		return
	}
	now := time.Now().UTC()
	var updated GateRolloutState
	err := s.Store.Lock.Do(c.Request.Context(), gateRolloutSettingKey, func(ctx context.Context) error {
		st, dbRev, exists, err := s.loadGateRolloutState(ctx)
		if err != nil {
			return err
		}
		if err := checkExpectedRevision(req.ExpectedRevision, st.Revision); err != nil {
			return err
		}
		if st.isInProgress() && st.TargetVersion != "" && compareSemver(buildinfo.Version, st.TargetVersion) < 0 {
			return &rolloutAPIError{status: 409, code: "rollout_newer_center_active", detail: "当前存在更高版本中心发起的滚动任务，旧版本中心只读让渡"}
		}
		if req.Mode == rolloutModeAuto && (st.isInProgress() || st.State == rolloutStateSuperseded) {
			return &rolloutAPIError{status: 409, code: "rollout_already_active", detail: "当前存在进行中或未清理的灰度任务，请先中止或清理后再切换为自动跟随"}
		}
		st.Mode = req.Mode
		if req.Mode == rolloutModeAuto && st.State == rolloutStateCompleted {
			st.TargetVersion = ""
			st.Batches = [][]int{}
			st.Cursor = 0
			st.State = rolloutStateIdle
			st.PauseReason = ""
			st.BatchStartedAt = time.Time{}
			st.DispatchedAt = map[int]time.Time{}
			st.CompletedGates = []int{}
			st.FailedGates = map[int]string{}
		}
		st.UpdatedAt = now
		st.Revision++
		if err := s.saveRolloutSetting(ctx, gateRolloutSettingKey, st, st.Revision, dbRev, exists, now); err != nil {
			return err
		}
		updated = st
		return nil
	})
	if err != nil {
		respondRolloutErr(c, err)
		return
	}
	s.audit(c, "rollout.gate.mode", req.Mode, "ok")
	c.JSON(200, s.gateRolloutView(updated))
}

func (s *Server) startGateRollout(c *gin.Context) {
	var req struct {
		TargetVersion    string  `json:"target_version"`
		Batches          [][]int `json:"batches"`
		TimeoutSec       int     `json:"timeout_sec,omitempty"`
		ExpectedRevision *int64  `json:"expected_revision,omitempty"`
	}
	if !bind(c, &req) {
		return
	}
	if s.Config.GateUpdatesPaused {
		respondRolloutErr(c, &rolloutAPIError{status: 409, code: "rollout_hard_paused", detail: "已启用 gate_updates_paused 只读硬暂停，禁止发起批量灰度滚动升级"})
		return
	}
	targetVer := strings.TrimSpace(req.TargetVersion)
	if targetVer == "" {
		targetVer = buildinfo.Version
	}
	if targetVer != buildinfo.Version {
		respondRolloutErr(c, &rolloutAPIError{status: 400, code: "invalid_version", detail: fmt.Sprintf("Gate 灰度升级目标版本必须与中心当前版本（%s）一致", buildinfo.Version)})
		return
	}
	timeoutSec, ok := normalizeRolloutTimeout(req.TimeoutSec)
	if !ok {
		failure(c, 400, "invalid_timeout")
		return
	}

	ctx := c.Request.Context()
	batches, byID, err := s.validateRolloutBatches(ctx, req.Batches, true)
	if err != nil {
		respondRolloutErr(c, err)
		return
	}
	var upToDateNames []string
	for _, b := range batches {
		for _, id := range b {
			if g := byID[id]; g != nil && g.Version == targetVer {
				upToDateNames = append(upToDateNames, g.Name)
			}
		}
	}
	if len(upToDateNames) > 0 {
		respondRolloutErr(c, &rolloutAPIError{status: 409, code: "gate_up_to_date", detail: fmt.Sprintf("以下 VPS 已是目标版本 %s，无需灰度升级：%s", targetVer, strings.Join(upToDateNames, "、"))})
		return
	}

	now := time.Now().UTC()
	var updated GateRolloutState
	err = s.Store.Lock.Do(ctx, gateRolloutSettingKey, func(ctx context.Context) error {
		st, dbRev, exists, err := s.loadGateRolloutState(ctx)
		if err != nil {
			return err
		}
		if err := checkExpectedRevision(req.ExpectedRevision, st.Revision); err != nil {
			return err
		}
		if st.isInProgress() {
			if st.TargetVersion != "" && compareSemver(buildinfo.Version, st.TargetVersion) < 0 {
				return &rolloutAPIError{status: 409, code: "rollout_newer_center_active", detail: "当前存在更高版本中心发起的滚动任务，旧版本中心只读让渡"}
			}
			if st.TargetVersion != "" && compareSemver(buildinfo.Version, st.TargetVersion) > 0 {
				// 允许新版本中心在旧任务之上直接重新发起新版本灰度。
			} else {
				return &rolloutAPIError{status: 409, code: "rollout_already_active", detail: "已有进行中的 Gate 滚动升级任务"}
			}
		}
		if st.Mode != rolloutModeManual {
			return &rolloutAPIError{status: 409, code: "rollout_mode_auto", detail: "当前处于自动跟随模式，请先切换为手动灰度模式后再规划批次"}
		}
		updated = GateRolloutState{
			Revision:       st.Revision + 1,
			Mode:           st.Mode,
			TargetVersion:  targetVer,
			Batches:        batches,
			Cursor:         0,
			State:          rolloutStateRunning,
			PauseReason:    "",
			TimeoutSec:     timeoutSec,
			BatchStartedAt: now,
			DispatchedAt:   map[int]time.Time{},
			CompletedGates: []int{},
			FailedGates:    map[int]string{},
			UpdatedAt:      now,
		}
		return s.saveRolloutSetting(ctx, gateRolloutSettingKey, updated, updated.Revision, dbRev, exists, now)
	})
	if err != nil {
		respondRolloutErr(c, err)
		return
	}
	s.audit(c, "rollout.gate.start", targetVer, "ok")
	c.JSON(200, s.gateRolloutView(updated))
}

func (s *Server) pauseGateRollout(c *gin.Context) {
	var req struct {
		Reason           string `json:"reason,omitempty"`
		ExpectedRevision *int64 `json:"expected_revision,omitempty"`
	}
	if !bindOptional(c, &req) {
		return
	}
	now := time.Now().UTC()
	var updated GateRolloutState
	err := s.Store.Lock.Do(c.Request.Context(), gateRolloutSettingKey, func(ctx context.Context) error {
		st, dbRev, exists, err := s.loadGateRolloutState(ctx)
		if err != nil {
			return err
		}
		if err := checkExpectedRevision(req.ExpectedRevision, st.Revision); err != nil {
			return err
		}
		if st.isInProgress() && st.TargetVersion != "" && compareSemver(buildinfo.Version, st.TargetVersion) < 0 {
			return &rolloutAPIError{status: 409, code: "rollout_newer_center_active", detail: "当前存在更高版本中心发起的滚动任务，旧版本中心只读让渡"}
		}
		if st.State != rolloutStateRunning {
			return &rolloutAPIError{status: 409, code: "rollout_not_running"}
		}
		st.State = rolloutStatePaused
		st.PauseReason = firstNonEmpty(strings.TrimSpace(req.Reason), "管理员手动暂停")
		st.UpdatedAt = now
		st.Revision++
		if err := s.saveRolloutSetting(ctx, gateRolloutSettingKey, st, st.Revision, dbRev, exists, now); err != nil {
			return err
		}
		updated = st
		return nil
	})
	if err != nil {
		respondRolloutErr(c, err)
		return
	}
	s.audit(c, "rollout.gate.pause", updated.TargetVersion, "ok")
	c.JSON(200, s.gateRolloutView(updated))
}

func (s *Server) resumeGateRollout(c *gin.Context) {
	var req struct {
		ExpectedRevision *int64 `json:"expected_revision,omitempty"`
	}
	if !bindOptional(c, &req) {
		return
	}
	if s.Config.GateUpdatesPaused {
		respondRolloutErr(c, &rolloutAPIError{status: 409, code: "rollout_hard_paused", detail: "已启用 gate_updates_paused 只读硬暂停，禁止继续批量灰度滚动升级"})
		return
	}
	now := time.Now().UTC()
	var updated GateRolloutState
	err := s.Store.Lock.Do(c.Request.Context(), gateRolloutSettingKey, func(ctx context.Context) error {
		st, dbRev, exists, err := s.loadGateRolloutState(ctx)
		if err != nil {
			return err
		}
		if err := checkExpectedRevision(req.ExpectedRevision, st.Revision); err != nil {
			return err
		}
		if st.isInProgress() && st.TargetVersion != "" {
			if cmp := compareSemver(buildinfo.Version, st.TargetVersion); cmp < 0 {
				return &rolloutAPIError{status: 409, code: "rollout_newer_center_active", detail: "当前存在更高版本中心发起的滚动任务，旧版本中心只读让渡"}
			} else if cmp > 0 {
				st.State = rolloutStateSuperseded
				st.PauseReason = fmt.Sprintf("中心已升级到 %s，原目标 %s 已失效", buildinfo.Version, st.TargetVersion)
				st.UpdatedAt = now
				st.Revision++
				if err := s.saveRolloutSetting(ctx, gateRolloutSettingKey, st, st.Revision, dbRev, exists, now); err != nil {
					return err
				}
				return &rolloutAPIError{status: 409, code: "rollout_superseded", detail: st.PauseReason}
			}
		}
		if st.State != rolloutStatePaused && st.State != rolloutStatePausedOnFailure {
			return &rolloutAPIError{status: 409, code: "rollout_not_paused"}
		}
		st.State = rolloutStateRunning
		st.PauseReason = ""
		st.BatchStartedAt = now
		st.DispatchedAt = map[int]time.Time{}
		st.FailedGates = map[int]string{}
		st.UpdatedAt = now
		st.Revision++
		if err := s.saveRolloutSetting(ctx, gateRolloutSettingKey, st, st.Revision, dbRev, exists, now); err != nil {
			return err
		}
		updated = st
		return nil
	})
	if err != nil {
		respondRolloutErr(c, err)
		return
	}
	s.audit(c, "rollout.gate.resume", updated.TargetVersion, "ok")
	c.JSON(200, s.gateRolloutView(updated))
}

func (s *Server) abortGateRollout(c *gin.Context) {
	var req struct {
		ExpectedRevision *int64 `json:"expected_revision,omitempty"`
	}
	if !bindOptional(c, &req) {
		return
	}
	now := time.Now().UTC()
	var updated GateRolloutState
	var prevTarget string
	err := s.Store.Lock.Do(c.Request.Context(), gateRolloutSettingKey, func(ctx context.Context) error {
		st, dbRev, exists, err := s.loadGateRolloutState(ctx)
		if err != nil {
			return err
		}
		if err := checkExpectedRevision(req.ExpectedRevision, st.Revision); err != nil {
			return err
		}
		if st.isInProgress() && st.TargetVersion != "" && compareSemver(buildinfo.Version, st.TargetVersion) < 0 {
			return &rolloutAPIError{status: 409, code: "rollout_newer_center_active", detail: "当前存在更高版本中心发起的滚动任务，旧版本中心只读让渡"}
		}
		if !st.isInProgress() && st.State != rolloutStateSuperseded {
			return &rolloutAPIError{status: 409, code: "rollout_not_active"}
		}
		prevTarget = st.TargetVersion
		updated = GateRolloutState{
			Revision:       st.Revision + 1,
			Mode:           st.Mode,
			Batches:        [][]int{},
			State:          rolloutStateIdle,
			TimeoutSec:     st.TimeoutSec,
			DispatchedAt:   map[int]time.Time{},
			CompletedGates: []int{},
			FailedGates:    map[int]string{},
			UpdatedAt:      now,
		}
		return s.saveRolloutSetting(ctx, gateRolloutSettingKey, updated, updated.Revision, dbRev, exists, now)
	})
	if err != nil {
		respondRolloutErr(c, err)
		return
	}
	s.audit(c, "rollout.gate.abort", prevTarget, "ok")
	c.JSON(200, s.gateRolloutView(updated))
}

func (s *Server) getKernelRollout(c *gin.Context) {
	st, _, _, err := s.loadKernelRolloutState(c.Request.Context())
	if err != nil {
		failInternal(c, 503, "rollout_unavailable", err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(200, st)
}

func (s *Server) startKernelRollout(c *gin.Context) {
	var req struct {
		Kernel           string  `json:"kernel"`
		TargetVersion    string  `json:"target_version"`
		Batches          [][]int `json:"batches"`
		TimeoutSec       int     `json:"timeout_sec,omitempty"`
		ExpectedRevision *int64  `json:"expected_revision,omitempty"`
	}
	if !bind(c, &req) {
		return
	}
	if req.Kernel != "xray" && req.Kernel != "sing-box" {
		failure(c, 400, "invalid_kernel")
		return
	}
	targetVer := strings.TrimSpace(req.TargetVersion)
	if targetVer == "" {
		failure(c, 400, "invalid_version")
		return
	}
	timeoutSec, ok := normalizeRolloutTimeout(req.TimeoutSec)
	if !ok {
		failure(c, 400, "invalid_timeout")
		return
	}

	ctx := c.Request.Context()
	batches, byID, err := s.validateRolloutBatches(ctx, req.Batches, false)
	if err != nil {
		respondRolloutErr(c, err)
		return
	}
	var upToDateNames []string
	for _, b := range batches {
		for _, id := range b {
			if g := byID[id]; g != nil && g.KernelsRunning != nil && g.KernelsRunning[req.Kernel] == targetVer {
				upToDateNames = append(upToDateNames, g.Name)
			}
		}
	}
	if len(upToDateNames) > 0 {
		respondRolloutErr(c, &rolloutAPIError{status: 409, code: "gate_up_to_date", detail: fmt.Sprintf("以下 VPS 的 %s 内核已运行目标版本 %s，无需灰度升级：%s", req.Kernel, targetVer, strings.Join(upToDateNames, "、"))})
		return
	}

	now := time.Now().UTC()
	var updated KernelRolloutState
	err = s.Store.Lock.Do(ctx, kernelRolloutSettingKey, func(ctx context.Context) error {
		st, dbRev, exists, err := s.loadKernelRolloutState(ctx)
		if err != nil {
			return err
		}
		if err := checkExpectedRevision(req.ExpectedRevision, st.Revision); err != nil {
			return err
		}
		if st.isInProgress() {
			return &rolloutAPIError{status: 409, code: "rollout_already_active", detail: "已有进行中的内核滚动升级任务"}
		}
		updated = KernelRolloutState{
			Revision:       st.Revision + 1,
			Kernel:         req.Kernel,
			TargetVersion:  targetVer,
			Batches:        batches,
			Cursor:         0,
			State:          rolloutStateRunning,
			PauseReason:    "",
			TimeoutSec:     timeoutSec,
			DispatchedAt:   map[int]time.Time{},
			CompletedGates: []int{},
			FailedGates:    map[int]string{},
			UpdatedAt:      now,
		}
		if err := s.dispatchKernelBatch(ctx, updated.Kernel, updated.TargetVersion, updated.Batches[0], updated.CompletedGates, updated.DispatchedAt, now); err != nil {
			return err
		}
		return s.saveRolloutSetting(ctx, kernelRolloutSettingKey, updated, updated.Revision, dbRev, exists, now)
	})
	if err != nil {
		respondRolloutErr(c, err)
		return
	}
	s.audit(c, "rollout.kernel.start", updated.Kernel+" "+updated.TargetVersion, "ok")
	c.JSON(200, updated)
}

func (s *Server) pauseKernelRollout(c *gin.Context) {
	var req struct {
		Reason           string `json:"reason,omitempty"`
		ExpectedRevision *int64 `json:"expected_revision,omitempty"`
	}
	if !bindOptional(c, &req) {
		return
	}
	now := time.Now().UTC()
	var updated KernelRolloutState
	err := s.Store.Lock.Do(c.Request.Context(), kernelRolloutSettingKey, func(ctx context.Context) error {
		st, dbRev, exists, err := s.loadKernelRolloutState(ctx)
		if err != nil {
			return err
		}
		if err := checkExpectedRevision(req.ExpectedRevision, st.Revision); err != nil {
			return err
		}
		if st.State != rolloutStateRunning {
			return &rolloutAPIError{status: 409, code: "rollout_not_running"}
		}
		st.State = rolloutStatePaused
		st.PauseReason = firstNonEmpty(strings.TrimSpace(req.Reason), "管理员手动暂停")
		st.UpdatedAt = now
		st.Revision++
		if err := s.saveRolloutSetting(ctx, kernelRolloutSettingKey, st, st.Revision, dbRev, exists, now); err != nil {
			return err
		}
		updated = st
		return nil
	})
	if err != nil {
		respondRolloutErr(c, err)
		return
	}
	s.audit(c, "rollout.kernel.pause", updated.Kernel+" "+updated.TargetVersion, "ok")
	c.JSON(200, updated)
}

func (s *Server) resumeKernelRollout(c *gin.Context) {
	var req struct {
		ExpectedRevision *int64 `json:"expected_revision,omitempty"`
	}
	if !bindOptional(c, &req) {
		return
	}
	now := time.Now().UTC()
	var updated KernelRolloutState
	err := s.Store.Lock.Do(c.Request.Context(), kernelRolloutSettingKey, func(ctx context.Context) error {
		st, dbRev, exists, err := s.loadKernelRolloutState(ctx)
		if err != nil {
			return err
		}
		if err := checkExpectedRevision(req.ExpectedRevision, st.Revision); err != nil {
			return err
		}
		if st.State != rolloutStatePaused && st.State != rolloutStatePausedOnFailure {
			return &rolloutAPIError{status: 409, code: "rollout_not_paused"}
		}
		if st.Cursor < 0 || st.Cursor >= len(st.Batches) {
			return &rolloutAPIError{status: 409, code: "rollout_not_paused"}
		}
		st.State = rolloutStateRunning
		st.PauseReason = ""
		st.DispatchedAt = map[int]time.Time{}
		st.FailedGates = map[int]string{}
		if err := s.dispatchKernelBatch(ctx, st.Kernel, st.TargetVersion, st.Batches[st.Cursor], st.CompletedGates, st.DispatchedAt, now); err != nil {
			return err
		}
		st.UpdatedAt = now
		st.Revision++
		if err := s.saveRolloutSetting(ctx, kernelRolloutSettingKey, st, st.Revision, dbRev, exists, now); err != nil {
			return err
		}
		updated = st
		return nil
	})
	if err != nil {
		respondRolloutErr(c, err)
		return
	}
	s.audit(c, "rollout.kernel.resume", updated.Kernel+" "+updated.TargetVersion, "ok")
	c.JSON(200, updated)
}

func (s *Server) abortKernelRollout(c *gin.Context) {
	var req struct {
		ExpectedRevision *int64 `json:"expected_revision,omitempty"`
	}
	if !bindOptional(c, &req) {
		return
	}
	now := time.Now().UTC()
	var updated KernelRolloutState
	var prevTarget string
	err := s.Store.Lock.Do(c.Request.Context(), kernelRolloutSettingKey, func(ctx context.Context) error {
		st, dbRev, exists, err := s.loadKernelRolloutState(ctx)
		if err != nil {
			return err
		}
		if err := checkExpectedRevision(req.ExpectedRevision, st.Revision); err != nil {
			return err
		}
		if !st.isInProgress() {
			return &rolloutAPIError{status: 409, code: "rollout_not_active"}
		}
		prevTarget = st.Kernel + " " + st.TargetVersion
		updated = KernelRolloutState{
			Revision:       st.Revision + 1,
			Batches:        [][]int{},
			State:          rolloutStateIdle,
			TimeoutSec:     st.TimeoutSec,
			DispatchedAt:   map[int]time.Time{},
			CompletedGates: []int{},
			FailedGates:    map[int]string{},
			UpdatedAt:      now,
		}
		return s.saveRolloutSetting(ctx, kernelRolloutSettingKey, updated, updated.Revision, dbRev, exists, now)
	})
	if err != nil {
		respondRolloutErr(c, err)
		return
	}
	s.audit(c, "rollout.kernel.abort", prevTarget, "ok")
	c.JSON(200, updated)
}

// Keep slices import used for deterministic ordering if needed in tests/helpers.
var _ = slices.Contains[[]int, int]
