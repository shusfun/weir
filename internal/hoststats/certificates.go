package hoststats

import (
	"crypto/x509"
	"encoding/pem"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/shusfun/weir/packages/contracts"
)

// ObserveCertificates samples only certificates referenced by applied inbounds.
// A missing or invalid referenced file makes the summary unknown, never healthy.
func ObserveCertificates(dir string, ids []int64, now time.Time) *contracts.HealthCheck {
	out := &contracts.HealthCheck{}
	seen := map[int64]bool{}
	var chosenID int64
	var chosenNotBefore, chosenNotAfter time.Time
	chosenRank := 3
	certUrgency := func(notBefore, notAfter time.Time) int {
		if !notAfter.After(now) {
			return 0
		}
		if contracts.CertExpiringSoon(notBefore, notAfter, now) {
			return 1
		}
		return 2
	}
	for _, id := range ids {
		if id <= 0 || seen[id] {
			continue
		}
		seen[id] = true
		raw, err := os.ReadFile(filepath.Join(dir, strconv.FormatInt(id, 10)+".crt"))
		if err != nil {
			return out
		}
		block, _ := pem.Decode(raw)
		if block == nil {
			return out
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return out
		}
		rank := certUrgency(cert.NotBefore, cert.NotAfter)
		if chosenID == 0 || rank < chosenRank || (rank == chosenRank && cert.NotAfter.Before(chosenNotAfter)) {
			chosenID, chosenNotBefore, chosenNotAfter, chosenRank = id, cert.NotBefore, cert.NotAfter, rank
		}
	}
	if chosenID == 0 {
		return out
	}
	days := int(math.Floor(chosenNotAfter.Sub(now).Hours() / 24))
	expiring := contracts.CertExpiringSoon(chosenNotBefore, chosenNotAfter, now)
	out.CertDays = &days
	out.CertID = &chosenID
	if !chosenNotBefore.IsZero() {
		nb := chosenNotBefore
		out.CertNotBefore = &nb
	}
	out.CertExpiresAt = &chosenNotAfter
	out.CertExpiring = &expiring
	out.CertObservedAt = &now
	return out
}
