"""端到端测试：交叉编译 e2e 测试程序，在 debian 容器中用真实内核运行。

用法：
  python deploy/e2e.py [-run 正则]
  python deploy/e2e.py prepare-singbox [--version <BASE>] [--arch amd64] [--source auto|patched|weir|upstream] [--out DIR]
  python deploy/e2e.py prepare-singbox --source weir --out dist/cores/sing-box-<BASE>-upstream-stats
  python deploy/e2e.py prepare-mihomo [--version 1.19.33] [--arch amd64] [--out DIR]
需要 Docker 与 dist/cores 下的 Linux 版 Xray、mihomo 和带补丁的 sing-box；回退用例另需未打补丁的 sing-box。
sing-box 默认版本与补丁修订号从 deploy/sing-box-patches/BASE 读取，缺失或格式错误直接报错退出。
sing-box 夹具默认目录由 SINGBOX_DEFAULT_VERSION 推导，不能当成二进制实际版本；测试从二进制的 version 输出登记缓存。
"""
import argparse
import gzip
import hashlib
import io
import ipaddress
import json
import os
import pathlib
import re
import shutil
import subprocess
import sys
import tarfile
import tempfile
import urllib.error
import urllib.request
from urllib.parse import urlsplit
from scenario_run import ScenarioRun, matched_subtest

ROOT = pathlib.Path(__file__).resolve().parent.parent
OUT = ROOT / "dist" / "e2e"
XRAY = ROOT / "dist" / "cores" / "v26.3.27" / "xray"
SINGBOX_MAX_ARCHIVE_BYTES = 200 * 1024 * 1024
SINGBOX_VERSION_RE = re.compile(r"^\d+\.\d+\.\d+$")
SINGBOX_PATCH_REVISION_RE = re.compile(r"^(0|[1-9][0-9]*)$")
SINGBOX_HEX64_RE = re.compile(r"^[0-9a-f]{64}$")
SINGBOX_BASE_FILE = ROOT / "deploy" / "sing-box-patches" / "BASE"
SINGBOX_PATCH_SCRIPT = ROOT / "deploy" / "sing-box-patches" / "build.py"


def load_singbox_base(path=None):
    base_path = SINGBOX_BASE_FILE if path is None else pathlib.Path(path)
    if not base_path.is_file():
        raise FileNotFoundError(f"Missing sing-box patch baseline file: {base_path}")
    values = {}
    for lineno, raw in enumerate(base_path.read_text(encoding="utf-8").splitlines(), start=1):
        line = raw.split("#", 1)[0].strip()
        if not line:
            continue
        if "=" not in line:
            raise ValueError(f"Invalid line in {base_path}:{lineno}: expected key=value")
        key, value = (part.strip() for part in line.split("=", 1))
        if not key:
            raise ValueError(f"Empty key in {base_path}:{lineno}")
        if key in values:
            raise ValueError(f"Duplicate key {key!r} in {base_path}:{lineno}")
        values[key] = value
    version = values.get("sing_box_version", "")
    if not SINGBOX_VERSION_RE.fullmatch(version):
        raise ValueError(f"Invalid or missing sing_box_version in {base_path}: {version!r}")
    revision = values.get("patch_revision", "")
    if not SINGBOX_PATCH_REVISION_RE.fullmatch(revision):
        raise ValueError(f"Invalid or missing patch_revision in {base_path}: {revision!r}")
    return values


SINGBOX_BASE = load_singbox_base()
SINGBOX_DEFAULT_VERSION = SINGBOX_BASE["sing_box_version"]
SINGBOX_PATCH_REVISION = SINGBOX_BASE["patch_revision"]
SINGBOX_FIXTURE_DIR = ROOT / "dist" / "cores" / f"sing-box-{SINGBOX_DEFAULT_VERSION}-stats"
SINGBOX = SINGBOX_FIXTURE_DIR / "sing-box"  # 带 with_v2ray_api 与 Weir 热增删补丁的构建
SINGBOX_UNPATCHED_FIXTURE_DIR = ROOT / "dist" / "cores" / f"sing-box-{SINGBOX_DEFAULT_VERSION}-upstream-stats"
SINGBOX_UNPATCHED = SINGBOX_UNPATCHED_FIXTURE_DIR / "sing-box"  # 未打补丁的 sing-box（回退用例用）
# 实测与 Clash 订阅检查共用 mihomo，必须经过官方摘要校验。
MIHOMO_DEFAULT_VERSION = "1.19.33"
MIHOMO_FIXTURE_DIR = ROOT / "dist" / "cores" / "fetched" / "mihomo" / MIHOMO_DEFAULT_VERSION / "amd64"
MIHOMO = MIHOMO_FIXTURE_DIR / "mihomo"
GEOIP = pathlib.Path(os.environ.get("WEIR_E2E_GEOIP", str(ROOT / "dist" / "cores" / "Country.mmdb")))
IMAGE = os.environ.get("WEIR_E2E_IMAGE", "debian:bookworm-slim")


