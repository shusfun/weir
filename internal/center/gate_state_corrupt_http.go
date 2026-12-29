package center

import (
	"context"
	"log/slog"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/store/ent"
)

// fillGateListeningPorts attaches owner-annotated listening ports or marks them unavailable on read failure.
func (s *Server) fillGateListeningPorts(ctx context.Context, view gin.H, g *ent.Gate) {
	owners, oErr := s.gatePortOwnersDB(ctx, s.Store.Ent, g)
	if oErr != nil {
		slog.Warn("gate port owners read failed", "gate", g.ID, "err", redact(oErr.Error()))
		view["listening_ports_unavailable"] = true
		return
	}
	view["listening_ports"] = projectListeningPorts(g, owners)
}

// gateAdminDetailView builds the enriched single-gate admin view shared by detail, update, and ack handlers.
func (s *Server) gateAdminDetailView(ctx context.Context, g *ent.Gate) gin.H {
	view := s.gateView(g)
	view["restart_window"] = s.restartWindowViews(ctx, []*ent.Gate{g})[g.ID]
	s.fillGateListeningPorts(ctx, view, g)
	gateAssetAdminFields(view, g)
	s.fillGateCertExpiryBatch(ctx, []*ent.Gate{g}, []gin.H{view})
	return view
}

// ackGateStateCorrupt clears the non-blocking corrupt-state warning after an
// administrator inspects the Gate.
func (s *Server) ackGateStateCorrupt(c *gin.Context) {
	g, ok := s.gateParam(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	g, err := s.Store.Ent.Gate.UpdateOneID(g.ID).
		SetStateCorruptReason("").
		ClearStateCorruptAt().
		Save(ctx)
	if err != nil {
		failInternal(c, 500, "save_failed", err)
		return
	}
	s.notifyConsole("gate", itoa(g.ID))
	s.notifyConsole("notices", "")
	s.audit(c, "gate.state_corrupt.ack", strconv.Itoa(g.ID), "ok")
	c.JSON(200, s.gateAdminDetailView(ctx, g))
}
