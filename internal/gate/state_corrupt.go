package gate

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/shusfun/weir/packages/contracts"
)

const maxCorruptReportReasonBytes = 240

var errStateCorruptAwaitingCenter = errors.New("gate state corrupt recovery awaiting center confirmation")

func quarantineStateFile(path string) (string, error) {
	suffixBytes := make([]byte, 4)
	if _, err := rand.Read(suffixBytes); err != nil {
		return "", fmt.Errorf("generate quarantine suffix: %w", err)
	}
	dest := path + ".corrupt-" + strconv.FormatInt(time.Now().Unix(), 10) + "-" + hex.EncodeToString(suffixBytes)
	if err := os.Rename(path, dest); err != nil {
		return "", fmt.Errorf("rename corrupt state file to %s: %w", filepath.Base(dest), err)
	}
	return dest, nil
}

func existingQuarantinedState(path string) (string, bool) {
	matches, err := filepath.Glob(path + ".corrupt-*")
	if err != nil || len(matches) == 0 {
		return "", false
	}
	sort.Strings(matches)
	return matches[len(matches)-1], true
}

func removeQuarantinedStateFiles(path string) error {
	matches, err := filepath.Glob(path + ".corrupt-*")
	if err != nil {
		return err
	}
	for _, m := range matches {
		if err := os.Remove(m); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func newCorruptRecoveryState(reason string) State {
	return State{
		Epoch:           newEpoch(),
		Totals:          map[string]Counter{},
		Last:            map[string]Counter{},
		CoreLast:        map[string]map[string]Counter{},
		Baseline:        map[string]int64{},
		corruptRecovery: true,
		corruptReason:   truncateUTF8(reason, 1024),
	}
}

func redactStateCorruptReason(err error) string {
	if err == nil {
		return ""
	}
	clean := strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' || r == '\t' {
			return ' '
		}
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, err.Error())
	return truncateUTF8(strings.TrimSpace(clean), maxCorruptReportReasonBytes)
}

func truncateUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	for maxBytes > 0 && !utf8.RuneStart(s[maxBytes]) {
		maxBytes--
	}
	return s[:maxBytes]
}

// applyGuard is the single gate before applying any kernel config: it enforces
// revocation and blocks applying configs during corrupt recovery until the
// center has authenticated this device identity and accepted the report.
func (a *Agent) applyGuard() (int64, error) {
	a.mu.Lock()
	revoked := a.st.Revoked || a.center.revoked.Load()
	awaitingCorruptAck := a.st.corruptRecovery && a.st.CorruptReportedEpoch == ""
	appliedRev := a.st.Applied
	a.mu.Unlock()
	if revoked {
		return 0, errGateRevoked
	}
	if awaitingCorruptAck {
		return 0, errStateCorruptAwaitingCenter
	}
	return appliedRev, nil
}

// ensureCorruptReported reports a corrupt-state recovery to the center before
// polling or applying config. Returning false keeps the worker from applying
// config until the center either confirms receipt or revokes the device.
func (a *Agent) ensureCorruptReported(ctx context.Context) bool {
	a.mu.Lock()
	if !a.st.corruptRecovery || a.st.CorruptReportedEpoch != "" {
		a.mu.Unlock()
		return true
	}
	if a.st.Revoked || a.center.revoked.Load() {
		a.mu.Unlock()
		return false
	}
	reason := a.st.corruptReason
	epoch := a.st.Epoch
	a.mu.Unlock()

	if reason == "" {
		reason = contracts.GateStateCorruptDefaultReason
	}
	code, err := a.center.call(ctx, "POST", "/agent/state", contracts.GateState{
		StateCorrupt: true,
		Error:        truncateUTF8(reason, 8192),
	}, nil)
	if err != nil {
		if errors.Is(err, errGateRevoked) || a.center.revoked.Load() {
			a.mu.Lock()
			a.st.Revoked = true
			saveErr := a.st.save(a.statePath())
			a.mu.Unlock()
			if saveErr != nil {
				log.Printf("operation=gate.state.persist_revoked outcome=failed reason=%q", redactStateCorruptReason(saveErr))
			}
			return false
		}
		log.Printf("operation=gate.state.report_corrupt outcome=failed code=%d reason=%q", code, redactStateCorruptReason(err))
		return false
	}

	a.mu.Lock()
	prev := a.st.CorruptReportedEpoch
	a.st.CorruptReportedEpoch = epoch
	saveErr := a.st.save(a.statePath())
	if saveErr != nil {
		a.st.CorruptReportedEpoch = prev
		a.mu.Unlock()
		log.Printf("operation=gate.state.report_corrupt outcome=save_failed reason=%q", redactStateCorruptReason(saveErr))
		return false
	}
	a.st.corruptRecovery = false
	a.st.corruptReason = ""
	a.mu.Unlock()
	log.Printf("operation=gate.state.report_corrupt outcome=ok epoch=%q", epoch)
	return true
}
