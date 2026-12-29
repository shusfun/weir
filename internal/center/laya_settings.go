package center

import (
	"context"
	"time"

	"github.com/shusfun/weir/internal/diagnostic"
)

func (s *Server) layaWarmupDuration(ctx context.Context) (time.Duration, error) {
	lcfg, _, err := s.readLayaSettings(ctx)
	if err != nil {
		return 0, err
	}
	return time.Duration(layaWarmupSeconds(lcfg)) * time.Second, nil
}

func (s *Server) fillAIProfileRuntimeEvidence(ctx context.Context, revision string, observations map[string]any, ext map[string]string) (map[string]any, error) {
	l, _, err := s.readLayaSettings(ctx)
	if err != nil {
		return nil, err
	}
	d := s.dshSettings(ctx)
	ext["configured_model"] = diagnostic.Text(l.Model)
	ext["configured_dsh_version"] = diagnostic.Text(d.Version)
	return map[string]any{"revision": revision, "observations": observations, "laya": map[string]any{"enabled": l.Enabled, "mode": l.Mode, "gate_id": l.GateID, "observed_model_version": "unknown"}, "dsh": map[string]any{"enabled": d.Enabled, "auto_analyze": d.AutoAnalyze, "observed_version": "unknown"}}, nil
}
