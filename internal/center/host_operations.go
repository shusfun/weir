package center

import (
	"github.com/gin-gonic/gin"
	"github.com/shusfun/weir/internal/selfupdate"
	"time"
)

// normalizeHostOperation 把重启前中断或已超时的宿主操作统一归一为 failed，避免状态端点继续返回卡死的进行中状态。
func normalizeHostOperation(st selfupdate.Status, now time.Time) selfupdate.Status {
	if !st.Stale(now) {
		return st
	}
	rebooted := st.RebootInterrupted()
	reason := st.StaleReason()
	st.State = "failed"
	st.Error = reason
	st.Progress = nil
	if st.Finished == nil {
		at := now
		if !rebooted && !st.Started.IsZero() {
			at = st.Started.Add(selfupdate.OperationTimeout)
		}
		st.Finished = &at
	}
	return st
}

func (s *Server) getHostOperation(c *gin.Context) {
	st, ok := selfupdate.ReadOperation(c.Param("operation"))
	if !ok {
		failure(c, 404, "host_operation_not_found")
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(200, normalizeHostOperation(st, time.Now()))
}
