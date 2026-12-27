package hoststats

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestOnlyAppliedCertificatesDetermineHealth(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().UTC()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	for _, sample := range []struct {
		name string
		days int
	}{{"1.crt", 30}, {"2.crt", -1}, {"99.crt", -90}} {
		template := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: now.Add(-365 * 24 * time.Hour), NotAfter: now.Add(time.Duration(sample.days) * 24 * time.Hour)}
		raw, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(dir, sample.name), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: raw}), 0600); err != nil {
			t.Fatal(err)
		}
	}
	healthy := ObserveCertificates(dir, []int64{1}, now)
	if healthy.CertDays == nil || *healthy.CertDays < 29 || *healthy.CertID != 1 {
		t.Fatal(healthy)
	}
	expired := ObserveCertificates(dir, []int64{1, 2, 1}, now)
	if expired.CertDays == nil || *expired.CertDays >= 0 || *expired.CertID != 2 {
		t.Fatal(expired)
	}
	if missing := ObserveCertificates(dir, []int64{1, 3}, now); missing.CertDays != nil {
		t.Fatal("missing certificate shown healthy")
	}
	if empty := ObserveCertificates(dir, nil, now); empty.CertDays != nil {
		t.Fatal("unbound file included")
	}
}

func TestObserveCertificatesShortLivedAndUrgency(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().UTC().Truncate(time.Second)
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	writeCert := func(id string, notBefore, notAfter time.Time) {
		t.Helper()
		template := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: notBefore, NotAfter: notAfter}
		raw, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(dir, id+".crt"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: raw}), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	shortLife := 6*24*time.Hour + 14*time.Hour
	nb6d := now.Add(-(shortLife - 6*24*time.Hour))
	na6d := now.Add(6 * 24 * time.Hour)
	writeCert("10", nb6d, na6d) // 6.6d cert, 6d left -> NOT expiring

	nb47h := now.Add(-(shortLife - 47*time.Hour))
	na47h := now.Add(47 * time.Hour)
	writeCert("11", nb47h, na47h) // 6.6d cert, 47h left -> expiring

	nbLong := now.Add(-83*24*time.Hour - 12*time.Hour)
	naLong := now.Add(6*24*time.Hour + 12*time.Hour)
	writeCert("12", nbLong, naLong) // 90d cert, 6.5d left -> expiring (beats healthy 10 with 6d left)

	writeCert("13", now.Add(-10*24*time.Hour), now.Add(-time.Hour)) // expired -> beats expiring 11

	gotHealthy := ObserveCertificates(dir, []int64{10}, now)
	if gotHealthy.CertID == nil || *gotHealthy.CertID != 10 {
		t.Fatalf("expected cert 10, got %+v", gotHealthy)
	}
	if gotHealthy.CertExpiring == nil || *gotHealthy.CertExpiring {
		t.Fatalf("6.6d cert with 6d left must have CertExpiring=false, got %+v", gotHealthy.CertExpiring)
	}
	if gotHealthy.CertNotBefore == nil || !gotHealthy.CertNotBefore.Equal(nb6d) {
		t.Fatalf("CertNotBefore = %v, want %v", gotHealthy.CertNotBefore, nb6d)
	}

	gotExpiring := ObserveCertificates(dir, []int64{10, 11}, now)
	if gotExpiring.CertID == nil || *gotExpiring.CertID != 11 {
		t.Fatalf("expected cert 11, got %+v", gotExpiring)
	}
	if gotExpiring.CertExpiring == nil || !*gotExpiring.CertExpiring {
		t.Fatalf("6.6d cert with 47h left must have CertExpiring=true, got %+v", gotExpiring.CertExpiring)
	}

	// Expiring 90d cert (6.5d left) must beat healthy 6.6d cert (6d left).
	gotUrgent := ObserveCertificates(dir, []int64{10, 12}, now)
	if gotUrgent.CertID == nil || *gotUrgent.CertID != 12 {
		t.Fatalf("expiring cert 12 must outrank healthy cert 10, got %+v", gotUrgent)
	}
	if gotUrgent.CertExpiring == nil || !*gotUrgent.CertExpiring {
		t.Fatalf("expected CertExpiring=true for cert 12, got %+v", gotUrgent.CertExpiring)
	}

	// Expired cert beats expiring cert.
	gotExpired := ObserveCertificates(dir, []int64{11, 13}, now)
	if gotExpired.CertID == nil || *gotExpired.CertID != 13 {
		t.Fatalf("expired cert 13 must outrank expiring cert 11, got %+v", gotExpired)
	}
	if gotExpired.CertExpiring == nil || *gotExpired.CertExpiring {
		t.Fatalf("expired cert must have CertExpiring=false, got %+v", gotExpired.CertExpiring)
	}
}