class ReleaseNotFoundError(FileNotFoundError):
    """GitHub Release tag does not exist."""


def fetch_github_bytes(url):
    parsed = urlsplit(url)
    if parsed.scheme != "https" or parsed.hostname not in ("api.github.com", "github.com", "objects.githubusercontent.com", "release-assets.githubusercontent.com"):
        raise ValueError("Unsupported GitHub URL: " + url)
    req = urllib.request.Request(url, headers={"User-Agent": "weir-e2e-fixture"})
    try:
        with urllib.request.urlopen(req, timeout=120) as response:
            data = response.read(SINGBOX_MAX_ARCHIVE_BYTES + 1)
    except urllib.error.HTTPError as exc:
        if exc.code == 404:
            raise ReleaseNotFoundError(url) from exc
        raise
    if len(data) > SINGBOX_MAX_ARCHIVE_BYTES:
        raise ValueError("Archive exceeds size limit: " + url)
    return data


def parse_checksums_sha256(text, asset_name):
    for raw in text.splitlines():
        line = raw.strip()
        if not line:
            continue
        parts = line.split(None, 1)
        if len(parts) != 2:
            continue
        digest, name = parts[0].lower(), parts[1].strip()
        if name.startswith("*"):
            name = name[1:]
        if name.startswith("./"):
            name = name[2:]
        if name == asset_name and SINGBOX_HEX64_RE.fullmatch(digest):
            return digest
    return ""


def extract_singbox_binary(archive_bytes, version, arch):
    expected_member = f"sing-box-{version}-linux-{arch}/sing-box"
    found = None
    with tarfile.open(fileobj=io.BytesIO(archive_bytes), mode="r:gz") as archive:
        for member in archive.getmembers():
            name = member.name
            if name.startswith("./"):
                name = name[2:]
            pure = pathlib.PurePosixPath(name)
            if pure.is_absolute() or ".." in pure.parts or any(c in name for c in ("\\", ":")):
                raise ValueError("Unsafe archive member: " + member.name)
            if member.isdir():
                continue
            if not member.isfile():
                raise ValueError("Unsafe archive member type: " + member.name)
            if name == expected_member:
                if found is not None:
                    raise ValueError("Duplicate sing-box binary in archive: " + name)
                stream = archive.extractfile(member)
                if stream is None:
                    raise ValueError("Unreadable sing-box binary in archive: " + name)
                found = stream.read(SINGBOX_MAX_ARCHIVE_BYTES + 1)
                if len(found) > SINGBOX_MAX_ARCHIVE_BYTES:
                    raise ValueError("Extracted sing-box binary exceeds size limit")
    if not found:
        raise ValueError("Archive missing expected regular file: " + expected_member)
    return found


def _resolve_singbox_release(version, source, download):
    candidates = []
    if source in ("auto", "weir"):
        candidates.append(("shusfun/weir", "sing-box-v" + version, True))
    if source in ("auto", "upstream"):
        candidates.append(("SagerNet/sing-box", "v" + version, False))
    last_missing = None
    for repo, tag, with_v2ray_api in candidates:
        api_url = f"https://api.github.com/repos/{repo}/releases/tags/{tag}"
        try:
            raw = download(api_url)
        except ReleaseNotFoundError as exc:
            last_missing = exc
            continue
        return repo, tag, with_v2ray_api, json.loads(raw.decode("utf-8"))
    if last_missing is not None:
        raise last_missing
    raise ValueError("No release source selected: " + source)


def _extract_asset_sha256(assets, asset_name, repo, tag, download):
    expected_sha = ""
    checksum_asset = assets.get("checksums.txt")
    if checksum_asset and checksum_asset.get("browser_download_url"):
        checksums_text = download(checksum_asset["browser_download_url"]).decode("utf-8")
        expected_sha = parse_checksums_sha256(checksums_text, asset_name)
    if not expected_sha:
        digest = str(assets[asset_name].get("digest", "")).strip().lower()
        if digest.startswith("sha256:"):
            candidate = digest.removeprefix("sha256:")
            if SINGBOX_HEX64_RE.fullmatch(candidate):
                expected_sha = candidate
    if not expected_sha:
        raise ValueError(f"Release {repo}@{tag} missing SHA-256 checksum/digest for {asset_name}")
    return expected_sha


