package selfupdate

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/shusfun/weir/internal/gate"
	"github.com/shusfun/weir/internal/layahost"
)

var UnitsDir = "/etc/systemd/system"
var LocalGateConfig = "/etc/weir/gate/agent.json"
var localGatePaths = gate.DefaultPaths
var errLocalGateConflict = errors.New("local_gate_identity_conflict")

// LocalGateIdentity binds the queued operation to the identity the center checked.
type LocalGateIdentity struct {
	GateID    int64  `json:"gate_id"`
	Center    string `json:"center"`
	PublicKey string `json:"public_key"`
	Retired   bool   `json:"retired,omitempty"`
}

func (i LocalGateIdentity) valid() bool {
	key, err := base64.StdEncoding.DecodeString(i.PublicKey)
	return i.GateID > 0 && strings.HasPrefix(i.Center, "http://127.0.0.1:") && err == nil && len(key) == ed25519.PublicKeySize
}

func (i LocalGateIdentity) Matches(cfg gate.Config, listen string) bool {
	key, err := base64.StdEncoding.DecodeString(cfg.PrivateKey)
	return i.valid() && i.GateID == cfg.GateID && i.Center == cfg.Center && i.Center == listen && err == nil && len(key) == ed25519.PrivateKeySize &&
		base64.StdEncoding.EncodeToString(ed25519.PrivateKey(key).Public().(ed25519.PublicKey)) == i.PublicKey
}

func PreflightLocalGate() error {
	if _, err := installArgs(); err != nil {
		return err
	}
	if _, err := currentPackage(); err != nil {
		return errors.New("installed_package_verification_failed")
	}
	if _, err := exec.LookPath("systemctl"); err != nil {
		return errors.New("systemd_required")
	}
	return nil
}

// Only the installed root-owned release is executable by this request channel.
func currentPackage() (string, error) {
	link, err := os.Readlink(filepath.Join(Base, "current"))
	if err != nil || filepath.Dir(link) != "releases" || !safeVersion.MatchString(filepath.Base(link)) {
		return "", errors.New("installed_package_invalid")
	}
	dir := filepath.Join(Base, link)
	if err = layahost.TrustedDirectory(dir); err != nil {
		return "", err
	}
	manifest, err := os.ReadFile(filepath.Join(dir, "SHA256SUMS"))
	if err != nil {
		return "", err
	}
	if err = layahost.TrustedFile(filepath.Join(dir, "SHA256SUMS")); err != nil {
		return "", err
	}
	found := map[string]bool{}
	for _, line := range strings.Split(string(manifest), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		if len(fields) != 2 || len(fields[0]) != 64 {
			return "", errors.New("installed_manifest_invalid")
		}
		name := strings.TrimPrefix(fields[1], "*")
		if filepath.IsAbs(name) || filepath.Clean(name) != name || name == "." || name == ".." || strings.HasPrefix(name, "../") || strings.Contains(name, "\\") {
			return "", errors.New("installed_manifest_invalid")
		}
		path := filepath.Join(dir, name)
		if err = layahost.TrustedFile(path); err != nil {
			return "", err
		}
		st, err := os.Lstat(path)
		if err != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0022 != 0 {
			return "", errors.New("installed_file_invalid")
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return "", err
		}
		sum := sha256.Sum256(b)
		if hex.EncodeToString(sum[:]) != strings.ToLower(fields[0]) {
			return "", errors.New("installed_checksum_mismatch")
		}
		found[name] = true
	}
	for _, name := range []string{"weir", "install.sh", "VERSION"} {
		if !found[name] {
			return "", errors.New("installed_manifest_incomplete")
		}
	}
	return dir, nil
}

