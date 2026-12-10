//go:build linux

package selfupdate

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shusfun/weir/internal/gate"
)

func localGateFixture(t *testing.T) string {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("requires root-owned installed package; run the privileged selfupdate test binary")
	}
	setup(t, "center", false)
	oldUnits, oldConfig := UnitsDir, LocalGateConfig
	UnitsDir = filepath.Join(Base, "units")
	LocalGateConfig = filepath.Join(Base, "agent.json")
	oldPaths := localGatePaths
	localGatePaths = func() gate.Paths {
		return gate.Paths{Config: LocalGateConfig, Data: Base, CoresDir: filepath.Join(Base, "config"), KernelsDir: Base}
	}
	t.Cleanup(func() { UnitsDir, LocalGateConfig, localGatePaths = oldUnits, oldConfig, oldPaths })
	if err := os.MkdirAll(UnitsDir, 0755); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(Base, "releases", "0.1.14")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	manifest := ""
	for _, name := range []string{"weir", "install.sh", "VERSION"} {
		body := []byte(name)
		if err := os.WriteFile(filepath.Join(dir, name), body, 0755); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(body)
		manifest += hex.EncodeToString(sum[:]) + "  " + name + "\n"
	}
	if err := os.WriteFile(filepath.Join(dir, "SHA256SUMS"), []byte(manifest), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("releases/0.1.14", filepath.Join(Base, "current")); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(Base, "bin")
	if err := os.MkdirAll(bin, 0755); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\ncase \"$1\" in is-enabled|is-active) [ \"$3\" = weir-center.service ] ;; *) exit 0 ;; esac\n"
	if err := os.WriteFile(filepath.Join(bin, "systemctl"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	return dir
}

func TestLocalGateUsesVerifiedPackageAndPreservesListen(t *testing.T) {
	dir := localGateFixture(t)
	if err := PreflightLocalGate(); err != nil {
		t.Fatal(err)
	}
	calls := 0
	runInstaller = func(_ context.Context, got string, args []string, _ func(string)) error {
		calls++
		if got != dir || strings.Join(args, " ") != "standalone 127.0.0.1:20000" {
			t.Fatalf("unexpected installer %s %v", got, args)
		}
		return nil
	}
	request(t, Request{ID: "local-test-enable", Action: "enable-local-gate"})
	if err := Apply(t.Context()); err != nil || calls != 1 {
		t.Fatal(err, calls)
	}
	request(t, Request{ID: "local-test-enable", Action: "enable-local-gate"})
	// A completed operation must be returned rather than rerun by the API;
	// the persisted receipt remains readable independently of current status.
	if st, ok := ReadOperation("local-test-enable"); !ok || st.State != "done" {
		t.Fatal(st, ok)
	}
	_ = os.Remove(filepath.Join(Dir, "request.json"))
	if err := os.WriteFile(filepath.Join(dir, "weir"), []byte("tampered"), 0755); err != nil {
		t.Fatal(err)
	}
	if PreflightLocalGate() == nil {
		t.Fatal("tampered current package accepted")
	}
}

func TestLocalGateConflictAndFailedConversionRestoreRole(t *testing.T) {
	localGateFixture(t)
	if err := os.WriteFile(LocalGateConfig, []byte(`{"center":"https://another.example","gate_id":9,"private_key":"invalid"}`), 0600); err != nil {
		t.Fatal(err)
	}
	w := &writer{}
	if err := w.enableLocalGate(t.Context(), nil); err == nil || err.Error() != "local_gate_identity_conflict" {
		t.Fatal("identity conflict accepted", err)
	}
	_ = os.Remove(LocalGateConfig)
	unit := filepath.Join(UnitsDir, "weir-center.service")
	if err := os.WriteFile(unit, []byte("original"), 0644); err != nil {
		t.Fatal(err)
	}
	runInstaller = func(_ context.Context, _ string, _ []string, _ func(string)) error {
		_ = os.WriteFile(RoleFile, []byte("standalone"), 0644)
		_ = os.WriteFile(unit, []byte("changed"), 0644)
		_ = os.WriteFile(filepath.Join(UnitsDir, "weir-helper.service"), []byte("new"), 0644)
		return errors.New("fixture installer failed")
	}
	if err := w.enableLocalGate(t.Context(), nil); err == nil || err.Error() != "local_gate_enable_failed_restored" {
		t.Fatal(err)
	}
	if LocalRole() != "center" {
		t.Fatal("role not restored")
	}
	if b, _ := os.ReadFile(unit); string(b) != "original" {
		t.Fatal("unit not restored")
	}
	if _, err := os.Stat(filepath.Join(UnitsDir, "weir-helper.service")); !os.IsNotExist(err) {
		t.Fatal("new unit retained", err)
	}
}

func TestLocalGateRetiredRootChecksIdentityAndClearsRevocation(t *testing.T) {
	for _, scenario := range []string{"retired", "other-key", "other-listen", "other-id", "unapproved", "installer-fails"} {
		t.Run(scenario, func(t *testing.T) {
			localGateFixture(t)
			pub, priv, err := ed25519.GenerateKey(rand.Reader)
			if err != nil {
				t.Fatal(err)
			}
			cfg := gate.Config{Center: "http://127.0.0.1:20000", GateID: 17, PrivateKey: base64.StdEncoding.EncodeToString(priv)}
			identity := &LocalGateIdentity{Center: cfg.Center, GateID: cfg.GateID, PublicKey: base64.StdEncoding.EncodeToString(pub), Retired: true}
			switch scenario {
			case "other-key":
				identity.PublicKey = base64.StdEncoding.EncodeToString(make([]byte, ed25519.PublicKeySize))
			case "other-listen":
				cfg.Center, identity.Center = "http://127.0.0.1:20001", "http://127.0.0.1:20001"
			case "other-id":
				identity.GateID++
			case "unapproved":
				identity.Retired = false
			}
			body, err := json.Marshal(cfg)
			if err != nil {
				t.Fatal(err)
			}
			marker := filepath.Join(localGatePaths().KernelsDir, ".revoked")
			for path, content := range map[string][]byte{LocalGateConfig: body, marker: []byte("revoked\n")} {
				if err := os.WriteFile(path, content, 0600); err != nil {
					t.Fatal(err)
				}
			}
			called := false
			runInstaller = func(_ context.Context, _ string, _ []string, _ func(string)) error {
				called = true
				for _, path := range []string{LocalGateConfig, marker} {
					if _, err := os.Lstat(path); !os.IsNotExist(err) {
						t.Fatalf("active retired file %s: %v", path, err)
					}
					if backups, err := filepath.Glob(path + ".retired-*"); err != nil || len(backups) != 1 {
						t.Fatalf("backup for %s: %v %v", path, backups, err)
					}
				}
				if scenario == "installer-fails" {
					return errors.New("fixture installer failed")
				}
				return nil
			}
			request(t, Request{ID: "local-retired-test", Action: "enable-local-gate", LocalGate: identity})
			err = Apply(t.Context())
			switch scenario {
			case "retired":
				if err != nil || !called {
					t.Fatal(called, err)
				}
				return
			case "installer-fails":
				if err == nil || err.Error() != "local_gate_enable_failed_restored" || !called {
					t.Fatal(called, err)
				}
			default:
				if !errors.Is(err, errLocalGateConflict) || called {
					t.Fatal(called, err)
				}
			}
			if restored, err := os.ReadFile(LocalGateConfig); err != nil || string(restored) != string(body) {
				t.Fatal("old identity was not preserved", err)
			}
			if _, err := os.Stat(marker); err != nil {
				t.Fatal("revocation marker not preserved", err)
			}
		})
	}
}
