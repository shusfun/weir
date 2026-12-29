package center

import "time"

// gateOnlineTTL 是判定 VPS 在线的心跳窗口：最近一次心跳落在窗口内才算在线，各处判定统一引用这一个值。
const gateOnlineTTL = 90 * time.Second