func (w *writer) enableLocalGate(ctx context.Context, identity *LocalGateIdentity) error {
	w.set(func(s *Status) { s.Stage = "local-gate.preflight" })
	args, err := installArgs()
	if err != nil {
		return err
	}
	paths := localGatePaths()
	paths.Config = LocalGateConfig
	current, err := checkedLocalGate(paths, "http://"+loopbackListen(args[1]), identity)
	if err != nil {
		return err
	}
	dir, err := currentPackage()
	if err != nil {
		return err
	}
	if _, err := exec.LookPath("systemctl"); err != nil {
		return errors.New("systemd_required")
	}
	w.set(func(s *Status) { s.State = "installing" })
	w.log("启用中心本机执行端；保留中心数据及远程设备身份，服务将短暂重启")
	names := []string{"weir-center.service", "weir-helper.service", "weir-gate.service", "weir-local-pair.service", "weir-dsh.service", "weir-laya-helper.service", "weir-update.path"}
	enabled, active := map[string]bool{}, map[string]bool{}
	for _, name := range names {
		enabled[name] = exec.Command("systemctl", "is-enabled", "--quiet", name).Run() == nil
		active[name] = exec.Command("systemctl", "is-active", "--quiet", name).Run() == nil
	}
	snapshot := map[string][]byte{}
	for _, name := range names {
		b, e := os.ReadFile(filepath.Join(UnitsDir, name))
		if e == nil {
			snapshot[name] = b
		} else if !os.IsNotExist(e) {
			return e
		}
	}
	before, err := os.ReadFile(RoleFile)
	if err != nil {
		return err
	}
	var restoreIdentity func() error
	install := func() error {
		if identity != nil && identity.Retired {
			// Stop the old agent (embedded or standalone) before moving state
			// files so it cannot recreate the old state or revocation marker.
			for _, name := range []string{"weir-center.service", "weir-gate.service", "weir-helper.service"} {
				if active[name] {
					if err := exec.CommandContext(ctx, "systemctl", "stop", name).Run(); err != nil {
						return fmt.Errorf("stop %s before retired identity cleanup: %w", name, err)
					}
				}
			}
			var err error
			restoreIdentity, err = BackupRetiredLocalGate(paths, current)
			if err != nil {
				return err
			}
		}
		w.set(func(s *Status) { s.Stage = "local-gate.install" })
		return runInstaller(ctx, dir, []string{"standalone", args[1]}, w.log)
	}
	if err = install(); err != nil {
		w.set(func(s *Status) { s.Stage = "local-gate.restore" })
		// Recovery must outlive a cancelled installer, and restore service roles as
		// well as unit contents. Any paired identity is retained for a later retry.
		recovery, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		var recoveryErrors []error
		restore := func(err error) {
			if err != nil {
				recoveryErrors = append(recoveryErrors, err)
			}
		}
		for _, name := range names {
			_, unitErr := os.Stat(filepath.Join(UnitsDir, name))
			if active[name] || unitErr == nil {
				restore(exec.CommandContext(recovery, "systemctl", "disable", "--now", name).Run())
			}
		}
		if restoreIdentity != nil {
			// Keep a new pairing if the installer reached it. Otherwise restore
			// the retired identity and its startup barrier for the next attempt.
			if _, e := os.Lstat(paths.Config); os.IsNotExist(e) {
				restore(restoreIdentity())
			} else {
				restore(e)
			}
		}
		for _, name := range names {
			path := filepath.Join(UnitsDir, name)
			if b, ok := snapshot[name]; ok {
				restore(os.WriteFile(path, b, 0644))
			} else {
				if e := os.Remove(path); e != nil && !os.IsNotExist(e) {
					restore(e)
				}
			}
		}
		restore(os.WriteFile(RoleFile, before, 0644))
		restore(exec.CommandContext(recovery, "systemctl", "daemon-reload").Run())
		for _, name := range names {
			if enabled[name] {
				restore(exec.CommandContext(recovery, "systemctl", "enable", name).Run())
			}
			if active[name] {
				restore(exec.CommandContext(recovery, "systemctl", "restart", name).Run())
			}
		}
		if len(recoveryErrors) > 0 {
			return errors.New("local_gate_enable_failed_recovery_incomplete")
		}
		if errors.Is(err, errLocalGateConflict) {
			return errLocalGateConflict
		}
		return errors.New("local_gate_enable_failed_restored")
	}
	w.set(func(s *Status) { s.Stage = "local-gate.complete" })
	return nil
}

