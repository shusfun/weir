package center

import (
	"errors"

	"github.com/gin-gonic/gin"
)

func (s *Server) resolveObjectOrRespond(c *gin.Context, typ, key string) (objectRef, bool, error) {
	ref, ok, err := s.resolveObject(c.Request.Context(), typ, key)
	if err != nil {
		var drvErr driverReadError
		if errors.As(err, &drvErr) {
			failInternal(c, 503, "drivers_unavailable", err)
		} else {
			failInternal(c, 503, "query_failed", err)
		}
		return objectRef{}, false, err
	}
	if !ok {
		failure(c, 404, "object_not_found")
		return objectRef{}, false, nil
	}
	return ref, true, nil
}
