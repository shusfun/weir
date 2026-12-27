package contracts

import (
	"testing"
	"time"
)

func TestCertExpiryThresholds(t *testing.T) {
	now := time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC)

	// 6.6-day short-lived IP certificate (Let's Encrypt IP cert): warn window is 48h.
	shortLife := 6*24*time.Hour + 14*time.Hour
	shortNB6d := now.Add(-(shortLife - 6*24*time.Hour))
	shortNA6d := now.Add(6 * 24 * time.Hour)
	if !CertIsShortLived(shortNB6d, shortNA6d) {
		t.Fatal("6.6-day cert should be short-lived")
	}
	if got := CertExpiryWarnWindow(shortNB6d, shortNA6d); got != 48*time.Hour {
		t.Fatalf("6.6-day warn window = %v, want 48h", got)
	}
	if CertExpiringSoon(shortNB6d, shortNA6d, now) {
		t.Fatal("6.6-day cert with 6 days remaining must not warn as expiring")
	}

	// Same 6.6-day cert with 48h and 47h left should warn; expired should not.
	shortNB48h := now.Add(-(shortLife - 48*time.Hour))
	shortNA48h := now.Add(48 * time.Hour)
	if !CertExpiringSoon(shortNB48h, shortNA48h, now) {
		t.Fatal("6.6-day cert with 48h remaining must warn as expiring")
	}
	shortNB47h := now.Add(-(shortLife - 47*time.Hour))
	shortNA47h := now.Add(47 * time.Hour)
	if !CertExpiringSoon(shortNB47h, shortNA47h, now) {
		t.Fatal("6.6-day cert with 47h remaining must warn as expiring")
	}
	if CertExpiringSoon(now.Add(-shortLife), now, now) {
		t.Fatal("expired cert must not report expiring soon")
	}

	// Even shorter 3-day cert: warn window clamps to life/3 = 24h.
	tinyNB := now.Add(-36 * time.Hour)
	tinyNA := now.Add(36 * time.Hour)
	if got := CertExpiryWarnWindow(tinyNB, tinyNA); got != 24*time.Hour {
		t.Fatalf("3-day warn window = %v, want 24h", got)
	}
	if CertExpiringSoon(tinyNB, tinyNA, now) {
		t.Fatal("3-day cert with 36h remaining must not warn")
	}
	if !CertExpiringSoon(now.Add(-48*time.Hour), now.Add(24*time.Hour), now) {
		t.Fatal("3-day cert with 24h remaining must warn")
	}

	// 14-day boundary is short-lived; >14d uses default 7-day window.
	nb14 := now.Add(-10 * 24 * time.Hour)
	na14 := now.Add(4 * 24 * time.Hour)
	if !CertIsShortLived(nb14, na14) {
		t.Fatal("14-day cert should be short-lived")
	}
	if got := CertExpiryWarnWindow(nb14, na14); got != 48*time.Hour {
		t.Fatalf("14-day warn window = %v, want 48h", got)
	}

	// 90-day cert keeps 7-day window.
	longNB := now.Add(-84 * 24 * time.Hour)
	longNA := now.Add(6 * 24 * time.Hour)
	if CertIsShortLived(longNB, longNA) {
		t.Fatal("90-day cert must not be short-lived")
	}
	if got := CertExpiryWarnWindow(longNB, longNA); got != 7*24*time.Hour {
		t.Fatalf("90-day warn window = %v, want 168h", got)
	}
	if !CertExpiringSoon(longNB, longNA, now) {
		t.Fatal("90-day cert with 6 days left must warn as expiring")
	}
	if CertExpiringSoon(now.Add(-82*24*time.Hour), now.Add(8*24*time.Hour), now) {
		t.Fatal("90-day cert with 8 days left must not warn as expiring")
	}

	// Zero or invalid notBefore falls back to 7-day window.
	if CertIsShortLived(time.Time{}, now.Add(3*24*time.Hour)) {
		t.Fatal("zero notBefore must not be classified short-lived")
	}
	if got := CertExpiryWarnWindow(time.Time{}, now.Add(3*24*time.Hour)); got != 7*24*time.Hour {
		t.Fatalf("zero notBefore warn window = %v, want 168h", got)
	}
	if !CertExpiringSoon(time.Time{}, now.Add(3*24*time.Hour), now) {
		t.Fatal("zero notBefore cert with 3 days left must warn")
	}
	if CertExpiringSoon(time.Time{}, now.Add(8*24*time.Hour), now) {
		t.Fatal("zero notBefore cert with 8 days left must not warn")
	}
	if got := CertExpiryWarnWindow(now.Add(time.Hour), now); got != 7*24*time.Hour {
		t.Fatalf("inverted validity warn window = %v, want 168h", got)
	}
}
