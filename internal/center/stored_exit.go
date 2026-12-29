package center

import (
	"encoding/json"
	"fmt"
)

// decodeStoredExit 解码持久化在 KV 或 ExitBinding.Resolved 中的订阅源出口快照，
// 并在 Protocol 为空时视为尚未解析成功。
func decodeStoredExit(raw []byte) (storedExit, bool, error) {
	var v storedExit
	if err := json.Unmarshal(raw, &v); err != nil {
		return storedExit{}, false, fmt.Errorf("解析已保存的订阅源出口失败: %w", err)
	}
	if v.Outbound.Protocol == "" {
		return storedExit{}, false, nil
	}
	return v, true, nil
}
