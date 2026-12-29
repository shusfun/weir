package center

import (
	"context"
	"errors"
	"fmt"

	"github.com/gin-gonic/gin"

	"github.com/shusfun/weir/internal/subout"
	"github.com/shusfun/weir/packages/contracts"
)

const (
	protectedIgnoredReason = "中心域名已由系统单独保护，该条目已被系统忽略"
	protectedCoveredReason = "中心域名已由系统单独保护，此后缀规则对中心域名不生效"
)

type protectedSiteOriginKey struct{}

func withProtectedSiteOrigin(ctx context.Context, siteOrigin string) context.Context {
	return context.WithValue(ctx, protectedSiteOriginKey{}, siteOrigin)
}

func protectedSiteOriginFromContext(ctx context.Context) string {
	if v, ok := ctx.Value(protectedSiteOriginKey{}).(string); ok {
		return v
	}
	return ""
}

type ruleRef struct {
	Kind, Value, Target string
	Bypass              bool
	Source              string // custom|scenario|advisor，用于错误文案
}

type protectedDirectError struct {
	status int
	code   string
	detail string
}

func (e *protectedDirectError) Error() string { return e.code + ": " + e.detail }

func protectedDirectReason(ph subout.ProtectedHost, source string) string {
	label := "中心地址"
	if ph.Source == "admin_list" {
		label = "受保护主机"
	}
	switch source {
	case "scenario":
		return fmt.Sprintf("%s 是%s，已由系统单独保护，不能在场景编排中设为直连；如需其它子域名直连，请用具体域名或后缀规则", ph.Host, label)
	case "advisor":
		return fmt.Sprintf("%s 是%s，已由系统单独保护，不能在推荐方案中设为直连；如需其它子域名直连，请用具体域名或后缀规则", ph.Host, label)
	default:
		return fmt.Sprintf("%s 是%s，已由系统单独保护，不能设为直连；如需其它子域名直连，请用具体域名或后缀规则", ph.Host, label)
	}
}

// validateProtectedDirect 拦截精确指向保护主机且为 direct 或开启 bypass 的规则；
// 上级后缀（如 example.net）不拦。读取保护主机失败时 fail-closed 返回 errProtectedHostsUnavailable。
func (s *Server) validateProtectedDirect(ctx context.Context, rules []ruleRef) error {
	hasDirect := false
	for _, r := range rules {
		if r.Target == "direct" || r.Bypass {
			hasDirect = true
			break
		}
	}
	if !hasDirect {
		return nil
	}
	hosts, err := s.protectedHosts(ctx, protectedSiteOriginFromContext(ctx))
	if err != nil {
		return protectedHostsErr(err)
	}
	for _, r := range rules {
		if r.Target != "direct" && !r.Bypass {
			continue
		}
		if ph, ok := subout.MatchesProtectedHost(hosts, r.Kind, r.Value); ok {
			return &protectedDirectError{
				status: 422,
				code:   "protected_host_direct",
				detail: protectedDirectReason(ph, r.Source),
			}
		}
	}
	return nil
}

func respondProtectedDirectError(c *gin.Context, err error) {
	var pe *protectedDirectError
	if errors.As(err, &pe) {
		failDetail(c, pe.status, pe.code, pe.detail, nil)
		return
	}
	failInternal(c, 503, "settings_unavailable", err)
}

// attachCustomEntryProtection 在自定义清单视图的每条条目上挂载保护提示：
// 精确命中的历史 direct/bypass 条目标记为 ignored；后缀覆盖的 direct 条目标记为 covered。
// 仅在命中用户自身条目时输出对应 host，不向普通用户暴露整份管理员保护清单。
func attachCustomEntryProtection(custom gin.H, entries []contracts.CustomEntry, hosts []subout.ProtectedHost) {
	if custom == nil || len(hosts) == 0 {
		return
	}
	entryViews, ok := custom["entries"].([]gin.H)
	if !ok {
		return
	}
	// 后缀覆盖提示只针对中心自身地址：管理员清单里的其它主机不能经普通用户的宽后缀条目暴露出来。
	var centerHosts []subout.ProtectedHost
	for _, h := range hosts {
		if h.Source == "center_origin" {
			centerHosts = append(centerHosts, h)
		}
	}
	for i := 0; i < len(entryViews) && i < len(entries); i++ {
		e := entries[i]
		if !e.Enabled || (e.Target != "direct" && !e.Bypass) {
			continue
		}
		if ph, matched := subout.MatchesProtectedHost(hosts, e.Kind, e.Value); matched {
			entryViews[i]["protection"] = gin.H{
				"state":  "ignored",
				"host":   ph.Host,
				"reason": protectedIgnoredReason,
			}
			continue
		}
		if e.Target == "direct" {
			if ph, covered := subout.CoveredByProtectedSuffix(centerHosts, e.Kind, e.Value); covered {
				entryViews[i]["protection"] = gin.H{
					"state":  "covered",
					"host":   ph.Host,
					"reason": protectedCoveredReason,
				}
			}
		}
	}
}
