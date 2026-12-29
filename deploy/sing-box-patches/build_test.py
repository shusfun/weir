#!/usr/bin/env python3
"""Unit tests for deploy/sing-box-patches/build.py (stdlib only, offline)."""

from __future__ import annotations

import contextlib
import io
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parent))
import build  # noqa: E402


def _git(cwd: Path, *args: str) -> subprocess.CompletedProcess[str]:
    proc = subprocess.run(
        ["git", *args],
        cwd=str(cwd),
        text=True,
        encoding="utf-8",
        errors="replace",
        capture_output=True,
        check=False,
    )
    if proc.returncode != 0:
        raise AssertionError(
            f"git {' '.join(args)} failed in {cwd} (exit {proc.returncode}):\n"
            f"stdout: {proc.stdout}\nstderr: {proc.stderr}"
        )
    return proc


def _init_outer_repo(outer: Path) -> None:
    _git(outer, "init", "-q")
    _git(outer, "config", "core.autocrlf", "false")
    (outer / "README.md").write_text("outer\n", encoding="utf-8", newline="\n")
    _git(outer, "add", "README.md")
    _git(
        outer,
        "-c",
        "user.name=test",
        "-c",
        "user.email=test@localhost",
        "-c",
        "commit.gpgsign=false",
        "commit",
        "-q",
        "-m",
        "init outer",
    )


def _minimal_patch(filename: str = "hello.txt", old: str = "old", new: str = "new") -> str:
    return (
        f"diff --git a/{filename} b/{filename}\n"
        f"--- a/{filename}\n"
        f"+++ b/{filename}\n"
        f"@@ -1,3 +1,3 @@\n"
        f" line1\n"
        f"-{old}\n"
        f"+{new}\n"
        f" line3\n"
    )


class BuildPatchTest(unittest.TestCase):
    def test_check_and_apply_patch_in_plain_subdir_inside_outer_git_repo(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            outer = Path(tmp) / "outer"
            outer.mkdir()
            _init_outer_repo(outer)

            sub = outer / "work" / "mods" / "fake-mod"
            sub.mkdir(parents=True)
            target = sub / "hello.txt"
            target.write_text("line1\nold\nline3\n", encoding="utf-8", newline="\n")

            patch_file = Path(tmp) / "fix.patch"
            patch_file.write_text(_minimal_patch(), encoding="utf-8", newline="\n")

            with contextlib.redirect_stdout(io.StringIO()):
                build.check_patch(sub, patch_file)
                build.apply_patch(sub, patch_file)

            self.assertEqual(
                target.read_text(encoding="utf-8"),
                "line1\nnew\nline3\n",
                "patch must actually modify file in plain subdir inside outer git repo",
            )
            self.assertTrue((sub / build.PATCHED_MARKER).is_file())

    def test_check_and_apply_patch_fail_when_git_reports_skipped_patch(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            target_dir = Path(tmp) / "mod"
            target_dir.mkdir()
            patch_file = Path(tmp) / "fix.patch"
            patch_file.write_text(_minimal_patch(), encoding="utf-8", newline="\n")

            for stream_name in ("stdout", "stderr"):
                with self.subTest(stream=stream_name):
                    fake_proc = subprocess.CompletedProcess(
                        args=["git", "apply"],
                        returncode=0,
                        stdout="Skipped patch 'hello.txt'.\n" if stream_name == "stdout" else "",
                        stderr="Skipped patch 'hello.txt'.\n" if stream_name == "stderr" else "",
                    )
                    with mock.patch.object(build, "run_cmd", return_value=fake_proc):
                        err_check = io.StringIO()
                        with contextlib.redirect_stderr(err_check):
                            with self.assertRaises(SystemExit) as ctx_check:
                                build.check_patch(target_dir, patch_file)
                        self.assertNotEqual(ctx_check.exception.code, 0)
                        self.assertIn("patch-check", err_check.getvalue())
                        self.assertIn("Skipped patch", err_check.getvalue())

                        err_apply = io.StringIO()
                        with contextlib.redirect_stderr(err_apply):
                            with self.assertRaises(SystemExit) as ctx_apply:
                                build.apply_patch(target_dir, patch_file)
                        self.assertNotEqual(ctx_apply.exception.code, 0)
                        self.assertIn("patch-apply", err_apply.getvalue())
                        self.assertIn("Skipped patch", err_apply.getvalue())
                        self.assertFalse((target_dir / build.PATCHED_MARKER).exists())

    def test_prepare_mod_initializes_standalone_git_repo_and_resets_cleanly(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            outer = Path(tmp) / "outer"
            outer.mkdir()
            _init_outer_repo(outer)

            work = outer / ".cache" / "work"
            cached = Path(tmp) / "cached-mod"
            cached.mkdir()
            (cached / "hello.txt").write_text("line1\nold\nline3\n", encoding="utf-8", newline="\n")

            patch_file = Path(tmp) / "fix.patch"
            patch_file.write_text(_minimal_patch(), encoding="utf-8", newline="\n")

            with mock.patch.object(build, "download_mod_dir", return_value=cached):
                with contextlib.redirect_stdout(io.StringIO()):
                    mod_dir = build.prepare_mod(work, "example.com/fake", "fake-mod", "v1.2.3")

            self.assertTrue((mod_dir / ".git").is_dir(), "copied module must have its own .git")
            self.assertEqual(
                (mod_dir / build.MOD_VERSION_MARKER).read_text(encoding="utf-8").strip(),
                "v1.2.3",
            )
            self.assertTrue(build.git_is_clean(mod_dir), "freshly prepared module must be clean")

            with contextlib.redirect_stdout(io.StringIO()):
                build.check_patch(mod_dir, patch_file)
                build.apply_patch(mod_dir, patch_file)
            self.assertEqual((mod_dir / "hello.txt").read_text(encoding="utf-8"), "line1\nnew\nline3\n")
            self.assertTrue((mod_dir / build.PATCHED_MARKER).is_file())

            with mock.patch.object(build, "download_mod_dir", side_effect=AssertionError("should reuse git repo")):
                with contextlib.redirect_stdout(io.StringIO()):
                    reused_dir = build.prepare_mod(work, "example.com/fake", "fake-mod", "v1.2.3")

            self.assertEqual(reused_dir, mod_dir)
            self.assertEqual((mod_dir / "hello.txt").read_text(encoding="utf-8"), "line1\nold\nline3\n")
            self.assertFalse((mod_dir / build.PATCHED_MARKER).exists())
            self.assertTrue(build.git_is_clean(mod_dir))


if __name__ == "__main__":
    unittest.main()
