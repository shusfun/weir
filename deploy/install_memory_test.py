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
            f'local_groups="weir-dsh"; local_env=""; local_paths=""; local_after=""\n'
            f'if [ "$role" = standalone ]; then\n'
            f'  local_groups="weir-dsh weir-gate"\n'
            f'  local_env="Environment=WEIR_LOCAL_GATE=/etc/weir/gate/agent.json"\n'
            f'  local_paths=" /var/lib/weir/gate /run/weir"\n'
            f'  local_after=" weir-helper.service"\n'
            f'fi\n'
            f'write_center_unit\n'
            f'write_dsh_unit\n'
            f'write_helper_unit\n'
            f'write_gate_unit\n'
            f'active=$(center_active_units)\n'
            f'printf "ACTIVE=%s\\n" "$active"\n'
        )
        env = dict(os.environ)
        env.pop("WEIR_DSH_NODE_HEAP_MB", None)
        env.pop("WEIR_ENABLE_DSH", None)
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
                helper = (self.units_dir / "weir-helper.service").read_text(encoding="utf-8")
                gate = (self.units_dir / "weir-gate.service").read_text(encoding="utf-8")
                dsh = (self.units_dir / "weir-dsh.service").read_text(encoding="utf-8")
                self.assertIn(f"Environment=GOMEMLIMIT={want_center}", center)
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
        self.assertNotIn("laya", active_line.lower())
        center = (self.units_dir / "weir-center.service").read_text(encoding="utf-8")
        self.assertNotIn("laya", center.lower())

    def test_optional_units_enabled_when_selected(self):
        res = self.render_units(4194304, extra_env={"WEIR_ENABLE_DSH": "1"})
        self.assertEqual(res.returncode, 0, res.stderr)
        active_line = [line for line in res.stdout.splitlines() if line.startswith("ACTIVE=")][0]
        self.assertIn("weir-dsh.service", active_line)
        self.assertNotIn("laya", active_line.lower())
        center = (self.units_dir / "weir-center.service").read_text(encoding="utf-8")
        self.assertNotIn("laya", center.lower())

    def test_rendered_units_and_plan_exclude_laya(self):
        res = self.render_units(4194304, extra_env={"WEIR_ENABLE_DSH": "1"})
        self.assertEqual(res.returncode, 0, res.stderr)
        for p in self.units_dir.iterdir():
            self.assertNotIn("laya", p.name.lower())
            self.assertNotIn("laya", p.read_text(encoding="utf-8").lower())
        # 提取 uninstall-plan 分支的真实 set_uninstall_plan 定义并执行检查
        src = self.install_sh.read_text(encoding="utf-8")
        lines = src.splitlines()
        start = next(i for i, l in enumerate(lines) if l.startswith("set_uninstall_plan()"))
        end = next(i for i in range(start + 1, len(lines)) if lines[i] == "}")
        plan_fn = "\n".join(lines[start:end + 1])
        for role in ("center", "gate", "standalone"):
            with self.subTest(role=role):
                driver = (
                    f'set -eu\n'
                    f'base=/opt/weir; etc=/etc/weir; lib=/var/lib/weir\n'
                    f'{plan_fn}\n'
                    f'set_uninstall_plan "{role}"\n'
                    f'printf "program=%s\\nservices=%s\\nlogs=%s\\n" "$plan_program" "$plan_services" "$plan_logs"\n'
                )
                plan_res = subprocess.run([sh_program(), "-c", driver], text=True, encoding="utf-8", capture_output=True)
                self.assertEqual(plan_res.returncode, 0, plan_res.stderr)
                self.assertNotIn("laya", plan_res.stdout.lower())
        # 检查 install.sh 源文本中的非清理部分（plan/units/Before=/recover.sh）不含 laya
        in_cleanup = False
        for lineno, line in enumerate(lines, 1):
            if line.startswith("cleanup_legacy_laya()"):
                in_cleanup = True
                continue
            if in_cleanup and line == "}":
                in_cleanup = False
                continue
            if in_cleanup or "cleanup_legacy_laya" in line:
                continue
            self.assertNotIn("laya", line.lower(), f"install.sh:{lineno} still references laya: {line}")

    def test_cleanup_legacy_laya_removes_units_and_dir_without_removing_containers(self):
        fake_bin = self.root / "bin"
        fake_bin.mkdir()
        sys_log = self.root / "systemctl.log"
        docker_log = self.root / "docker.log"
        systemctl = fake_bin / "systemctl"
        systemctl.write_text(
            f'#!/bin/sh\nprintf "%s\\n" "$*" >> "{sys_log.as_posix()}"\n',
            encoding="utf-8",
        )
        systemctl.chmod(0o755)
        docker = fake_bin / "docker"
        docker.write_text(
            f'#!/bin/sh\n'
            f'printf "%s\\n" "$*" >> "{docker_log.as_posix()}"\n'
            f'if [ "$1" = "ps" ]; then\n'
            f'  printf "weir-center-laya\\nother-app\\n"\n'
            f'fi\n',
            encoding="utf-8",
        )
        docker.chmod(0o755)
        base_dir = self.root / "opt-weir"
        center_laya = base_dir / "center-laya"
        center_laya.mkdir(parents=True)
        (center_laya / "runtime.json").write_text("{}", encoding="utf-8")
        helper_unit = self.units_dir / "weir-laya-helper.service"
        helper_unit.write_text("[Unit]\n", encoding="utf-8")
        driver = (
            f'set -eu\n'
            f'WEIR_INSTALL_LIB_ONLY=1\n'
            f'. "{self.install_sh.as_posix()}"\n'
            f'units_dir="{self.units_dir.as_posix()}"\n'
            f'base="{base_dir.as_posix()}"\n'
            f'cleanup_legacy_laya\n'
        )
        env = dict(os.environ)
        env["PATH"] = fake_bin.as_posix() + os.pathsep + env.get("PATH", "")
        res = subprocess.run([sh_program(), "-c", driver], env=env, text=True, encoding="utf-8", capture_output=True)
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertFalse(helper_unit.exists())
        self.assertFalse(center_laya.exists())
        sys_calls = sys_log.read_text(encoding="utf-8").splitlines()
        self.assertIn("disable --now weir-laya-helper.service", sys_calls)
        self.assertIn("daemon-reload", sys_calls)
        self.assertIn("weir-laya-helper.service", res.stdout)
        self.assertIn("center-laya", res.stdout)
        self.assertIn("docker rm -f weir-center-laya", res.stdout)
        self.assertIn("docker volume ls | grep laya", res.stdout)
        docker_calls = docker_log.read_text(encoding="utf-8").splitlines()
        self.assertEqual(docker_calls, ["ps -a --format {{.Names}}"])
        for call in docker_calls:
            parts = call.split()
            self.assertNotIn(parts[0], ("rm", "volume", "rmi", "stop", "kill"))

    def test_uninstall_calls_cleanup_legacy_laya(self):
        fake_bin = self.root / "bin-uninstall"
        fake_bin.mkdir()
        sys_log = self.root / "uninstall-systemctl.log"
        for name, body in (
            ("id", '#!/bin/sh\nprintf "0\\n"\n'),
            ("flock", '#!/bin/sh\nexit 0\n'),
            ("systemctl", f'#!/bin/sh\nprintf "%s\\n" "$*" >> "{sys_log.as_posix()}"\n'),
            ("docker", '#!/bin/sh\nif [ "$1" = "ps" ]; then printf "weir-laya\\n"; fi\n'),
        ):
            tool = fake_bin / name
            tool.write_text(body, encoding="utf-8", newline="\n")
            tool.chmod(0o755)
        base_dir = self.root / "opt-weir"
        etc_dir = self.root / "etc-weir"
        lib_dir = self.root / "var-lib-weir"
        for d in (base_dir / "center-laya", etc_dir, lib_dir):
            d.mkdir(parents=True)
        (etc_dir / "role").write_text("gate\n", encoding="utf-8", newline="\n")
        prepare_unit = self.units_dir / "weir-laya-prepare.service"
        prepare_unit.write_text("[Unit]\n", encoding="utf-8", newline="\n")
        helper_unit = self.units_dir / "weir-laya-helper.service"
        helper_unit.write_text("[Unit]\n", encoding="utf-8", newline="\n")
        src = self.install_sh.read_text(encoding="utf-8")
        patched = (
            src.replace("base=/opt/weir", f'base="{base_dir.as_posix()}"', 1)
            .replace("etc=/etc/weir", f'etc="{etc_dir.as_posix()}"', 1)
            .replace("lib=/var/lib/weir", f'lib="{lib_dir.as_posix()}"', 1)
            .replace("units_dir=/etc/systemd/system", f'units_dir="{self.units_dir.as_posix()}"', 1)
        )
        script = self.root / "install-uninstall-test.sh"
        script.write_text(patched, encoding="utf-8", newline="\n")
        driver = (
            f'bin="{fake_bin.as_posix()}"\n'
            'if command -v cygpath >/dev/null 2>&1; then bin=$(cygpath -u "$bin"); fi\n'
            f'PATH="$bin:$PATH" exec sh "{script.as_posix()}" uninstall --keep-data\n'
        )
        res = subprocess.run(
            [sh_program(), "-c", driver],
            text=True,
            encoding="utf-8",
            capture_output=True,
        )
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertFalse(prepare_unit.exists())
        self.assertFalse(helper_unit.exists())
        self.assertFalse((base_dir / "center-laya").exists())
        sys_calls = sys_log.read_text(encoding="utf-8").splitlines()
        self.assertIn("disable --now weir-laya-prepare.service", sys_calls)
        self.assertIn("disable --now weir-laya-helper.service", sys_calls)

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