def _install_binary(destination, binary_name, binary, manifest):
    destination.mkdir(parents=True, exist_ok=True)
    target = destination / binary_name
    tmp = destination / (binary_name + ".tmp")
    try:
        tmp.write_bytes(binary)
        tmp.chmod(0o755)
        tmp.replace(target)
    except BaseException:
        if tmp.exists():
            tmp.unlink()
        raise
    (destination / "sources.json").write_text(json.dumps(manifest, indent=2) + "\n", encoding="utf-8")
    return target


def _install_singbox_binary(destination, binary, manifest):
    return _install_binary(destination, "sing-box", binary, manifest)


def extract_mihomo_binary(archive_bytes, max_bytes=SINGBOX_MAX_ARCHIVE_BYTES):
    with gzip.GzipFile(fileobj=io.BytesIO(archive_bytes), mode="rb") as stream:
        binary = stream.read(max_bytes + 1)
    if not binary:
        raise ValueError("Extracted mihomo binary is empty")
    if len(binary) > max_bytes:
        raise ValueError("Extracted mihomo binary exceeds size limit")
    return binary


def prepare_mihomo(version=MIHOMO_DEFAULT_VERSION, destination=None, arch="amd64", download=fetch_github_bytes):
    if not SINGBOX_VERSION_RE.fullmatch(version):
        raise ValueError("Invalid mihomo version: " + version)
    if arch not in ("amd64", "arm64"):
        raise ValueError("Unsupported architecture: " + arch)
    if destination is None:
        destination = ROOT / "dist" / "cores" / "fetched" / "mihomo" / version / arch
    destination = pathlib.Path(destination)

    repo = "MetaCubeX/mihomo"
    tag = "v" + version
    api_url = f"https://api.github.com/repos/{repo}/releases/tags/{tag}"
    release = json.loads(download(api_url).decode("utf-8"))
    asset_name = f"mihomo-linux-{arch}-v{version}.gz"
    assets = {a.get("name"): a for a in release.get("assets", []) if isinstance(a, dict)}
    asset = assets.get(asset_name)
    if not asset or not asset.get("browser_download_url"):
        raise ValueError(f"Release {repo}@{tag} missing asset {asset_name}")

    expected_sha = _extract_asset_sha256(assets, asset_name, repo, tag, download)
    archive_url = asset["browser_download_url"]
    archive_bytes = download(archive_url)
    actual_sha = hashlib.sha256(archive_bytes).hexdigest()
    if actual_sha != expected_sha:
        raise ValueError(f"mihomo archive checksum mismatch for {asset_name}: got {actual_sha}, want {expected_sha}")

    binary = extract_mihomo_binary(archive_bytes)
    manifest = {
        "name": "mihomo",
        "version": version,
        "repo": repo,
        "tag": tag,
        "asset": asset_name,
        "url": archive_url,
        "archive_sha256": actual_sha,
        "binary_sha256": hashlib.sha256(binary).hexdigest(),
    }
    target = _install_binary(destination, "mihomo", binary, manifest)
    print(f"mihomo ready: {version} ({arch}) from {repo}@{tag} -> {target} (sha256={actual_sha[:16]}...)", flush=True)
    return manifest


def _prepare_singbox_patched(version, destination, arch, runner=subprocess.run):
    if not SINGBOX_PATCH_SCRIPT.is_file():
        raise FileNotFoundError(f"Missing sing-box patch build script: {SINGBOX_PATCH_SCRIPT}")
    if version != SINGBOX_DEFAULT_VERSION:
        raise ValueError(
            f"Patched sing-box build only supports BASE version {SINGBOX_DEFAULT_VERSION}, got {version}; "
            "rebase deploy/sing-box-patches/ and update BASE first"
        )
    if shutil.which("go") is None:
        raise RuntimeError("Go toolchain is required for --source patched")
    with tempfile.TemporaryDirectory(prefix="weir-singbox-patch-") as tmp_dir:
        tmp_out = pathlib.Path(tmp_dir)
        cmd = [sys.executable, str(SINGBOX_PATCH_SCRIPT), "--version", version, "--out", str(tmp_out), "--arch", arch]
        runner(cmd, check=True)
        built = tmp_out / f"sing-box-{version}-linux-{arch}" / "sing-box"
        if not built.is_file():
            raise FileNotFoundError(f"Patched build missing expected binary: {built}")
        binary = built.read_bytes()
    if not binary or len(binary) > SINGBOX_MAX_ARCHIVE_BYTES:
        raise ValueError(f"Patched sing-box binary size out of bounds: {len(binary)}")
    binary_sha = hashlib.sha256(binary).hexdigest()
    manifest = {
        "version": version,
        "arch": arch,
        "source": "patched",
        "patch_dir": "deploy/sing-box-patches",
        "patch_revision": SINGBOX_PATCH_REVISION,
        "with_v2ray_api": True,
        "weir_hot_users": True,
        "binary_sha256": binary_sha,
    }
    target = _install_singbox_binary(destination, binary, manifest)
    print(
        f"sing-box ready: {version} ({arch}) from deploy/sing-box-patches (r{SINGBOX_PATCH_REVISION}) "
        f"-> {target} (sha256={binary_sha[:16]}...)",
        flush=True,
    )
    return manifest


