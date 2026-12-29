package center

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strings"
	"unicode"

	"github.com/gin-gonic/gin"
	"github.com/shusfun/weir/internal/store/ent"
	"github.com/shusfun/weir/internal/store/ent/setting"
	"github.com/shusfun/weir/internal/subout"
)

const (
	subProtectedHostsKey = "sub_protected_hosts"
	maxSubProtectedHosts = 512
)

var errProtectedHostsUnavailable = errors.New("protected hosts unavailable")

type subProtectedHostsDoc struct {
	Hosts []string `json:"hosts"`
}

func protectedHostsErr(err error) error {
	return fmt.Errorf("%w: %w", errProtectedHostsUnavailable, err)
}

func isASCIILowerAlnum(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9')
}

func isASCIIDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func normalizeProtectedHostInput(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", errors.New("主机不能为空")
	}
	if strings.Contains(s, "://") {
		return "", fmt.Errorf("主机 %q 不能包含协议", s)
	}
	if strings.ContainsAny(s, "/\\?#@") {
		return "", fmt.Errorf("主机 %q 不能包含路径、参数或用户信息", s)
	}
	if strings.ContainsRune(s, '*') {
		return "", fmt.Errorf("主机 %q 不能包含通配符", s)
	}
	for _, r := range s {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return "", fmt.Errorf("主机 %q 包含非法空白或控制字符", s)
		}
	}
	if addr, err := netip.ParseAddr(s); err == nil {
		if addr.Zone() != "" {
			return "", fmt.Errorf("IP 地址 %q 不能包含区域标识", s)
		}
		return addr.Unmap().String(), nil
	}
	if strings.ContainsRune(s, ':') {
		if _, _, err := net.SplitHostPort(s); err == nil {
			return "", fmt.Errorf("主机 %q 不能包含端口", s)
		}
		return "", fmt.Errorf("主机 %q 不是合法的主机名或 IP", s)
	}
	if strings.ContainsAny(s, "[]") {
		return "", fmt.Errorf("主机 %q 不是合法的主机名或 IP", s)
	}
	if strings.Contains(s, "..") || strings.HasPrefix(s, ".") {
		return "", fmt.Errorf("主机 %q 不是合法的主机名", s)
	}
	h := normalizedHost(s)
	if h == "" || len(h) > 253 {
		return "", fmt.Errorf("主机 %q 不是合法的主机名", s)
	}
	labels := strings.Split(h, ".")
	for _, label := range labels {
		if len(label) == 0 || len(label) > 63 {
			return "", fmt.Errorf("主机 %q 不是合法的主机名", s)
		}
		if !isASCIILowerAlnum(label[0]) || !isASCIILowerAlnum(label[len(label)-1]) {
			return "", fmt.Errorf("主机 %q 不是合法的主机名", s)
		}
		for i := 0; i < len(label); i++ {
			b := label[i]
			if !isASCIILowerAlnum(b) && b != '-' {
				return "", fmt.Errorf("主机 %q 不是合法的主机名", s)
			}
		}
	}
	// 纯数字末级标签无法区分无效 IPv4（如 999.999.999.999），显式拒绝。
	if isASCIIDigits(labels[len(labels)-1]) {
		return "", fmt.Errorf("主机 %q 不是合法的主机名或 IP", s)
	}
	return h, nil
}

func validateSubProtectedHosts(raw []string) ([]string, error) {
	if len(raw) > maxSubProtectedHosts {
		return nil, fmt.Errorf("保护主机数量不能超过 %d 项", maxSubProtectedHosts)
	}
	seen := make(map[string]bool, len(raw))
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		h, err := normalizeProtectedHostInput(item)
		if err != nil {
			return nil, err
		}
		if !seen[h] {
			seen[h] = true
			out = append(out, h)
		}
	}
	return out, nil
}

func originHost(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return ""
	}
	h := u.Hostname()
	if h == "" {
		return ""
	}
	if addr, err := netip.ParseAddr(h); err == nil && addr.Zone() == "" {
		return addr.Unmap().String()
	}
	return normalizedHost(h)
}

func (s *Server) readSubProtectedHosts(ctx context.Context) ([]string, error) {
	row, err := s.Store.Ent.Setting.Query().Where(setting.KeyEQ(subProtectedHostsKey)).Only(ctx)
	if ent.IsNotFound(err) {
		return []string{}, nil
	}
	if err != nil {
		return nil, err
	}
	var doc subProtectedHostsDoc
	if err = decodeStrict(row.Value, &doc); err != nil {
		return nil, err
	}
	return validateSubProtectedHosts(doc.Hosts)
}

// protectedHosts 返回本次请求应保护的主机：centerOrigin 的 host（Source=center_origin）、请求推导的 siteOrigin host（若与前者不同，Source 也记 center_origin）与管理员清单（Source=admin_list），去重，顺序稳定。
func (s *Server) protectedHosts(ctx context.Context, siteOrigin string) ([]subout.ProtectedHost, error) {
	centerOrig, err := s.centerOriginChecked(ctx)
	if err != nil {
		return nil, err
	}
	adminHosts, err := s.readSubProtectedHosts(ctx)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool, len(adminHosts)+2)
	out := make([]subout.ProtectedHost, 0, len(adminHosts)+2)
	add := func(host, source string) {
		if host == "" || seen[host] {
			return
		}
		seen[host] = true
		out = append(out, subout.ProtectedHost{Host: host, Source: source})
	}
	add(originHost(centerOrig), "center_origin")
	add(originHost(siteOrigin), "center_origin")
	for _, h := range adminHosts {
		add(h, "admin_list")
	}
	return out, nil
}

func (s *Server) getSubProtectedHosts(c *gin.Context) {
	hosts, err := s.readSubProtectedHosts(c.Request.Context())
	if err != nil {
		failInternal(c, 503, "settings_unavailable", err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(200, subProtectedHostsDoc{Hosts: hosts})
}

func (s *Server) putSubProtectedHosts(c *gin.Context) {
	var req subProtectedHostsDoc
	if !bindWorker(c, &req, 64<<10) {
		return
	}
	hosts, err := validateSubProtectedHosts(req.Hosts)
	if err != nil {
		failDetail(c, 422, "invalid_protected_host", err.Error(), nil)
		return
	}
	doc := subProtectedHostsDoc{Hosts: hosts}
	err = s.Store.Lock.Do(c.Request.Context(), subProtectedHostsKey, func(ctx context.Context) error {
		old, err := s.readSubProtectedHosts(ctx)
		if err != nil {
			return err
		}
		tx, err := s.Store.Ent.Tx(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		docData, encErr := toMap(doc)
		if encErr != nil {
			return encErr
		}
		if err = tx.Setting.Create().SetKey(subProtectedHostsKey).SetValue(docData).OnConflictColumns(setting.FieldKey).UpdateNewValues().Exec(ctx); err != nil {
			return err
		}
		if err = tx.Audit.Create().SetActor(c.GetInt("user_id")).SetAction("subscriptions.protected_hosts").SetTarget(subProtectedHostsKey).SetResult("ok").SetDetail(map[string]any{"trace_id": c.GetString("trace_id"), "before": old, "after": hosts}).Exec(ctx); err != nil {
			return err
		}
		return tx.Commit()
	})
	if err != nil {
		failInternal(c, 503, "save_failed", err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(200, doc)
}
