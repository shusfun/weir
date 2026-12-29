package center

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/shusfun/weir/packages/contracts"
)

func deliveredConfigKey(gid int) string  { return gateDeliveredConfigKeyPrefix + itoa(gid) }
func deliveredPendingKey(gid int) string { return gateDeliveredPendingKeyPrefix + itoa(gid) }
func restartHoldKey(gid int) string      { return gateRestartHoldKeyPrefix + itoa(gid) }
func restartAllowKey(gid int) string     { return gateRestartAllowKeyPrefix + itoa(gid) }

func marshalDeliveredProjection(cfg contracts.GateConfig) (string, error) {
	p, err := projectGateConfig(cfg, time.Now().UTC())
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func restartWindowLockKey(gid int) string { return "gate-restart-window:" + itoa(gid) }

func (s *Server) clearRestartStateUpTo(ctx context.Context, gid int, appliedRev int64) error {
	if hold, hasHold, err := s.loadRestartHold(ctx, gid); err != nil {
		return err
	} else if hasHold && hold != nil && hold.Revision <= appliedRev {
		if err := s.clearRestartHold(ctx, gid); err != nil {
			return err
		}
	}
	if allowRev, hasAllow, err := s.loadRestartAllowRevision(ctx, gid); err != nil {
		return err
	} else if hasAllow && allowRev <= appliedRev {
		if err := s.clearRestartAllow(ctx, gid); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) loadDeliveredProjection(ctx context.Context, gid int) (gateDeliveredProjection, bool, error) {
	raw, ok, err := s.Store.KV.Get(ctx, deliveredConfigKey(gid))
	if err != nil || !ok || raw == "" {
		return gateDeliveredProjection{}, false, err
	}
	var p gateDeliveredProjection
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return gateDeliveredProjection{}, false, err
	}
	return p, true, nil
}

// recordPendingDelivery 在下发时仅暂存待确认投影，等 Gate 回执应用成功后由 confirmDeliveredConfig 提升为正式基线。
func (s *Server) recordPendingDelivery(ctx context.Context, gid int, cfg contracts.GateConfig) error {
	if cfg.ExecutionOnly || cfg.CertOnly {
		return nil
	}
	raw, err := marshalDeliveredProjection(cfg)
	if err != nil {
		return err
	}
	return s.Store.Lock.Do(ctx, restartWindowLockKey(gid), func(ctx context.Context) error {
		if existingRaw, ok, err := s.Store.KV.Get(ctx, deliveredPendingKey(gid)); err != nil {
			return err
		} else if ok && existingRaw != "" {
			var existing gateDeliveredProjection
			if err := json.Unmarshal([]byte(existingRaw), &existing); err != nil {
				// 解码失败先留存首份原始坏值再写入新 pending，避免静默覆盖现场。
				operationStage(ctx, "gate.restart_window.pending_decode", "gate_id", gid)(err)
				created, backupErr := s.Store.KV.SetNX(ctx, deliveredPendingKey(gid)+".corrupt", existingRaw, 0)
				if backupErr != nil {
					return backupErr
				}
				if !created {
					operationStage(ctx, "gate.restart_window.pending_corrupt_backup", "gate_id", gid, "saved", false, "reason", "已有损坏备份，本次损坏值未另存")(nil)
				}
			} else if existing.Revision > cfg.Revision {
				return nil
			}
		}
		return s.Store.KV.Set(ctx, deliveredPendingKey(gid), raw, 0)
	})
}

// confirmDeliveredConfig 在 Gate 确认应用成功且 AppliedRevision 覆盖暂存版本后提升基线并按版本清理等待态。
func (s *Server) confirmDeliveredConfig(ctx context.Context, gid int, appliedRev int64) error {
	if appliedRev <= 0 {
		return nil
	}
	return s.Store.Lock.Do(ctx, restartWindowLockKey(gid), func(ctx context.Context) error {
		promoted := false
		raw, ok, err := s.Store.KV.Get(ctx, deliveredPendingKey(gid))
		if err != nil {
			return err
		}
		if ok && raw != "" {
			var p gateDeliveredProjection
			if err := json.Unmarshal([]byte(raw), &p); err != nil {
				return err
			}
			if appliedRev >= p.Revision {
				if err := s.Store.KV.Set(ctx, deliveredConfigKey(gid), raw, 0); err != nil {
					return err
				}
				if err := s.Store.KV.Del(ctx, deliveredPendingKey(gid)); err != nil {
					return err
				}
				promoted = true
			}
		}
		if promoted {
			s.restartWindows().clearClassified(gid)
		}
		return s.clearRestartStateUpTo(ctx, gid, appliedRev)
	})
}

func (s *Server) recordDeliveredConfig(ctx context.Context, gid int, cfg contracts.GateConfig) error {
	if cfg.ExecutionOnly || cfg.CertOnly {
		return nil
	}
	raw, err := marshalDeliveredProjection(cfg)
	if err != nil {
		return err
	}
	return s.Store.Lock.Do(ctx, restartWindowLockKey(gid), func(ctx context.Context) error {
		if err := s.Store.KV.Set(ctx, deliveredConfigKey(gid), raw, 0); err != nil {
			return err
		}
		s.restartWindows().clearClassified(gid)
		return s.clearRestartStateUpTo(ctx, gid, cfg.Revision)
	})
}

func (s *Server) loadRestartHold(ctx context.Context, gid int) (*restartHold, bool, error) {
	raw, ok, err := s.Store.KV.Get(ctx, restartHoldKey(gid))
	if err != nil {
		return nil, false, err
	}
	if !ok || raw == "" {
		s.restartWindows().setHold(gid, false)
		return nil, false, nil
	}
	var h restartHold
	if err := json.Unmarshal([]byte(raw), &h); err != nil {
		return nil, false, err
	}
	s.restartWindows().setHold(gid, true)
	return &h, true, nil
}

func (s *Server) saveRestartHold(ctx context.Context, gid int, h restartHold) error {
	raw, err := json.Marshal(h)
	if err != nil {
		return err
	}
	if err := s.Store.KV.Set(ctx, restartHoldKey(gid), string(raw), 0); err != nil {
		return err
	}
	s.restartWindows().setHold(gid, true)
	return nil
}

func (s *Server) clearRestartHold(ctx context.Context, gid int) error {
	if err := s.Store.KV.Del(ctx, restartHoldKey(gid)); err != nil {
		return err
	}
	s.restartWindows().setHold(gid, false)
	return nil
}

func (s *Server) loadRestartAllowRevision(ctx context.Context, gid int) (int64, bool, error) {
	raw, ok, err := s.Store.KV.Get(ctx, restartAllowKey(gid))
	if err != nil || !ok || raw == "" {
		return 0, false, err
	}
	rev, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, false, err
	}
	return rev, true, nil
}

func (s *Server) saveRestartAllowRevision(ctx context.Context, gid int, rev int64) error {
	return s.Store.KV.Set(ctx, restartAllowKey(gid), strconv.FormatInt(rev, 10), gateRestartAllowTTL)
}

func (s *Server) clearRestartAllow(ctx context.Context, gid int) error {
	return s.Store.KV.Del(ctx, restartAllowKey(gid))
}
