#!/usr/bin/env python3
"""Clone, patch, test, and build sing-box with Weir hot-user patches."""

from __future__ import annotations

import argparse
import json
import os
import re
import shutil
import stat
import subprocess
import sys
from pathlib import Path

PATCH_DIR = Path(__file__).resolve().parent
REPO_ROOT = PATCH_DIR.parent.parent
DEFAULT_WORK = REPO_ROOT / ".cache" / "sing-box-build"
DEFAULT_REPO_URL = "https://github.com/SagerNet/sing-box.git"
PATCHED_MARKER = ".weir-patched"
MOD_VERSION_MARKER = ".weir-mod-version"

MOD_SPECS = [
    ("github.com/sagernet/sing-quic", "sing-quic", "sing-quic.patch"),
    ("github.com/sagernet/sing-vmess", "sing-vmess", "sing-vmess.patch"),
]

SING_BOX_RACE_PACKAGES = [
    "./transport/trojan",
    "./experimental/v2rayapi",
    "./experimental/clashapi",
    "./protocol/trojan",
    "./protocol/vless",
    "./protocol/vmess",
    "./protocol/shadowsocks",
    "./protocol/hysteria2",
    "./protocol/tuic",
    "./protocol/anytls",
    "./protocol/shadowtls",
]

MOD_RACE_PACKAGES = {
    "sing-quic": ["./hysteria2", "./tuic"],
    "sing-vmess": ["./", "./vless"],
}


def fail(stage: str, message: str, code: int = 1) -> None:
    print(f"[build.py] FAILED stage={stage}: {message}", file=sys.stderr)
    sys.exit(code)


def run_cmd(
    stage: str,
    cmd: list[str],
    *,
    cwd: Path | None = None,
    env: dict[str, str] | None = None,
    capture: bool = False,
) -> subprocess.CompletedProcess[str]:
    try:
        proc = subprocess.run(
            cmd,
            cwd=str(cwd) if cwd else None,
            env=env,
            text=True,
            encoding="utf-8",
            errors="replace",
            capture_output=capture,
            check=False,
        )
    except OSError as exc:
        fail(stage, f"cannot execute {cmd!r}: {exc}")
    if proc.returncode != 0:
        detail = ""
        if capture:
            out = (proc.stdout or "").strip()
            err = (proc.stderr or "").strip()
            if out:
                detail += f"\n--- stdout ---\n{out}"
            if err:
                detail += f"\n--- stderr ---\n{err}"
        fail(stage, f"command exited {proc.returncode}: {' '.join(cmd)}{detail}", proc.returncode)
    return proc


def go_base_env() -> dict[str, str]:
    env = os.environ.copy()
    env.setdefault("GOMEMLIMIT", "8GiB")
    env.setdefault("GOTOOLCHAIN", "local")
    env["GOWORK"] = "off"
    return env


def parse_base_file(path: Path) -> dict[str, str]:
    if not path.is_file():
        fail("base", f"BASE file not found: {path}")
    values: dict[str, str] = {}
    for lineno, raw in enumerate(path.read_text(encoding="utf-8").splitlines(), start=1):
        line = raw.strip()
        if not line or line.startswith("#"):
            continue
        if "=" not in line:
            fail("base", f"invalid BASE line {lineno}: {raw}")
        key, val = line.split("=", 1)
        values[key.strip()] = val.strip()
    return values


def parse_gomod_require(go_mod_path: Path, module: str) -> str:
    text = go_mod_path.read_text(encoding="utf-8")
    pattern = re.compile(rf"^\s*{re.escape(module)}\s+(\S+)", re.MULTILINE)
    match = pattern.search(text)
    if not match:
        fail("gomod", f"module {module} not found in {go_mod_path}")
    return match.group(1)


def _clear_readonly(func, path: str, _exc_info) -> None:
    os.chmod(path, stat.S_IWRITE | stat.S_IREAD)
    func(path)


def remove_tree(path: Path) -> None:
    if not path.exists():
        return
    if sys.version_info >= (3, 12):
        shutil.rmtree(path, onexc=lambda func, p, _exc: _clear_readonly(func, p, _exc))
    else:
        shutil.rmtree(path, onerror=_clear_readonly)


