"""Exercise installation retention on a real Linux filesystem with isolated services."""
import hashlib
import os
import pathlib
import shutil
import signal
import stat
import subprocess
import tempfile
import time
import unittest

if os.name == "posix":
    import fcntl


@unittest.skipUnless(os.name == "posix" and os.geteuid() == 0, "Linux root container required")
class InstallCleanupTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix="weir-release-test-")
        self.addCleanup(self.temp.cleanup)
        self.root = pathlib.Path(self.temp.name)
        self.base = self.root / "opt/weir"
        self.script = pathlib.Path(__file__).with_name("install.sh").read_text(encoding="utf-8")
        for path in ("/usr/local/lib/weir", "/usr/local/bin/weir", "/etc/systemd/system", "/var/lib/weir", "/etc/weir", "/opt/weir", "/run/lock"):
            self.script = self.script.replace(path, str(self.root / path.lstrip("/")))
        for p in (self.root / "etc/systemd/system", self.root / "usr/local/bin", self.root / "bin"):
            p.mkdir(parents=True, exist_ok=True)
        systemctl = self.root / "bin/systemctl"
        systemctl.write_text(
            '#!/bin/sh\n'
            '[ -z "${SYSTEMCTL_LOG:-}" ] || printf "%s\\n" "$*" >> "$SYSTEMCTL_LOG"\n'
            'case "$*" in *is-active*|*is-enabled*) echo "Failed to get unit file state" >&2; exit 1;; '
            '*restart*) [ "${FAIL_SERVICE:-0}" != 1 ] || exit 1;; esac\n'
            'exit 0\n',
            encoding="utf-8",
        )
        systemctl.chmod(0o755)
        self.env = dict(os.environ, PATH=str(systemctl.parent) + ":" + os.environ["PATH"], WEIR_UPDATE_ID="install-cleanup-test")

    def package(self, version, extra=None):
        p = self.root / ("package-" + version)
        p.mkdir(exist_ok=True)
        files = {
            "weir": '#!/bin/sh\n[ "${FAIL_HEALTH:-0}" != 1 ]\n',
            "install.sh": self.script,
            "VERSION": version + "\n",
            "source.tar.gz": "source",
        }
        files.update(extra or {})
        sums = []
        for name, body in files.items():
            target = p / name
            target.parent.mkdir(parents=True, exist_ok=True)
            target.write_text(body, encoding="utf-8")
            target.chmod(0o755)
            sums.append(hashlib.sha256(target.read_bytes()).hexdigest() + "  " + name)
        (p / "SHA256SUMS").write_text("\n".join(sums) + "\n", encoding="utf-8")
        (p / ("weir-" + version + "-linux-amd64.tar.gz")).write_text("outer download must not be installed", encoding="utf-8")
        return p

    def install(self, version, ok=True, **env):
        p = self.package(version)
        result = subprocess.run(["sh", str(p / "install.sh"), "gate"], env=dict(self.env, **env), text=True, capture_output=True)
        if (result.returncode == 0) != ok:
            self.fail(f"install {version}: {result.returncode}\n{result.stdout}\n{result.stderr}")
        return result

    def pointers(self):
        return tuple(os.readlink(self.base / name) if (self.base / name).is_symlink() else None for name in ("current", "previous"))

    def test_upgrade_reinstall_and_rollback(self):
        for version in ("1.0.0", "1.1.0", "1.2.0", "1.2.0"):
            result = self.install(version)
            self.assertIn("release cleanup update=install-cleanup-test", result.stdout)
            self.assertNotIn("Failed to get unit file state", result.stderr)
        self.assertEqual(self.pointers(), ("releases/1.2.0", "releases/1.1.0"))
        self.assertEqual(sorted(p.name for p in (self.base / "releases").iterdir()), ["1.1.0", "1.2.0"])
        self.assertFalse(list((self.base / "releases").glob("*/weir-*-linux-*.tar.gz")))
        for version in ("1.1.0", "1.2.0"):
            target = self.base / "releases" / version
            self.assertTrue((target / "install.sh").is_file())
            self.assertTrue((target / "source.tar.gz").is_file())
            check = subprocess.run(["sha256sum", "-c", "SHA256SUMS"], cwd=target, capture_output=True)
            self.assertEqual(check.returncode, 0, check.stderr)
        self.install("1.1.0")
        self.assertEqual(self.pointers(), ("releases/1.1.0", "releases/1.2.0"))

    def test_failed_install_preserves_both_original_versions(self):
        self.install("1.0.0")
        self.install("1.1.0")
        self.install("1.2.0", ok=False, FAIL_SERVICE="1")
        self.assertEqual(self.pointers(), ("releases/1.1.0", "releases/1.0.0"))
        self.assertTrue((self.base / "releases/1.0.0/weir").is_file())
        self.install("1.3.0")
        self.assertEqual(sorted(p.name for p in (self.base / "releases").iterdir()), ["1.1.0", "1.3.0"])

    def test_failed_upgrade_restores_host_units_and_installer(self):
        self.install("1.0.0")
        unit = self.root / "etc/systemd/system/weir-helper.service"
        original = unit.read_bytes() + b"\n# previous host contract\n"
        unit.write_bytes(original)
        installer = self.root / "usr/local/lib/weir/install.sh"
        previous_installer = installer.read_bytes()
        self.install("1.1.0", ok=False, FAIL_SERVICE="1")
        self.assertEqual(unit.read_bytes(), original)
        self.assertEqual(installer.read_bytes(), previous_installer)
        self.assertEqual((self.root / "etc/weir/role").read_text().strip(), "gate")

    def test_in_use_release_is_preserved_until_next_install(self):
        self.install("1.0.0")
        process = subprocess.Popen(["sleep", "60"], cwd=self.base / "releases/1.0.0")
        try:
            self.install("1.1.0")
            self.install("1.2.0")
            self.assertTrue((self.base / "releases/1.0.0").is_dir())
        finally:
            process.terminate()
            process.wait(timeout=10)
        self.install("1.2.0")
        self.assertFalse((self.base / "releases/1.0.0").exists())

    def test_killed_installer_recovers_durable_host_snapshot(self):
        self.install("1.0.0")
        unit = self.root / "etc/systemd/system/weir-helper.service"
        original = unit.read_bytes() + b"\n# original host contract\n"
        unit.write_bytes(original)
        ready = self.root / "paused"
        systemctl = self.root / "bin/systemctl"
        systemctl.write_text('#!/bin/sh\ncase "$*" in *restart*) if [ -n "${PAUSE_FILE:-}" ]; then touch "$PAUSE_FILE"; sleep 60; fi;; esac\nexit 0\n', encoding="utf-8")
        p = self.package("1.1.0")
        proc = subprocess.Popen(["sh", str(p / "install.sh"), "gate"], env=dict(self.env, PAUSE_FILE=str(ready)), start_new_session=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        try:
            deadline = time.monotonic() + 15
            while not ready.exists() and time.monotonic() < deadline:
                if proc.poll() is not None:
                    self.fail("installer exited before crash injection")
                time.sleep(0.02)
            self.assertTrue(ready.exists(), "installer did not reach service activation")
            os.killpg(proc.pid, signal.SIGKILL)
            proc.wait(timeout=5)
            pending = self.base / ".install-pending"
            self.assertTrue((pending / "recover.sh").is_file())
            self.assertEqual(self.pointers()[0], "releases/1.1.0")
            result = subprocess.run(["sh", str(pending / "recover.sh"), "--boot"], env=self.env, text=True, capture_output=True, timeout=15)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(self.pointers(), ("releases/1.0.0", None))
            self.assertEqual(unit.read_bytes(), original)
            self.assertFalse(pending.exists())
            self.install("1.2.0")
        finally:
            if proc.poll() is None:
                os.killpg(proc.pid, signal.SIGKILL)
                proc.wait(timeout=5)

    def test_symlink_release_and_manifest_escape_are_rejected(self):
        self.install("1.0.0")
        outside = self.root / "outside"
        outside.mkdir()
        (outside / "keep").write_text("keep", encoding="utf-8")
        (self.base / "releases/1.1.0").symlink_to(outside, target_is_directory=True)
        self.install("1.1.0", ok=False)
        self.assertEqual((outside / "keep").read_text(), "keep")
        self.assertFalse((outside / "weir").exists())
        p = self.package("1.2.0", {"../escape": "bad"})
        result = subprocess.run(["sh", str(p / "install.sh"), "gate"], env=self.env, text=True, capture_output=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("Invalid package manifest path", result.stderr)
        self.assertFalse((self.base / "releases/escape").exists())

    def test_concurrent_installer_is_rejected(self):
        self.install("1.0.0")
        with (self.root / "run/lock/weir-install.lock").open("w") as lock:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
            result = self.install("1.1.0", ok=False)
            self.assertIn("Another installation is running", result.stderr)
        self.assertEqual(self.pointers(), ("releases/1.0.0", None))

    def test_center_install_resets_failed_update_units_and_creates_work_dir(self):
        cfg_dir = self.root / "etc/weir/center"
        cfg_dir.mkdir(parents=True, exist_ok=True)
        (cfg_dir / "config.json").write_text('{"installed":true,"listen":"127.0.0.1:19810"}\n', encoding="utf-8")
        legacy_work = self.root / "var/lib/weir/update-work"
        legacy_work.mkdir(parents=True, exist_ok=True)
        systemctl_log = self.root / "systemctl.log"

        p = self.package("1.0.0")
        result = subprocess.run(
            ["sh", str(p / "install.sh"), "center"],
            env=dict(self.env, SYSTEMCTL_LOG=str(systemctl_log)),
            text=True,
            capture_output=True,
        )
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)

        work_dir = self.root / "var/lib/weir-update-work"
        self.assertTrue(work_dir.is_dir())
        self.assertEqual(stat.S_IMODE(work_dir.stat().st_mode), 0o700)
        self.assertFalse(legacy_work.exists())

        calls = systemctl_log.read_text(encoding="utf-8").splitlines()
        reset_cmd = "reset-failed weir-update.path weir-update.service"
        restart_cmd = "restart weir-update.path"
        self.assertIn(reset_cmd, calls)
        self.assertIn(restart_cmd, calls)
        self.assertLess(calls.index(reset_cmd), calls.index(restart_cmd))

        systemctl_log.unlink()
        p_fail = self.package("1.1.0")
        fail_res = subprocess.run(
            ["sh", str(p_fail / "install.sh"), "center"],
            env=dict(self.env, SYSTEMCTL_LOG=str(systemctl_log), FAIL_SERVICE="1"),
            text=True,
            capture_output=True,
        )
        self.assertNotEqual(fail_res.returncode, 0)
        recover_calls = systemctl_log.read_text(encoding="utf-8").splitlines()
        self.assertGreaterEqual(recover_calls.count(reset_cmd), 2)

        lock_file = self.root / "var/lib/weir-update-work.lock"
        lock_file.write_text("", encoding="utf-8")
        purge_res = subprocess.run(
            ["sh", str(self.root / "usr/local/lib/weir/install.sh"), "uninstall", "--purge"],
            env=self.env,
            text=True,
            capture_output=True,
        )
        self.assertEqual(purge_res.returncode, 0, purge_res.stdout + purge_res.stderr)
        self.assertFalse(work_dir.exists())
        self.assertFalse(lock_file.exists())

    def test_uninstall_purge_rejects_held_locks_without_modifying_host(self):
        var_lib = self.root / "var/lib"
        var_lib.mkdir(parents=True, exist_ok=True)
        var_lib.chmod(0o750)
        run_lock = self.root / "run/lock"
        run_lock.mkdir(parents=True, exist_ok=True)
        run_lock.chmod(0o1777)

        cfg_dir = self.root / "etc/weir/center"
        cfg_dir.mkdir(parents=True, exist_ok=True)
        (cfg_dir / "config.json").write_text('{"installed":true,"listen":"127.0.0.1:19810"}\n', encoding="utf-8")
        p = self.package("1.0.0")
        install_res = subprocess.run(["sh", str(p / "install.sh"), "center"], env=self.env, text=True, capture_output=True)
        self.assertEqual(install_res.returncode, 0, install_res.stdout + install_res.stderr)
        self.assertEqual(stat.S_IMODE(var_lib.stat().st_mode), 0o750)
        self.assertEqual(stat.S_IMODE(run_lock.stat().st_mode), 0o1777)

        systemctl_log = self.root / "systemctl.log"
        installer = self.root / "usr/local/lib/weir/install.sh"
        work_lock = self.root / "var/lib/weir-update-work.lock"
        install_lock = self.root / "run/lock/weir-install.lock"
        checks = [
            (work_lock, "Another update or installation is running"),
            (install_lock, "Another installation is running"),
        ]
        for lock_path, expected_err in checks:
            with self.subTest(lock=lock_path.name):
                systemctl_log.unlink(missing_ok=True)
                with lock_path.open("w") as lock:
                    fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
                    res = subprocess.run(
                        ["sh", str(installer), "uninstall", "--purge"],
                        env=dict(self.env, SYSTEMCTL_LOG=str(systemctl_log)),
                        text=True,
                        capture_output=True,
                    )
                self.assertNotEqual(res.returncode, 0)
                self.assertIn(expected_err, res.stderr)
                self.assertFalse(systemctl_log.exists())
                self.assertEqual(stat.S_IMODE(var_lib.stat().st_mode), 0o750)
                self.assertEqual(stat.S_IMODE(run_lock.stat().st_mode), 0o1777)
                self.assertTrue((self.root / "usr/local/bin/weir").is_symlink())
                self.assertTrue((self.root / "etc/systemd/system/weir-center.service").is_file())
                self.assertTrue((self.root / "etc/weir/role").is_file())
                self.assertTrue((self.root / "var/lib/weir/center").is_dir())
                self.assertTrue((self.root / "var/lib/weir-update-work").is_dir())

        purge_res = subprocess.run(
            ["sh", str(installer), "uninstall", "--purge"],
            env=self.env,
            text=True,
            capture_output=True,
        )
        self.assertEqual(purge_res.returncode, 0, purge_res.stdout + purge_res.stderr)
        self.assertEqual(stat.S_IMODE(var_lib.stat().st_mode), 0o750)
        self.assertEqual(stat.S_IMODE(run_lock.stat().st_mode), 0o1777)
        self.assertFalse((self.root / "var/lib/weir").exists())
        self.assertFalse((self.root / "var/lib/weir-update-work").exists())
        self.assertFalse(work_lock.exists())

        shutil.rmtree(var_lib)
        shutil.rmtree(run_lock)
        missing_dirs_res = subprocess.run(
            ["sh", str(p / "install.sh"), "uninstall", "--purge"],
            env=self.env,
            text=True,
            capture_output=True,
        )
        self.assertEqual(missing_dirs_res.returncode, 0, missing_dirs_res.stdout + missing_dirs_res.stderr)
        self.assertFalse(var_lib.exists())
        self.assertFalse(run_lock.exists())

    def test_paired_gate_cannot_expand_to_standalone_but_unpaired_gate_can(self):
        self.install("1.0.0")
        agent_cfg = self.root / "etc/weir/gate/agent.json"
        agent_cfg.write_text('{"gate_id":"g1"}\n', encoding="utf-8")
        gate_unit = self.root / "etc/systemd/system/weir-gate.service"
        gate_unit.write_text("[Unit]\nDescription=existing gate\n", encoding="utf-8")
        original_gate_unit = gate_unit.read_bytes()
        systemctl_log = self.root / "systemctl.log"

        p = self.package("1.1.0")
        for kind in ("regular", "dangling_symlink"):
            with self.subTest(kind=kind):
                if kind == "dangling_symlink":
                    agent_cfg.unlink()
                    agent_cfg.symlink_to(self.root / "missing-agent-target")
                systemctl_log.unlink(missing_ok=True)
                rejected = subprocess.run(
                    ["sh", str(p / "install.sh"), "standalone"],
                    env=dict(self.env, SYSTEMCTL_LOG=str(systemctl_log)),
                    text=True,
                    capture_output=True,
                )
                self.assertNotEqual(rejected.returncode, 0)
                self.assertIn("already paired", rejected.stderr)
                self.assertFalse(systemctl_log.exists())
                self.assertEqual((self.root / "etc/weir/role").read_text().strip(), "gate")
                self.assertEqual(gate_unit.read_bytes(), original_gate_unit)
                self.assertFalse((self.root / "etc/systemd/system/weir-center.service").exists())

        agent_cfg.unlink()
        cfg_dir = self.root / "etc/weir/center"
        cfg_dir.mkdir(parents=True, exist_ok=True)
        (cfg_dir / "config.json").write_text('{"installed":true,"listen":"127.0.0.1:19810"}\n', encoding="utf-8")
        expanded = subprocess.run(
            ["sh", str(p / "install.sh"), "standalone"],
            env=self.env,
            text=True,
            capture_output=True,
        )
        self.assertEqual(expanded.returncode, 0, expanded.stdout + expanded.stderr)
        self.assertEqual((self.root / "etc/weir/role").read_text().strip(), "standalone")
        self.assertTrue((self.root / "etc/systemd/system/weir-center.service").is_file())
        self.assertTrue((self.root / "etc/systemd/system/weir-local-pair.service").is_file())
        self.assertFalse(gate_unit.exists())


if __name__ == "__main__":
    unittest.main()
