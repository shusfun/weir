package center

import (
	"errors"

	"github.com/gin-gonic/gin"
)

// respondNodeCertSettingsError 区分 DB 读取故障（503 settings_unavailable）与设置内容损坏（500 settings_unreadable）。
func respondNodeCertSettingsError(c *gin.Context, err error) {
	var decodeErr settingsDecodeError
	if errors.As(err, &decodeErr) {
		failInternal(c, 500, "settings_unreadable", err)
		return
	}
	failInternal(c, 503, "settings_unavailable", err)
}