def copy_writable_tree(src: Path, dst: Path) -> None:
    remove_tree(dst)
    dst.parent.mkdir(parents=True, exist_ok=True)
    shutil.copytree(src, dst, symlinks=False)
    for root, dirs, files in os.walk(dst):
        for name in dirs:
            p = Path(root) / name
            os.chmod(p, p.stat().st_mode | stat.S_IWUSR)
        for name in files:
            p = Path(root) / name
            os.chmod(p, p.stat().st_mode | stat.S_IWUSR)


def git_isolated_env(target_dir: Path) -> dict[str, str]:
    """Prevent git from walking above target_dir into an enclosing repository."""
    env = os.environ.copy()
    env["GIT_CEILING_DIRECTORIES"] = str(target_dir.resolve().parent)
    return env


def git_init_baseline(repo: Path) -> None:
    env = git_isolated_env(repo)
    run_cmd("git-init", ["git", "init", "-q"], cwd=repo, env=env, capture=True)
    run_cmd("git-config", ["git", "config", "core.autocrlf", "false"], cwd=repo, env=env, capture=True)
    exclude_path = repo / ".git" / "info" / "exclude"
    exclude_path.parent.mkdir(parents=True, exist_ok=True)
    exclude_path.write_text(f"{PATCHED_MARKER}\n", encoding="utf-8", newline="\n")
    run_cmd("git-add", ["git", "add", "-A"], cwd=repo, env=env, capture=True)
    run_cmd(
        "git-commit",
        [
            "git",
            "-c",
            "user.name=weir-build",
            "-c",
            "user.email=weir-build@localhost",
            "-c",
            "commit.gpgsign=false",
            "commit",
            "-q",
            "-m",
            "baseline",
        ],
        cwd=repo,
        env=env,
        capture=True,
    )


def git_is_clean(repo: Path) -> bool:
    proc = run_cmd("git-status", ["git", "status", "--porcelain"], cwd=repo, capture=True)
    return proc.stdout.strip() == ""


def git_reset_clean(repo: Path) -> None:
    run_cmd("git-reset", ["git", "checkout", "--", "."], cwd=repo)
    run_cmd("git-clean", ["git", "clean", "-fd"], cwd=repo)


def prepare_sing_box(work: Path, version: str, repo_url: str) -> Path:
    src_dir = work / "sing-box"
    expected_tag = f"v{version}"
    if not (src_dir / ".git").exists():
        if src_dir.exists():
            remove_tree(src_dir)
        work.mkdir(parents=True, exist_ok=True)
        print(f"[build.py] Cloning sing-box {expected_tag} into {src_dir}")
        run_cmd(
            "clone",
            [
                "git",
                "-c",
                "core.autocrlf=false",
                "clone",
                "--depth",
                "1",
                "--branch",
                expected_tag,
                repo_url,
                str(src_dir),
            ],
        )
        return src_dir

    tag_proc = subprocess.run(
        ["git", "describe", "--tags", "--exact-match", "HEAD"],
        cwd=str(src_dir),
        text=True,
        encoding="utf-8",
        errors="replace",
        capture_output=True,
        check=False,
    )
    actual_tag = tag_proc.stdout.strip() if tag_proc.returncode == 0 else ""
    if actual_tag != expected_tag:
        fail(
            "prepare-sing-box",
            f"{src_dir} is at tag {actual_tag or 'UNKNOWN'}, expected {expected_tag}",
        )

    marker = src_dir / PATCHED_MARKER
    if marker.exists():
        git_reset_clean(src_dir)
        marker.unlink(missing_ok=True)
    elif not git_is_clean(src_dir):
        fail(
            "prepare-sing-box",
            f"{src_dir} has uncommitted modifications without {PATCHED_MARKER}; pass a clean --work directory",
        )
    return src_dir


def download_mod_dir(module: str, mod_version: str, work: Path) -> Path:
    env = go_base_env()
    proc = run_cmd(
        "go-mod-download",
        ["go", "mod", "download", "-json", f"{module}@{mod_version}"],
        cwd=work / "sing-box",
        env=env,
        capture=True,
    )
    try:
        info = json.loads(proc.stdout)
    except json.JSONDecodeError as exc:
        fail("go-mod-download", f"invalid JSON for {module}@{mod_version}: {exc}")
    if info.get("Error"):
        fail("go-mod-download", f"{module}@{mod_version}: {info['Error']}")
    mod_dir = info.get("Dir")
    if not mod_dir or not Path(mod_dir).is_dir():
        fail("go-mod-download", f"missing Dir for {module}@{mod_version}: {proc.stdout}")
    return Path(mod_dir)