def prepare_singbox(version=SINGBOX_DEFAULT_VERSION, destination=None, arch="amd64", source="auto", download=fetch_github_bytes):
    if not SINGBOX_VERSION_RE.fullmatch(version):
        raise ValueError("Invalid sing-box version: " + version)
    if arch not in ("amd64", "arm64"):
        raise ValueError("Unsupported architecture: " + arch)
    if source not in ("auto", "patched", "weir", "upstream"):
        raise ValueError("Unsupported source: " + source)
    if destination is None:
        destination = SINGBOX_FIXTURE_DIR
    destination = pathlib.Path(destination)

    if source == "patched" or (source == "auto" and version == SINGBOX_DEFAULT_VERSION and shutil.which("go") is not None):
        return _prepare_singbox_patched(version, destination, arch)

    repo, tag, with_v2ray_api, release = _resolve_singbox_release(version, source, download)
    asset_name = f"sing-box-{version}-linux-{arch}.tar.gz"
    assets = {a.get("name"): a for a in release.get("assets", []) if isinstance(a, dict)}
    asset = assets.get(asset_name)
    if not asset or not asset.get("browser_download_url"):
        raise ValueError(f"Release {repo}@{tag} missing asset {asset_name}")

    expected_sha = _extract_asset_sha256(assets, asset_name, repo, tag, download)

    archive_url = asset["browser_download_url"]
    archive_bytes = download(archive_url)
    actual_sha = hashlib.sha256(archive_bytes).hexdigest()
    if actual_sha != expected_sha:
        raise ValueError(f"sing-box archive checksum mismatch for {asset_name}: got {actual_sha}, want {expected_sha}")

    binary = extract_singbox_binary(archive_bytes, version, arch)
    manifest = {
        "version": version,
        "arch": arch,
        "repo": repo,
        "tag": tag,
        "with_v2ray_api": with_v2ray_api,
        "asset": asset_name,
        "url": archive_url,
        "archive_sha256": actual_sha,
        "binary_sha256": hashlib.sha256(binary).hexdigest(),
    }
    target = _install_singbox_binary(destination, binary, manifest)
    if not with_v2ray_api:
        print(f"WARNING: {repo}@{tag} does not include with_v2ray_api (per-user traffic stats require shusfun/weir CI builds).", flush=True)
    print(f"sing-box ready: {version} ({arch}) from {repo}@{tag} -> {target} (sha256={actual_sha[:16]}...)", flush=True)
    return manifest


def _add_prepare_singbox_args(parser):
    parser.add_argument("--version", default=SINGBOX_DEFAULT_VERSION, help="sing-box version without leading v (default: %(default)s)")
    parser.add_argument("--arch", default="amd64", choices=("amd64", "arm64"), help="target Linux architecture (default: %(default)s)")
    parser.add_argument("--source", default="auto", choices=("auto", "patched", "weir", "upstream"),
                        help="auto prefers local patched build (when Go is available and version matches BASE), then shusfun/weir, then SagerNet/sing-box")
    parser.add_argument("--out", type=pathlib.Path, default=SINGBOX_FIXTURE_DIR, help="output directory (default: %(default)s)")


def _add_prepare_mihomo_args(parser):
    parser.add_argument("--version", default=MIHOMO_DEFAULT_VERSION, help="mihomo version without leading v (default: %(default)s)")
    parser.add_argument("--arch", default="amd64", choices=("amd64", "arm64"), help="target Linux architecture (default: %(default)s)")
    parser.add_argument("--out", type=pathlib.Path, default=None, help="output directory (default: dist/cores/fetched/mihomo/<version>/<arch>)")