func checkedLocalGate(paths gate.Paths, listen string, identity *LocalGateIdentity) (gate.Config, error) {
	_, err := os.Lstat(paths.Config)
	if os.IsNotExist(err) && identity == nil {
		_, markerErr := os.Lstat(filepath.Join(paths.KernelsDir, ".revoked"))
		if os.IsNotExist(markerErr) {
			return gate.Config{}, nil
		}
	}
	if err != nil || identity == nil || layahost.TrustedFile(paths.Config) != nil {
		return gate.Config{}, errLocalGateConflict
	}
	cfg, err := gate.LoadConfig(paths.Config)
	if err != nil || !identity.Matches(cfg, listen) {
		return gate.Config{}, errLocalGateConflict
	}
	if !identity.Retired {
		if _, err := os.Lstat(filepath.Join(paths.KernelsDir, ".revoked")); !os.IsNotExist(err) {
			return gate.Config{}, errLocalGateConflict
		}
	}
	return cfg, nil
}

// BackupRetiredLocalGate preserves the previous pairing and applied state before
// a fresh pairing. All moves are on the same filesystem as their source.
func BackupRetiredLocalGate(paths gate.Paths, trusted gate.Config) (func() error, error) {
	current, err := gate.LoadConfig(paths.Config)
	if err != nil || current != trusted {
		return nil, errors.Join(errLocalGateConflict, err)
	}
	var nonce [8]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return nil, err
	}
	suffix := ".retired-" + time.Now().UTC().Format("20060102T150405.000000000Z") + "-" + hex.EncodeToString(nonce[:])
	files := []string{filepath.Join(paths.Data, "state.json"), filepath.Join(paths.CoresDir, "firewall.json")}
	for _, name := range []string{"xray.json", "sing-box.json", "mihomo.json"} {
		files = append(files, filepath.Join(paths.CoresDir, name))
	}
	// Leave the identity in place until all other moves succeed, so interrupted
	// cleanup can still be authenticated by the next request.
	files = append(files, filepath.Join(paths.KernelsDir, ".revoked"), paths.Config)
	var backups [][2]string
	rollback := func() error {
		var restoreErr error
		for i := len(backups) - 1; i >= 0; i-- {
			path, backup := backups[i][0], backups[i][1]
			if _, err := os.Lstat(path); !os.IsNotExist(err) {
				restoreErr = errors.Join(restoreErr, fmt.Errorf("cannot restore retired backup at %s", path), err)
				continue
			}
			restoreErr = errors.Join(restoreErr, os.Rename(backup, path))
		}
		return restoreErr
	}
	for _, path := range files {
		if err := os.Rename(path, path+suffix); err != nil {
			if path != paths.Config && os.IsNotExist(err) {
				continue
			}
			return nil, errors.Join(err, rollback())
		}
		backups = append(backups, [2]string{path, path + suffix})
	}
	return rollback, nil
}

func loopbackListen(listen string) string {
	i := strings.LastIndex(listen, ":")
	if i < 0 {
		return listen
	}
	return "127.0.0.1" + listen[i:]
}

func (w *writer) prepareLaya(ctx context.Context) error {
	if _, err := role(); err != nil {
		return err
	}
	w.set(func(s *Status) { s.State = "installing" })
	w.log("准备官方 Laya 固定部署档案")
	target := "center"
	if LocalRole() == "gate" {
		target = "gate"
	}
	_, err := layahost.Prepare(ctx, target, func(stage string) {
		w.set(func(s *Status) { s.Stage = stage })
		w.log("laya.prepare." + stage)
	})
	return err
}

// Public state contains no device credential.
func LocalRole() string { b, _ := os.ReadFile(RoleFile); return strings.TrimSpace(string(b)) }

func LocalIdentity() (gate.Config, error) { return gate.LoadConfig(LocalGateConfig) }

func LocalListen() string {
	args, err := installArgs()
	if err != nil {
		return ""
	}
	return "http://" + loopbackListen(args[1])
}
