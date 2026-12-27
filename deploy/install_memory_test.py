"""Unit tests for adaptive GOMEMLIMIT, dsh Node heap limit, and optional unit enablement in deploy/install.sh."""
import os
import pathlib
import shutil
import subprocess
import tempfile
import unittest


def sh_program():
    if os.name != "nt":
        found = shutil.which("sh")
        if not found:
            raise unittest.SkipTest("sh is not installed")
        return found
    for candidate in (
        pathlib.Path(r"C:\Program Files\Git\bin\sh.exe"),
        pathlib.Path(r"C:\Program Files\Git\bin\bash.exe"),
    ):
        if candidate.exists():
            return str(candidate)
    raise unittest.SkipTest("Git sh/bash is not installed")


class InstallMemoryLimitsTests(unittest.TestCase):
    def setUp(self):
        self.root = pathlib.Path(tempfile.mkdtemp(prefix="weir-install-mem-"))
        self.addCleanup(shutil.rmtree, self.root, True)
        self.install_sh = pathlib.Path(__file__).with_name("install.sh")
        self.units_dir = self.root / "units"
        self.units_dir.mkdir()

    def render_units(self, mem_kib, role="standalone", extra_env=None):
        meminfo = self.root / "meminfo"
        meminfo.write_text(f"MemTotal:       {mem_kib} kB\nMemFree:        100000 kB\n", encoding="utf-8")
        driver = (
            f'set -eu\n'
            f'WEIR_INSTALL_LIB_ONLY=1\n'
            f'WEIR_MEMINFO="{meminfo.as_posix()}"\n'
            f'. "{self.install_sh.as_posix()}"\n'
            f'units_dir="{self.units_dir.as_posix()}"\n'
            f'role="{role}"\n'
            f'configure_memory_limits\n'
            f'enable_dsh=$(resolve_optional_flag "${{WEIR_ENABLE_DSH:-auto}}" false "WEIR_ENABLE_DSH")\n'
            f'enable_laya=$(resolve_optional_flag "${{WEIR_ENABLE_LAYA:-auto}}" false "WEIR_ENABLE_LAYA")\n'
            f'local_groups="weir-dsh"; local_env=""; local_paths=""; local_after=""\n'
            f'if [ "$role" = standalone ]; then\n'
            f'  local_groups="weir-dsh weir-gate"\n'
            f'  local_env="Environment=WEIR_LOCAL_GATE=/etc/weir/gate/agent.json"\n'
            f'  local_paths=" /var/lib/weir/gate /run/weir"\n'
            f'  local_after=" weir-helper.service"\n'
            f'fi\n'
            f'write_center_unit\n'
            f'write_laya_helper_unit\n'
            f'write_dsh_unit\n'
            f'write_helper_unit\n'
            f'write_gate_unit\n'
            f'active=$(center_active_units)\n'
            f'printf "ACTIVE=%s\\n" "$active"\n'
        )
        env = dict(os.environ)
        env.pop("WEIR_DSH_NODE_HEAP_MB", None)
        env.pop("WEIR_ENABLE_DSH", None)
        env.pop("WEIR_ENABLE_LAYA", None)
        if extra_env:
            env.update(extra_env)
        return subprocess.run(
            [sh_program(), "-c", driver],
            env=env,
            text=True,
            encoding="utf-8",
            capture_output=True,
        )

    def test_gomemlimit_tiers(self):
        cases = [
            ("1g", 1048576, "256MiB", "128MiB"),
            ("below_1.5g", 1572863, "256MiB", "128MiB"),
            ("exact_1.5g", 1572864, "320MiB", "160MiB"),
            ("2g", 2097152, "320MiB", "160MiB"),
            ("below_3g", 3145727, "320MiB", "160MiB"),
            ("exact_3g", 3145728, "384MiB", "192MiB"),
            ("4g", 4194304, "384MiB", "192MiB"),
        ]
        for label, mem_kib, want_center, want_other in cases:
            with self.subTest(tier=label, mem_kib=mem_kib):
                res = self.render_units(mem_kib)
                self.assertEqual(res.returncode, 0, res.stderr)
                center = (self.units_dir / "weir-center.service").read_text(encoding="utf-8")
                laya = (self.units_dir / "weir-laya-helper.service").read_text(encoding="utf-8")
                helper = (self.units_dir / "weir-helper.service").read_text(encoding="utf-8")
                gate = (self.units_dir / "weir-gate.service").read_text(encoding="utf-8")
                dsh = (self.units_dir / "weir-dsh.service").read_text(encoding="utf-8")
                self.assertIn(f"Environment=GOMEMLIMIT={want_center}", center)
                self.assertIn(f"Environment=GOMEMLIMIT={want_other}", laya)
                self.assertIn(f"Environment=GOMEMLIMIT={want_other}", helper)
                self.assertIn(f"Environment=GOMEMLIMIT={want_other}", gate)
                self.assertIn("Environment=NODE_OPTIONS=--max-old-space-size=256", dsh)

    def test_dsh_node_heap_override_and_validation(self):
        res = self.render_units(4194304, extra_env={"WEIR_DSH_NODE_HEAP_MB": "512"})
        self.assertEqual(res.returncode, 0, res.stderr)
        dsh = (self.units_dir / "weir-dsh.service").read_text(encoding="utf-8")
        self.assertIn("Environment=NODE_OPTIONS=--max-old-space-size=512", dsh)

        bad = self.render_units(4194304, extra_env={"WEIR_DSH_NODE_HEAP_MB": "0"})
        self.assertNotEqual(bad.returncode, 0)
        self.assertIn("WEIR_DSH_NODE_HEAP_MB", bad.stderr)

    def test_invalid_meminfo_rejected(self):
        meminfo = self.root / "bad-meminfo"
        meminfo.write_text("MemFree: 100 kB\n", encoding="utf-8")
        driver = (
            f'set -eu\n'
            f'WEIR_INSTALL_LIB_ONLY=1\n'
            f'WEIR_MEMINFO="{meminfo.as_posix()}"\n'
            f'. "{self.install_sh.as_posix()}"\n'
            f'configure_memory_limits\n'
        )
        res = subprocess.run([sh_program(), "-c", driver], text=True, encoding="utf-8", capture_output=True)
        self.assertNotEqual(res.returncode, 0)
        self.assertIn("MemTotal", res.stderr)

    def test_optional_units_not_enabled_by_default(self):
        res = self.render_units(1048576)
        self.assertEqual(res.returncode, 0, res.stderr)
        active_line = [line for line in res.stdout.splitlines() if line.startswith("ACTIVE=")][0]
        self.assertIn("weir-center.service", active_line)
        self.assertIn("weir-update.path", active_line)
        self.assertNotIn("weir-dsh.service", active_line)
        self.assertNotIn("weir-laya-helper.service", active_line)
        center = (self.units_dir / "weir-center.service").read_text(encoding="utf-8")
        self.assertNotIn("weir-laya-helper.service", center)

    def test_optional_units_enabled_when_selected(self):
        res = self.render_units(4194304, extra_env={"WEIR_ENABLE_DSH": "1", "WEIR_ENABLE_LAYA": "1"})
        self.assertEqual(res.returncode, 0, res.stderr)
        active_line = [line for line in res.stdout.splitlines() if line.startswith("ACTIVE=")][0]
        self.assertIn("weir-dsh.service", active_line)
        self.assertIn("weir-laya-helper.service", active_line)
        center = (self.units_dir / "weir-center.service").read_text(encoding="utf-8")
        self.assertIn("Wants=network-online.target weir-laya-helper.service", center)
        self.assertIn("After=network-online.target weir-laya-helper.service", center)

    def test_invalid_optional_flag_rejected(self):
        res = self.render_units(4194304, extra_env={"WEIR_ENABLE_DSH": "maybe"})
        self.assertNotEqual(res.returncode, 0)
        self.assertIn("WEIR_ENABLE_DSH", res.stderr)

    def test_entrypoint_has_no_unbound_rollback_dir(self):
        res = subprocess.run(
            [sh_program(), self.install_sh.as_posix(), "uninstall-plan"],
            text=True,
            encoding="utf-8",
            capture_output=True,
        )
        self.assertNotIn("unbound variable", res.stderr)
        self.assertNotIn("parameter not set", res.stderr)
        self.assertNotIn("rollback_dir", res.stderr)


if __name__ == "__main__":
    unittest.main()