def _add_run_args(parser):
    parser.add_argument("-run", "--run", "-test.run", dest="run_pattern", default=None,
                        metavar="REGEX", help="Go test regex passed to -test.run")


def build_cli_parser():
    parser = argparse.ArgumentParser(
        prog="deploy/e2e.py",
        description=__doc__.strip(),
        formatter_class=argparse.RawDescriptionHelpFormatter,
        allow_abbrev=False,
    )
    _add_run_args(parser)
    subparsers = parser.add_subparsers(dest="command")
    prep = subparsers.add_parser(
        "prepare-singbox",
        description="Download and SHA-256 verify a Linux sing-box binary for e2e tests.",
        help="Download and SHA-256 verify a Linux sing-box binary for e2e tests.",
    )
    _add_prepare_singbox_args(prep)
    prep_mihomo = subparsers.add_parser(
        "prepare-mihomo",
        description="Download and SHA-256 verify a Linux mihomo binary for e2e and center tests.",
        help="Download and SHA-256 verify a Linux mihomo binary for e2e and center tests.",
    )
    _add_prepare_mihomo_args(prep_mihomo)
    return parser


def parse_run_args(argv):
    parser = argparse.ArgumentParser(prog="deploy/e2e.py", add_help=False, allow_abbrev=False)
    _add_run_args(parser)
    known, extra = parser.parse_known_args(argv)
    args = ["-test.v"]
    pattern = "." if known.run_pattern is None else known.run_pattern
    args += extra
    return pattern, args


def prepare_singbox_cli(argv):
    parser = argparse.ArgumentParser(prog="deploy/e2e.py prepare-singbox",
                                     description="Download and SHA-256 verify a Linux sing-box binary for e2e tests.")
    _add_prepare_singbox_args(parser)
    args = parser.parse_args(argv)
    prepare_singbox(args.version, args.out, arch=args.arch, source=args.source)
    return 0
def prepare_mihomo_cli(argv):
    parser = argparse.ArgumentParser(prog="deploy/e2e.py prepare-mihomo",
                                     description="Download and SHA-256 verify a Linux mihomo binary for e2e and center tests.")
    _add_prepare_mihomo_args(parser)
    args = parser.parse_args(argv)
    prepare_mihomo(args.version, args.out, arch=args.arch)
    return 0


def ca_bundle():
    raw = os.environ.get("WEIR_E2E_CA_BUNDLE")
    if raw:
        return pathlib.Path(raw)
    for candidate in ("/etc/ssl/cert.pem", r"C:\Program Files\Git\mingw64\etc\ssl\certs\ca-bundle.crt"):
        path = pathlib.Path(candidate)
        if path.is_file():
            return path
    return pathlib.Path("/etc/ssl/cert.pem")


CA_BUNDLE = ca_bundle()


def test_timeout(name):
    default = "80m" if name == "TestCertRenewalRealKernels" else "15m"
    if name == "TestNodeTestBrowserFixture" and os.environ.get("WEIR_E2E_NODE_BROWSER") == "1":
        seconds = int(os.environ.get("WEIR_E2E_BROWSER_SECONDS", "900"))
        if not 1 <= seconds <= 3600:
            raise ValueError("WEIR_E2E_BROWSER_SECONDS must be between 1 and 3600")
        # Leave time to set up and clean up around the interactive interval.
        default = str(seconds + 300) + "s"
    return os.environ.get("WEIR_E2E_TIMEOUT", default)


def browser_tls_mount():
    value = os.environ.get("WEIR_E2E_BROWSER_TLS_DIR")
    if not value:
        return []
    directory = pathlib.Path(value).resolve(strict=True)
    if not directory.is_dir():
        raise ValueError("WEIR_E2E_BROWSER_TLS_DIR must be a directory")
    # Mount only these files: a reused CA's signing key must stay on the host.
    mounts = []
    for name in ("ca.pem", "server.pem", "server.key"):
        path = directory / name
        if not path.is_file():
            raise ValueError("Browser TLS fixture missing " + name)
        mounts += ["-v", f"{path}:/browser-tls/{name}:ro"]
    return [*mounts, "-e", "WEIR_E2E_BROWSER_TLS_DIR=/browser-tls"]


