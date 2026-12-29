package gate

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadStateCorruptFileIsQuarantined(t *testing.T) {
	dir := t.TempDir()
	statePath := filepath.Join(dir, "state.json")
	corruptContent := `{"epoch":"old-epoch","revoked":true,"totals":`
	if err := os.WriteFile(statePath, []byte(corruptContent), 0600); err != nil {
		t.Fatal(err)
	}

	st, err := loadState(statePath)
	if err != nil {
		t.Fatalf("expected corrupt state to continue with fresh epoch, got err=%v", err)
	}
	if !st.corruptRecovery || st.Epoch == "" || st.Epoch == "old-epoch" {
		t.Fatalf("expected corrupt recovery state with fresh epoch, got epoch=%q recovery=%v", st.Epoch, st.corruptRecovery)
	}

	matches, err := filepath.Glob(statePath + ".corrupt-*")
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 1 {
		t.Fatalf("expected corrupt state file to be quarantined as %s.corrupt-*, got %v", statePath, matches)
	}
	got, err := os.ReadFile(matches[0])
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != corruptContent {
		t.Fatalf("quarantined content mismatch: got %q, want %q", string(got), corruptContent)
	}
}

func TestLoadStateReadFailureIsNotQuarantined(t *testing.T) {
	dir := t.TempDir()
	statePath := filepath.Join(dir, "state.json")
	// Making state.json a directory triggers a non-ErrNotExist read error on both Linux and Windows.
	if err := os.Mkdir(statePath, 0700); err != nil {
		t.Fatal(err)
	}
	_, err := loadState(statePath)
	if err == nil {
		t.Fatal("expected read failure error, got nil")
	}
	if _, statErr := os.Stat(statePath); statErr != nil {
		t.Fatalf("original state path must remain in place after read failure, stat err: %v", statErr)
	}
	matches, globErr := filepath.Glob(statePath + ".corrupt-*")
	if globErr != nil {
		t.Fatal(globErr)
	}
	if len(matches) != 0 {
		t.Fatalf("read failure must not create quarantine files, got %v", matches)
	}
}

func TestQuarantineStateFileRenameFailure(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "does-not-exist-state.json")

	dest, err := quarantineStateFile(missing)
	if dest != "" {
		t.Fatalf("expected empty quarantine path on failure, got %q", dest)
	}
	if err == nil {
		t.Fatal("expected rename error, got nil")
	}
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected wrapped os.ErrNotExist, got %v", err)
	}
	if !strings.Contains(err.Error(), "rename corrupt state file to ") {
		t.Fatalf("expected rename context in error, got %q", err.Error())
	}
}
