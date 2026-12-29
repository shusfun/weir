package subout

import (
	"slices"
	"strings"

	"github.com/shusfun/weir/packages/contracts"
)

const (
	GroupProxy        = "PROXY"
	GroupAuto         = "自动选择"
	GroupAirportAuto  = "机场 · 自动"
	GroupCenterDirect = "中心直达"
	GroupDirect       = "DIRECT"
	GroupReject       = "REJECT"
)

var reservedPolicyNames = []string{GroupProxy, GroupAuto, GroupAirportAuto, GroupCenterDirect, GroupDirect, GroupReject}
var reservedGroupNames = []string{GroupProxy, GroupAuto, GroupAirportAuto, GroupCenterDirect, GroupDirect, GroupReject, "direct", "block", "proxy", "reject"}

// ReservedGroupNames 返回全部保留组名（含大小写策略关键词）。
func ReservedGroupNames() []string {
	return slices.Clone(reservedGroupNames)
}

// IsReservedGroupName 判断名称是否与内置保留组名冲突（忽略大小写）。
func IsReservedGroupName(name string) bool {
	for _, r := range reservedGroupNames {
		if strings.EqualFold(r, name) {
			return true
		}
	}
	return false
}

// ReservedGroupSet 返回已填入保留组名与自定义分组规范名的集合。
func ReservedGroupSet(groups []contracts.ProxyGroup) map[string]bool {
	used := make(map[string]bool, len(reservedGroupNames)+len(groups))
	for _, name := range reservedGroupNames {
		used[name] = true
	}
	for _, g := range groups {
		used[CleanLabel(g.Name)] = true
	}
	return used
}

// UniqueName 在 used 集合内分配唯一名称；重名时按 "名称 (2)" 递增并写回 used。
func UniqueName(name string, used map[string]bool) string {
	return uniqueNodeName(name, used)
}
