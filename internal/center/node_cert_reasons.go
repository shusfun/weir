package center

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strings"
	"time"

	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/certificate"
)

var (
	errIPCertRequiresOriginIP = errors.New("IP 证书需要 VPS 源站 IP，不能使用 Cloudflare 代理地址")
	errEdgeDomainMissing      = errors.New("没有设置节点证书域名")
)

// errCertUnavailable 带上每种方式不可用的原因。
type errCertUnavailable []string

func (e errCertUnavailable) Error() string {
	return "这台 VPS 暂时拿不到证书：" + strings.Join(e, "；") + "。可以在 VPS 详情里填写 1Panel API 密钥，或在「系统设置 → 节点证书」填写节点证书域名，或在建节点时手动上传证书。"
}

func panelReady(g *ent.Gate) (bool, string) {
	if g.Panel != nil && g.Panel["kind"] == "baota" {
		return false, fmt.Sprint(g.Panel["error"])
	}
	switch {
	case g.Panel == nil:
		return false, "没有检测到 1Panel"
	case g.Panel["configured"] != true:
		if g.Panel["detected"] == true {
			return false, "检测到 1Panel，但还没有填写 API 密钥"
		}
		return false, "没有检测到 1Panel"
	case g.Panel["error"] != nil && g.Panel["error"] != "":
		return false, fmt.Sprint("1Panel 连接失败：", g.Panel["error"])
	}
	return true, ""
}

// certBlocker 是这台 VPS 拿不到可信证书的原因（与 ipCertFor、edgeCert 同一套条件，但不申请）；能拿到时为空。
func (s *Server) certBlocker(ctx context.Context, g *ent.Gate) string {
	for _, src := range []certificate.Source{certificate.SourcePanel, certificate.SourceAcme} {
		if s.gateCert(ctx, g.ID, src) != nil {
			return ""
		}
	}
	if v, err := s.nodeCertSettings(ctx); err != nil {
		return nodeCertSettingsReason(ctx, err)
	} else if v.EdgeDomain != "" {
		return ""
	}
	if c, _ := s.cfCertForGate(ctx, g.ID); c != nil {
		return ""
	}
	if ip := net.ParseIP(g.PublicHost); ip == nil || cloudflareIP(ip) {
		return "公网地址不是 IP，也没有设置节点证书域名"
	}
	ok, reason := panelReady(g)
	if ok || s.port80Free(ctx, g) || g.Panel["kind"] == "baota" && g.Panel["http01_webroot"] == true {
		return ""
	}
	return reason + "；80 端口被其他程序占用（或 VPS 还没有上报端口），也没有设置节点证书域名"
}

func panelActionReason(ctx context.Context, op string, gateID int, err error) string {
	slog.WarnContext(ctx, "panel action failed", "op", op, "gate_id", gateID, "err", sanitizeReasonError(err))
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "1Panel 操作超时，请确认 VPS 在线且本机面板服务正常运行"
	case errors.Is(err, context.Canceled):
		return "1Panel 操作已取消"
	}
	switch op {
	case "discover":
		return "本机证书授权检测失败，请检查 VPS 在线状态与面板服务"
	case "configure":
		return "1Panel 连接测试失败，请检查端口、HTTPS 设置与 API 密钥"
	case "remove":
		return "移除 1Panel 配置失败，请确认 VPS 在线后重试"
	case "cert":
		return "1Panel 申请失败，请检查面板服务状态与证书设置"
	default:
		return "1Panel 操作失败，请检查面板服务状态"
	}
}

func ipCertIssueReason(ctx context.Context, gateID int, err error) string {
	slog.WarnContext(ctx, "ip cert issuance failed", "gate_id", gateID, "err", sanitizeReasonError(err))
	var decodeErr settingsDecodeError
	switch {
	case errors.Is(err, errIPCertRequiresOriginIP):
		return errIPCertRequiresOriginIP.Error()
	case errors.As(err, &decodeErr):
		return "节点证书设置已损坏，无法读取"
	case errors.Is(err, context.DeadlineExceeded):
		return "IP 证书申请超时，请稍后重试"
	case errors.Is(err, context.Canceled):
		return "IP 证书申请已取消"
	default:
		return "IP 证书申请失败，请检查 VPS 的 80 端口可达性及证书设置"
	}
}

func edgeCertReason(ctx context.Context, err error) string {
	slog.WarnContext(ctx, "edge cert unavailable", "err", sanitizeReasonError(err))
	var decodeErr settingsDecodeError
	switch {
	case errors.Is(err, errEdgeDomainMissing):
		return errEdgeDomainMissing.Error()
	case errors.As(err, &decodeErr):
		return "节点证书设置已损坏，无法读取"
	case errors.Is(err, context.DeadlineExceeded):
		return "节点证书域名签发超时，请检查域名解析与 80 端口反代"
	case errors.Is(err, context.Canceled):
		return "节点证书域名签发已取消"
	default:
		return "节点证书域名签发失败，请检查域名解析、80 端口反代与证书设置"
	}
}

// certUsable：证书能否写进订阅。自签有效期 10 年；其他证书没有到期时间（申请中）或已过期都不可用。
func certUsable(c *ent.Certificate, now time.Time) (bool, string) {
	switch {
	case c.Status == certificate.StatusPending:
		return false, "证书正在申请"
	case c.NotAfter == nil:
		return false, "证书状态未知"
	case now.After(*c.NotAfter):
		return false, "证书已过期"
	}
	return true, ""
}

// certHealth 是页面显示的证书状态：ready / renewing / pending / failed / expired / unknown。
func certHealth(c *ent.Certificate, now time.Time) string {
	switch {
	case c.Status == certificate.StatusPending:
		return "pending"
	case c.NotAfter == nil:
		return "unknown"
	case now.After(*c.NotAfter):
		return "expired"
	case c.Status == certificate.StatusFailed:
		return "failed"
	case renewDue(c, now):
		return "renewing"
	}
	return "ready"
}

func trimErr(err error) string {
	m := err.Error()
	if len(m) > 300 {
		m = m[:300] + "…"
	}
	return m
}
