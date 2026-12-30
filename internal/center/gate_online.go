package center

import (
	"time"

	"github.com/shusfun/weir/internal/store/ent"
)

// gateOnlineTTL 是判定 VPS 在线的心跳窗口：最近一次心跳落在窗口内才算在线，各处判定统一引用这一个值。
const gateOnlineTTL = 90 * time.Second

// gateOfflineAt 判定心跳时间是否已超出在线窗口（elapsed >= gateOnlineTTL 视为离线）。
func gateOfflineAt(g *ent.Gate, now time.Time) bool {
	return g == nil || g.LastSeenAt == nil || now.Sub(*g.LastSeenAt) >= gateOnlineTTL
}
