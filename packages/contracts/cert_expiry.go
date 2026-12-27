package contracts

import "time"

const (
	shortLivedCertMaxLife    = 14 * 24 * time.Hour
	shortLivedCertWarnWindow = 48 * time.Hour
	defaultCertWarnWindow    = 7 * 24 * time.Hour
)

// CertIsShortLived 判断证书是否为总有效期不超过 14 天的短期证书（例如 Let's Encrypt 约 6.6 天 IP 证书）。
func CertIsShortLived(notBefore, notAfter time.Time) bool {
	return !notBefore.IsZero() && notAfter.After(notBefore) && notAfter.Sub(notBefore) <= shortLivedCertMaxLife
}

// CertExpiryWarnWindow 返回证书临期告警窗口：短期证书为 min(48h, life/3)，其余及无法确定总有效期时回退 7 天。
func CertExpiryWarnWindow(notBefore, notAfter time.Time) time.Duration {
	if !CertIsShortLived(notBefore, notAfter) {
		return defaultCertWarnWindow
	}
	return min(shortLivedCertWarnWindow, notAfter.Sub(notBefore)/3)
}

// CertExpiringSoon 判断未过期证书是否进入临期告警窗口。
func CertExpiringSoon(notBefore, notAfter, now time.Time) bool {
	return notAfter.After(now) && notAfter.Sub(now) <= CertExpiryWarnWindow(notBefore, notAfter)
}