def prepare_mod(work: Path, module: str, dirname: str, mod_version: str) -> Path:
    mod_dir = work / "mods" / dirname
    ver_marker = mod_dir / MOD_VERSION_MARKER
    patched_marker = mod_dir / PATCHED_MARKER

    if (mod_dir / ".git").exists():
        have = ver_marker.read_text(encoding="utf-8").strip() if ver_marker.is_file() else ""
        if have != mod_version:
            fail("prepare-mod", f"{mod_dir} holds {module}@{have or 'unknown'}, go.mod requires {mod_version}; remove it or pass a fresh --work directory")
        if patched_marker.exists():
            git_reset_clean(mod_dir)
            patched_marker.unlink(missing_ok=True)
        elif not git_is_clean(mod_dir):
            fail(
                "prepare-mod",
                f"{mod_dir} has uncommitted modifications without {PATCHED_MARKER}; pass a clean --work directory",
            )
        return mod_dir

    # Without its own .git, git apply inside a repo workdir skips paths silently.
    cached_dir = download_mod_dir(module, mod_version, work)
    print(f"[build.py] Copying {module}@{mod_version} to {mod_dir}")
    copy_writable_tree(cached_dir, mod_dir)
    ver_marker.write_text(mod_version + "\n", encoding="utf-8")
    git_init_baseline(mod_dir)
    return mod_dir


def _fail_if_skipped_patch(stage: str, patch_path: Path, proc: subprocess.CompletedProcess[str]) -> None:
    combined = f"{proc.stdout or ''}\n{proc.stderr or ''}"
    if "Skipped patch" in combined:
        fail(stage, f"git apply skipped {patch_path.name}:\n{combined.strip()}")


def check_patch(target_dir: Path, patch_path: Path) -> None:
    if not patch_path.is_file():
        fail("patch-check", f"patch file not found: {patch_path}")
    proc = run_cmd(
        "patch-check",
        ["git", "apply", "--check", "--whitespace=error", str(patch_path)],
        cwd=target_dir,
        env=git_isolated_env(target_dir),
        capture=True,
    )
    _fail_if_skipped_patch("patch-check", patch_path, proc)
    print(f"[build.py] patch check OK: {patch_path.name} -> {target_dir}")


def apply_patch(target_dir: Path, patch_path: Path) -> None:
    proc = run_cmd(
        "patch-apply",
        ["git", "apply", "--whitespace=error", str(patch_path)],
        cwd=target_dir,
        env=git_isolated_env(target_dir),
        capture=True,
    )
    _fail_if_skipped_patch("patch-apply", patch_path, proc)
    (target_dir / PATCHED_MARKER).write_text(patch_path.name + "\n", encoding="utf-8")
    print(f"[build.py] patch applied: {patch_path.name} -> {target_dir}")


def apply_mod_replaces(sing_box_dir: Path) -> None:
    args = ["go", "mod", "edit"]
    for module, dirname, _ in MOD_SPECS:
        args.append(f"-replace={module}=../mods/{dirname}")
    run_cmd("go-mod-edit", args, cwd=sing_box_dir, env=go_base_env(), capture=True)


def run_race_tests(sing_box_dir: Path, work: Path) -> None:
    cc = os.environ.get("CC", "gcc")
    if shutil.which(cc) is None:
        fail(
            "test-race",
            f"CGO compiler {cc!r} not found in PATH; -race requires gcc/CGO (run on Linux/CI or inside a golang Docker container)",
            code=2,
        )
    env = go_base_env()
    env["CGO_ENABLED"] = "1"

    print("[build.py] Running go test -race in sing-box")
    run_cmd(
        "test-race-sing-box",
        ["go", "test", "-race", "-tags", "with_v2ray_api,with_clash_api", *SING_BOX_RACE_PACKAGES],
        cwd=sing_box_dir,
        env=env,
    )
    for _, dirname, _ in MOD_SPECS:
        pkgs = MOD_RACE_PACKAGES.get(dirname)
        if not pkgs:
            continue
        mod_dir = work / "mods" / dirname
        print(f"[build.py] Running go test -race in {dirname}")
        run_cmd(
            f"test-race-{dirname}",
            ["go", "test", "-race", *pkgs],
            cwd=mod_dir,
            env=env,
        )