def browser_requirements():
    scenario = os.environ.get("WEIR_E2E_BROWSER_SCENARIO", "full")
    if scenario == "exits":
        return ["exit-admin", "exit-user", "exit-probe", "exit-errors", "exit-permissions", "exit-layout", "exit-cleanup"]
    if scenario != "full":
        raise ValueError("Unknown browser scenario: " + scenario)
    return ["https", "webrtc", "webtransport", "source-grant", "chain-subscription", "restore", "settings", "unauthorized"]


def main(argv, run):
    network = os.environ.get("WEIR_E2E_NETWORK", "")
    owned_network = ""
    if os.environ.get("WEIR_E2E_NODE_BROWSER") == "1" and not network:
        subnet = ipaddress.ip_network(os.environ.get("WEIR_E2E_BROWSER_SUBNET", "192.0.2.0/24"))
        documentation = [ipaddress.ip_network(value) for value in ("192.0.2.0/24", "198.51.100.0/24", "203.0.113.0/24")]
        if not isinstance(subnet, ipaddress.IPv4Network) or subnet.prefixlen > 28 or not any(subnet.subnet_of(block) for block in documentation):
            raise ValueError("WEIR_E2E_BROWSER_SUBNET must be a TEST-NET IPv4 subnet with at least 16 addresses")
        network = "weir-browser-" + run.id
        run.run("browser-network-prepare", ["docker", "network", "create", "--label", "weir.scenario=" + run.id,
                                           "--subnet", str(subnet), network], check=True,
                recovery="Check Docker network overlap; choose a free TEST-NET subnet with WEIR_E2E_BROWSER_SUBNET or explicitly supply WEIR_E2E_NETWORK. See docs/implementation.html#certificate")
        owned_network = network
    try:
        return run_scenarios(argv, run, network)
    finally:
        if owned_network:
            run.run("browser-network-cleanup", ["docker", "network", "rm", owned_network], check=True,
                    recovery="Stop only this run's weir-e2e container if it survived interruption, then remove the network named in this step")


