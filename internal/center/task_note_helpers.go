package center

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/shusfun/weir/internal/store/ent"
)

// 以下具名 helper 统一记录失败与成功恢复（硬编码字面量键以兼容 task_labels_guard_test.go 与 task_recovery_guard_test.go），
// 避免在大型业务文件中反复展开 if/else note 模板。

func (s *Server) noteObjectHealthExit(exitID int, err error) {
	if err != nil {
		s.tasks.note("object-health-exit", fmt.Errorf("exit %d: %w", exitID, err))
		return
	}
	s.tasks.note("object-health-exit", nil)
}

func (s *Server) noteExitNotify(gateID int, err error) {
	if err != nil {
		s.tasks.note("exit-notify", fmt.Errorf("gate %d: %w", gateID, err))
		return
	}
	s.tasks.note("exit-notify", nil)
}

func (s *Server) noteExitProbeSave(exitID int, err error) {
	if err != nil {
		s.tasks.note("exit-probe-save", fmt.Errorf("exit %d: %w", exitID, err))
		return
	}
	s.tasks.note("exit-probe-save", nil)
}

func (s *Server) noteObjectHealthProbe(exitID int, err error) {
	if err != nil {
		s.tasks.note("object-health-probe", fmt.Errorf("exit %d: %w", exitID, err))
		return
	}
	s.tasks.note("object-health-probe", nil)
}

func (s *Server) noteAssetPrepare(lockKey string, ran bool, err error) {
	if err != nil {
		s.tasks.note("asset-prepare", fmt.Errorf("%s: %w", lockKey, err))
		return
	}
	if ran {
		s.tasks.note("asset-prepare", nil)
	}
}

func (s *Server) noteRevokeCredSync(gateID int, err error) {
	if err != nil {
		s.tasks.note("revoke-cred-sync", fmt.Errorf("gate %d: %w", gateID, err))
		return
	}
	s.tasks.note("revoke-cred-sync", nil)
}

func (s *Server) noteRouteCredSync(ctx context.Context, gateID int) {
	if _, err := s.RequestCredSync(ctx); err != nil {
		s.tasks.note("route-cred-sync", fmt.Errorf("gate %d: %w", gateID, err))
		return
	}
	s.tasks.note("route-cred-sync", nil)
}

func (s *Server) noteProxyGroupPrune(err error) {
	if err != nil {
		s.tasks.note("proxy-group-prune", err)
		return
	}
	s.tasks.note("proxy-group-prune", nil)
}

func (s *Server) noteUoTDrainCredSync(err error) {
	if err != nil {
		s.tasks.note("uot-drain-cred-sync", err)
		return
	}
	s.tasks.note("uot-drain-cred-sync", nil)
}

func (s *Server) livePresetReader(ctx context.Context) (nodeViewReader, error) {
	reader := s.liveNodeViewReader(ctx)
	presets, err := s.presetMap(ctx, nil)
	if err != nil {
		return nodeViewReader{}, err
	}
	reader.presets = presets
	return reader, nil
}

func (s *Server) liveReaderForRole(ctx context.Context, isAdmin bool) (nodeViewReader, error) {
	if isAdmin {
		return s.liveNodeViewReader(ctx), nil
	}
	return s.livePresetReader(ctx)
}

func (s *Server) memberDisplayNodeName(ctx context.Context, db *ent.Client, n *ent.Node, g *ent.Gate, isAdmin bool) (string, error) {
	if isAdmin {
		return n.Name, nil
	}
	reader, err := s.livePresetReader(ctx)
	if err != nil {
		return "", err
	}
	entryExit, _ := db.Exit.Get(ctx, n.ExitID)
	return reader.memberNodeName(n, g, entryExit), nil
}

func (s *Server) livePresetReaderBestEffort(ctx context.Context, purpose string) nodeViewReader {
	reader := s.liveNodeViewReader(ctx)
	presets, err := s.presetMap(ctx, nil)
	if err != nil {
		slog.WarnContext(ctx, "read presets failed", "purpose", purpose, "err", sanitizeReasonError(err))
		reader.presets = map[string]Preset{}
		return reader
	}
	reader.presets = presets
	return reader
}

func (s *Server) populateSnapPresets(ctx context.Context, snap *nodeViewSnapshot) error {
	presets, err := s.presetMap(ctx, nil)
	if err != nil {
		return err
	}
	snap.presets = presets
	return nil
}