def build_binaries(sing_box_dir: Path, out_dir: Path, version: str, arches: list[str]) -> None:
    default_tags_path = sing_box_dir / "release" / "DEFAULT_BUILD_TAGS_OTHERS"
    ldflags_path = sing_box_dir / "release" / "LDFLAGS"
    if not default_tags_path.is_file():
        fail("build", f"missing {default_tags_path}")
    if not ldflags_path.is_file():
        fail("build", f"missing {ldflags_path}")
    default_tags = default_tags_path.read_text(encoding="utf-8").strip()
    release_ldflags = ldflags_path.read_text(encoding="utf-8").strip()
    tags = f"{default_tags},with_v2ray_api"
    ldflags = f"-X 'github.com/sagernet/sing-box/constant.Version={version}' {release_ldflags} -s -w -buildid="

    for arch in arches:
        if arch not in {"amd64", "arm64"}:
            fail("build", f"unsupported arch: {arch}")
        dest = out_dir / f"sing-box-{version}-linux-{arch}" / "sing-box"
        dest.parent.mkdir(parents=True, exist_ok=True)
        env = go_base_env()
        env["CGO_ENABLED"] = "0"
        env["GOOS"] = "linux"
        env["GOARCH"] = arch
        print(f"[build.py] Building sing-box v{version} linux/{arch} -> {dest}")
        run_cmd(
            f"build-{arch}",
            ["go", "build", "-trimpath", "-tags", tags, "-ldflags", ldflags, "-o", str(dest), "./cmd/sing-box"],
            cwd=sing_box_dir,
            env=env,
        )
        size_mb = dest.stat().st_size / (1024 * 1024)
        print(f"[build.py] Built {dest} ({size_mb:.1f} MiB)")


def normalize_arches(raw_arches: list[str] | None) -> list[str]:
    if not raw_arches:
        return ["amd64"]
    result: list[str] = []
    for item in raw_arches:
        for part in item.split(","):
            arch = part.strip()
            if arch and arch not in result:
                result.append(arch)
    return result or ["amd64"]


def main() -> None:
    parser = argparse.ArgumentParser(description="Build patched sing-box with Weir hot-user API")
    parser.add_argument("--version", required=True, help="sing-box version without leading 'v', e.g. 1.14.11")
    parser.add_argument("--out", help="Output directory for built binaries")
    parser.add_argument("--arch", nargs="+", action="extend", help="Target arch(es): amd64, arm64")
    parser.add_argument("--work", default=str(DEFAULT_WORK), help="Working directory (default: .cache/sing-box-build)")
    parser.add_argument("--repo-url", default=DEFAULT_REPO_URL, help="sing-box git repository URL")
    parser.add_argument("--check-only", action="store_true", help="Only verify patches apply cleanly")
    parser.add_argument("--test-race", action="store_true", help="Run go test -race on patched packages")
    args = parser.parse_args()

    version = args.version.removeprefix("v").strip()
    if not version:
        fail("args", "--version must not be empty")
    if not args.check_only and not args.test_race and not args.out:
        fail("args", "--out is required unless --check-only or --test-race is specified")

    base = parse_base_file(PATCH_DIR / "BASE")
    base_sb = base.get("sing_box_version", "")
    if base_sb != version:
        fail("base", f"BASE targets sing-box {base_sb}, requested {version}")

    sing_box_patch = PATCH_DIR / f"sing-box-{version}.patch"
    work = Path(args.work).resolve()
    sing_box_dir = prepare_sing_box(work, version, args.repo_url)

    mod_dirs: dict[str, Path] = {}
    for module, dirname, patch_name in MOD_SPECS:
        locked_ver = parse_gomod_require(sing_box_dir / "go.mod", module)
        if module in base and base[module] != locked_ver:
            fail("base", f"BASE has {module}={base[module]}, go.mod requires {locked_ver}")
        mod_dirs[dirname] = prepare_mod(work, module, dirname, locked_ver)

    check_patch(sing_box_dir, sing_box_patch)
    for _, dirname, patch_name in MOD_SPECS:
        check_patch(mod_dirs[dirname], PATCH_DIR / patch_name)

    if args.check_only:
        print("[build.py] All patch checks passed.")
        return

    apply_patch(sing_box_dir, sing_box_patch)
    for _, dirname, patch_name in MOD_SPECS:
        apply_patch(mod_dirs[dirname], PATCH_DIR / patch_name)
    apply_mod_replaces(sing_box_dir)

    if args.test_race:
        run_race_tests(sing_box_dir, work)

    if args.out:
        arches = normalize_arches(args.arch)
        build_binaries(sing_box_dir, Path(args.out).resolve(), version, arches)


if __name__ == "__main__":
    main()