def run_scenarios(argv, run, network):
    for f in (XRAY, SINGBOX, MIHOMO):
        run.require(f.name + " fixture", f.is_file(), "Install the checksum-verified Linux binary at the path declared in deploy/e2e.py")
        if not f.is_file():
            print(f"E2E fixture missing: {f}; see docs/implementation.html#environment", flush=True)
            return
    binaries = run.path / "bin"
    binaries.mkdir()
    image = IMAGE
    firewall = os.environ.get("WEIR_E2E_FIREWALL", "")
    if firewall:
        if firewall not in ("ufw", "firewalld", "iptables"):
            raise ValueError("WEIR_E2E_FIREWALL must be ufw, firewalld or iptables")
        image = "weir-firewall-e2e:" + firewall
        build = ["docker", "build"]
        if os.environ.get("WEIR_E2E_BUILDER"):
            build += ["--builder", os.environ["WEIR_E2E_BUILDER"], "--load"]
        for arg in ("DEBIAN_MIRROR", "DEBIAN_SECURITY_MIRROR"):
            value = os.environ.get("WEIR_E2E_" + arg)
            if value:
                parsed = urlsplit(value)
                if parsed.scheme not in ("http", "https") or not parsed.hostname or parsed.username or parsed.password or any(c in value for c in "\n\r|\"$"):
                    raise ValueError("Invalid " + arg)
                build += ["--build-arg", arg + "=" + value]
        run.run("firewall-image", [*build, "--build-arg", "FIREWALL_TOOL=" + firewall,
                                  "-f", str(ROOT / "deploy/firewall.Dockerfile"), "-t", image, str(ROOT / "deploy")], check=True,
                timeout=900, recovery="Follow docs/implementation.html#recovery: check base-image access separately from APT DNS, set the documented WEIR_E2E_DEBIAN_* mirror variables and a working WEIR_E2E_BUILDER, then rerun the same firewall scenario with signature verification enabled")
    env = dict(os.environ, GOOS="linux", GOARCH="amd64", CGO_ENABLED="0")
    flags = "-X github.com/shusfun/weir/internal/buildinfo.Revision=" + run.before["commit"] + "-" + run.before["worktree_sha256"][:12]
    run.run("build-tests", ["go", "test", "-c", "-tags", "e2e", "-ldflags", flags, "-o", str(binaries / "e2e.test"), "./internal/e2e"], cwd=ROOT, env=env, check=True)
    # 单机合并为一个进程的验收要用真实的 weir 程序（中心 + 本机 Gate + 辅助程序）。
    run.run("build-program", ["go", "build", "-ldflags", flags, "-o", str(binaries / "weir"), "./apps/weir"], cwd=ROOT, env=env, check=True)
    # 测试程序只认 -test.run；文档与习惯写的 -run 在这里经 argparse 统一解析。
    pattern, args = parse_run_args(argv)
    top, separator, children = pattern.partition("/")
    # 宿主机若把外网域名解析成假 IP，容器会继承它，REALITY 目标在内核里解析失败。测试用公网 DNS。
    cmd = ["docker", "run", "--rm", "--name", "weir-e2e-" + run.id, "--label", "weir.scenario=" + run.id, "--cap-add", "NET_ADMIN", "--cap-add", "NET_RAW",
           "-v", f"{binaries}:/t:ro", "-v", f"{XRAY}:/cores/xray:ro", "-v", f"{SINGBOX}:/cores/sing-box:ro",
           "-e", "WEIR_E2E_XRAY=/cores/xray", "-e", "WEIR_E2E_SINGBOX=/cores/sing-box", "-e", "WEIR_E2E_BINARY=/t/weir"]
    for dns in os.environ.get("WEIR_E2E_DNS", "1.1.1.1,8.8.8.8").split(","):
        cmd += ["--dns", dns.strip()]
    if os.environ.get("WEIR_E2E_NODE_BROWSER") == "1":
        cmd += browser_tls_mount()
        browser_port = int(os.environ.get("WEIR_E2E_BROWSER_PORT", "22342"))
        if not 1024 <= browser_port <= 65535 or browser_port in (22340, 22341, 22443, 22444):
            raise ValueError("WEIR_E2E_BROWSER_PORT must be an isolated port (default 22342)")
        browser_dir = OUT / ("browser-" + run.id)
        browser_dir.mkdir()
        console = run.path / "console"
        shutil.copytree(ROOT / "apps/weir/static", console)
        cmd += ["-p", f"127.0.0.1:{browser_port}:19810", "-v", f"{console}:/console:ro",
                "-p", "127.0.0.1:22443:22443/tcp", "-p", "127.0.0.1:22443:22443/udp", "-p", "127.0.0.1:22444:22444/udp",
                "-v", f"{browser_dir}:/browser", "-e", "WEIR_E2E_BROWSER_DIR=/browser", "-e", "WEIR_E2E_RUN_ID=" + run.id,
                "-e", "WEIR_E2E_NODE_BROWSER=1", "-e", f"WEIR_E2E_BROWSER_ORIGIN=http://127.0.0.1:{browser_port}", "-e", "WEIR_E2E_CONSOLE=/console",
                "-e", "WEIR_E2E_BROWSER_SECONDS=" + os.environ.get("WEIR_E2E_BROWSER_SECONDS", "900")]
    if firewall:
        cmd += ["-e", "WEIR_E2E_FIREWALL=" + firewall]
    if network:
        cmd += ["--network", network, "-e", "WEIR_E2E_PUBLIC_NETWORK=1"]
    if os.environ.get("WEIR_E2E_SUBSCRIPTION_DIR"):
        fixture = pathlib.Path(os.environ["WEIR_E2E_SUBSCRIPTION_DIR"]).resolve(strict=True)
        cmd += ["-v", f"{fixture}:/subscription", "-e", "WEIR_E2E_SUBSCRIPTION_DIR=/subscription",
                "-e", "WEIR_E2E_PROBE_URL=" + os.environ.get("WEIR_E2E_PROBE_URL", "")]
    if os.environ.get("WEIR_E2E_PROTOCOL_FIXTURES"):
        fixture = pathlib.Path(os.environ["WEIR_E2E_PROTOCOL_FIXTURES"]).resolve(strict=True)
        cmd += ["-v", f"{fixture}:/protocols:ro", "-e", "WEIR_E2E_PROTOCOL_FIXTURES=/protocols"]
        for path in sorted(fixture.rglob('*')):
            if path.is_file():
                run.artifact('protocols/' + path.relative_to(fixture).as_posix(), path)
    if SINGBOX_UNPATCHED.is_file():
        cmd += ["-v", f"{SINGBOX_UNPATCHED}:/cores/sing-box-unpatched:ro", "-e", "WEIR_E2E_SINGBOX_UNPATCHED=/cores/sing-box-unpatched"]
    if MIHOMO.is_file():
        cmd += ["-v", f"{MIHOMO}:/cores/mihomo:ro", "-e", "WEIR_E2E_MIHOMO=/cores/mihomo"]
    if GEOIP.is_file():
        cmd += ["-v", f"{GEOIP}:/cores/Country.mmdb:ro", "-e", "WEIR_E2E_GEOIP=/cores/Country.mmdb"]
    # 精简镜像没有 CA 证书库（安装器会补装）；Gate 实测 REALITY 目标等访问外网的测试借用本机的证书库，只读。
    if CA_BUNDLE.is_file():
        cmd += ["-v", f"{CA_BUNDLE}:/etc/ssl/certs/ca-certificates.crt:ro", "-e", "SSL_CERT_FILE=/etc/ssl/certs/ca-certificates.crt"]
    cmd += [image, "/t/e2e.test"]
    for name, path, mounted, arg in (("xray", XRAY, "/cores/xray", "version"),
                                     ("sing-box", SINGBOX, "/cores/sing-box", "version"),
                                     ("mihomo", MIHOMO, "/cores/mihomo", "-v")):
        step = name + "-version"
        run.run(step, [*cmd[:-1], mounted, arg], check=True)
        run.artifact(name, path, step)
    if SINGBOX_UNPATCHED.is_file():
        step = "sing-box-unpatched-version"
        run.run(step, [*cmd[:-1], "/cores/sing-box-unpatched", "version"], check=True)
        run.artifact("sing-box-unpatched", SINGBOX_UNPATCHED, step)
    run.artifact("weir", binaries / "weir", "build-program")
    run.artifact("e2e.test", binaries / "e2e.test", "build-tests")
    # 系统根证书池会在进程内缓存；各用例的临时 CA、DNS 与网络状态必须隔离。
    listed = run.run("list", [*cmd, "-test.list", top], text=True, encoding="utf-8", check=True)
    names = [line.strip() for line in listed.stdout.splitlines() if line.startswith("Test")]
    if not names:
        print(f"no tests matched {pattern}", file=sys.stderr)
        raise ValueError(f"no tests matched {pattern}")
    failed = []
    for name in names:
        selected = "^" + name + "$" + ("/" + children if separator else "")
        # Xray 会在一小时周期内重载证书；其他流程保持较短的独立超时。
        timeout = test_timeout(name)
        print(f"\n=== isolated {name} (timeout {timeout}) ===", flush=True)
        result = run.run(name, [*cmd, "-test.timeout", timeout, *args, "-test.run", selected], required_tests=[name],
                         recovery="Resolve the failure in this step's log and rerun deploy/e2e.py -run " + selected +
                         "; preserve the declared fixture environment. Snell/SSR requires the protocol runtime documented at docs/implementation.html#protocol-fixtures")
        if separator:
            matched = matched_subtest(name, children, run.steps[-1]['tests']['passed'])
            run.require(name + ' subtest selection', matched,
                        'Correct the subtest selector or prepare its fixture and rerun: ' + selected, kind='test')
        if result.returncode:
            failed.append(name)
    if os.environ.get("WEIR_E2E_NODE_BROWSER") == "1":
        receipt = browser_dir / "result.json"
        result = json.loads(receipt.read_text(encoding="utf-8")) if receipt.is_file() else {}
        required = browser_requirements()
        checks = result.get("checks", {})
        valid_receipt = result.get("run_id") == run.id and isinstance(checks, dict)
        for name in required:
            run.require("browser interaction: " + name, valid_receipt and checks.get(name) == "passed",
                        "Run the " + name + " browser interaction against this fixture and retain assertions with its run ID; restart the fixture if expired. See docs/implementation.html#certificate", kind="interaction")
    if failed:
        print("failed: " + ", ".join(failed), file=sys.stderr)
    return int(bool(failed))


def cli_main(argv=None):
    raw_argv = list(sys.argv[1:] if argv is None else argv)
    parser = build_cli_parser()
    known, extra = parser.parse_known_args(raw_argv)
    if known.command == "prepare-singbox":
        # Unknown flags under prepare-singbox must fail loudly instead of being ignored.
        parser.parse_args(raw_argv)
        prepare_singbox(known.version, known.out, arch=known.arch, source=known.source)
        return 0
    if known.command == "prepare-mihomo":
        # Unknown flags under prepare-mihomo must fail loudly instead of being ignored.
        parser.parse_args(raw_argv)
        prepare_mihomo(known.version, known.out, arch=known.arch)
        return 0
    forward = []
    if known.run_pattern is not None:
        forward += ["-run", known.run_pattern]
    forward += extra
    with ScenarioRun(ROOT, OUT / "runs") as run:
        result = main(forward, run)
    return result or run.exit_code


if __name__ == "__main__":
    sys.exit(cli_main())
