package center

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/packages/contracts"
)

func (s *Server) recordGateStateCorrupt(ctx context.Context, g *ent.Gate, st contracts.GateState) error {
	msg := strings.TrimSpace(redact(st.Error))
	if msg == "" {
		msg = contracts.GateStateCorruptDefaultReason
	} else if !strings.HasPrefix(msg, contracts.GateStateCorruptPrefix) {
		msg = contracts.GateStateCorruptPrefix + msg
	}
	msg = truncateUTF8(msg, 8192)
	if g.StateCorruptReason == msg && g.StateCorruptAt != nil {
		return nil
	}
	now := time.Now().UTC()
	if err := s.Store.Ent.Gate.UpdateOneID(g.ID).
		SetStateCorruptReason(msg).
		SetStateCorruptAt(now).
		Exec(ctx); err != nil {
		return err
	}
	slog.Error("gate reported corrupt local state", "gate", g.ID, "err", redact(msg))
	_, observeErr := s.enqueueObservation(ctx, observationInput{Point: "gate.kernel", Resource: "gate:" + itoa(g.ID), Text: msg, Origin: "center.agentState"})
	s.tasks.note("observation-producer", observeErr)
	s.notifyConsole("gate", itoa(g.ID))
	s.notifyConsole("notices", "")
	return nil
}

// recordCompileFailure 将 compileGateConfig 失败原因经脱敏写入 LastError，相同原因不重复写库。
func (s *Server) recordCompileFailure(ctx context.Context, g *ent.Gate, err error) {
	if g == nil || err == nil {
		return
	}
	msg := truncateUTF8("配置编译失败："+redact(err.Error()), 8192)
	if g.LastError == msg {
		return
	}
	if saveErr := s.Store.Ent.Gate.UpdateOneID(g.ID).SetLastError(msg).Exec(ctx); saveErr != nil {
		slog.Error("record gate compile failure", "gate", g.ID, "err", redact(saveErr.Error()))
	}
}
