package center

import (
	"errors"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
)

func (s *Server) ensureKernelDriverOrRespond(c *gin.Context, kernel, version string) bool {
	if !validKernel(kernel) {
		return true
	}
	if _, _, err := s.selectDriver(c.Request.Context(), kernel, version); err != nil {
		var readErr driverReadError
		if errors.As(err, &readErr) {
			failInternal(c, 503, "drivers_unavailable", err)
		} else {
			c.AbortWithStatusJSON(409, gin.H{"error": gin.H{"code": "driver_missing", "message": err.Error()}})
		}
		return false
	}
	return true
}

func (s *Server) listPresetsHandler(c *gin.Context) {
	ctx := c.Request.Context()
	if id, err := strconv.Atoi(c.Query("gate_id")); err == nil && id > 0 {
		g, err := s.Store.Ent.Gate.Get(ctx, id)
		if err != nil {
			failure(c, 404, "gate_not_found")
			return
		}
		evalGate := g
		if evalGate.PublicHost == "" {
			if candidate := strings.TrimSpace(c.Query("public_host")); candidate != "" {
				copyGate := *g
				copyGate.PublicHost = candidate
				evalGate = &copyGate
			}
		}
		items, err := s.presetsForGate(ctx, evalGate)
		if err != nil {
			failInternal(c, 503, "drivers_unavailable", err)
			return
		}
		c.JSON(200, gin.H{"items": items})
		return
	}
	items, err := s.presets(ctx)
	if err != nil {
		failInternal(c, 503, "drivers_unavailable", err)
		return
	}
	c.JSON(200, gin.H{"items": items})
}
