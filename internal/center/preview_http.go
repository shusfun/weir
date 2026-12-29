package center

import (
	"errors"

	"github.com/gin-gonic/gin"
)

func failPreviewImpact(c *gin.Context, err error) {
	if errors.Is(err, errPreviewOriginUnavailable) {
		failInternal(c, 503, "origin_unavailable", err)
		return
	}
	failInternal(c, 500, "preview_failed", err)
}
