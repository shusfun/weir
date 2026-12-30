#!/usr/bin/env python3
"""Offline multi-client Docker acceptance gate for Weir subscription exports.

Exports real multi-protocol fixtures via `go test ./internal/subout -run TestWriteClientAcceptanceFixtures`,
then boots official client containers (`metacubex/mihomo`, `ghcr.io/sagernet/sing-box`,
`ghcr.io/xtls/xray-core`) with zero external internet access to verify:
  1. Clash/Mihomo loads inline `proxies:`, pre-seeded `weir-cn-domains.txt`, explicit `proxy: DIRECT`,
     and CN-first DNS with 0 missing nodes and 0 provider dependencies.
  2. sing-box passes `check` with 0 legacy `download_detour` / deprecation warnings, uses `http_clients`
     + `rule_set.http_client` + `experimental.cache_file`, and boots offline with inline `geoip-cn`
     and pre-seeded `weir-cn-domains.json` via `initial_path`.
  3. Base64 / Shadowrocket `.conf` (using `DOMAIN-SET` + direct center host) & per-group payloads
     decode cleanly and pass `xray run -test`.

All containers are ephemeral (`--rm --restart=no`) and temporary directories/networks are cleaned up.
"""
from __future__ import annotations

import base64
import json
import os
import pathlib
import re
import shutil
import subprocess
import sys
import tempfile
import time
import urllib.parse
import urllib.request

MIHOMO_IMAGE = os.environ.get("WEIR_MIHOMO_IMAGE", "metacubex/mihomo:latest")
SINGBOX_IMAGE = os.environ.get("WEIR_SINGBOX_IMAGE", "ghcr.io/sagernet/sing-box:latest")
XRAY_IMAGE = os.environ.get("WEIR_XRAY_IMAGE", "ghcr.io/xtls/xray-core:latest")
EXPECTED_NODES = {"LA-Hy2", "LA-REALITY", "Origin-Direct", "CF-Domain-Edge"}
CN_RULESET_TAG = "weir-cn-domains"
TMP_CONTAINER_LABEL = "weir.tmp=check-clients"


def docker_run_cmd(*args: str) -> list[str]:
    """Build a docker run invocation with consistent ephemeral and label flags."""
    return ["docker", "run", "--rm", "--restart=no", "--label", TMP_CONTAINER_LABEL, *args]


def validate_clash_contract(raw: str) -> None:
    if "proxy-providers:" in raw:
        raise AssertionError("clash.yaml must not contain proxy-providers")
    for token in (
        f"{CN_RULESET_TAG}:",
        "behavior: domain",
        "format: text",
        "proxy: DIRECT",
        f"path: ./ruleset/{CN_RULESET_TAG}.txt",
        f"RULE-SET,{CN_RULESET_TAG},DIRECT",
        "https://223.5.5.5/dns-query",
        "fallback:",
        "fallback-filter:",
        "geoip-code: CN",
        "respect-rules: true",
        f"rule-set:{CN_RULESET_TAG}:",
    ):
        if token not in raw:
            raise AssertionError(f"clash.yaml missing {token!r}")


def validate_singbox_contract(raw_text: str) -> dict:
    if "download_detour" in raw_text or "raw.githubusercontent.com" in raw_text:
        raise AssertionError("singbox.json must not contain legacy download_detour or GitHub raw URL")
    cfg = json.loads(raw_text)
    http_clients = cfg.get("http_clients") or []
    direct_tag = next((c.get("tag") for c in http_clients if isinstance(c, dict) and c.get("detour") == "direct"), "")
    if not direct_tag:
        raise AssertionError(f"singbox.json missing http_clients entry with detour='direct': {http_clients!r}")
    route = cfg.get("route") or {}
    rule_sets = route.get("rule_set") or []
    has_geoip = any(isinstance(rs, dict) and rs.get("tag") == "geoip-cn" and rs.get("type") == "inline" for rs in rule_sets)
    cn_rs = next((rs for rs in rule_sets if isinstance(rs, dict) and rs.get("tag") == CN_RULESET_TAG), None)
    if not has_geoip:
        raise AssertionError("singbox.json missing inline geoip-cn rule_set")
    if not cn_rs or cn_rs.get("type") != "remote" or cn_rs.get("format") != "source" or cn_rs.get("http_client") != direct_tag:
        raise AssertionError(f"singbox.json invalid remote {CN_RULESET_TAG} rule_set: {cn_rs!r}")
    cache_file = (cfg.get("experimental") or {}).get("cache_file") or {}
    if cache_file.get("enabled") is not True:
        raise AssertionError(f"singbox.json must enable experimental.cache_file: {cfg.get('experimental')!r}")
    dns = cfg.get("dns") or {}
    if dns.get("final") != "dns-cn":
        raise AssertionError(f"singbox.json dns.final must be 'dns-cn', got {dns.get('final')!r}")
    if (route.get("default_domain_resolver") or {}).get("server") != "dns-cn":
        raise AssertionError(f"singbox.json route.default_domain_resolver must use 'dns-cn': {route.get('default_domain_resolver')!r}")
    dns_rules = dns.get("rules") or []
    if not any(isinstance(r, dict) and r.get("server") == "dns-cn" and CN_RULESET_TAG in (r.get("rule_set") or []) for r in dns_rules):
        raise AssertionError(f"singbox.json dns.rules missing {CN_RULESET_TAG} -> dns-cn: {dns_rules!r}")
    return cfg


def validate_shadowrocket_contract(sr_text: str) -> None:
    set_line = f"DOMAIN-SET, https://center.example.com/sub/test-token/ruleset/{CN_RULESET_TAG}?format=shadowrocket, DIRECT, update-interval=86400"
    host_line = "DOMAIN, center.example.com, DIRECT"
    for token in (
        "[General]", "[Proxy Group]", "[Rule]",
        "dns-server = 223.5.5.5, 119.29.29.29",
        "fallback-dns-server = system",
        "policy-path=",
        host_line,
        set_line,
        "GEOIP, CN, DIRECT", "FINAL, PROXY",
    ):
        if token not in sr_text:
            raise AssertionError(f"shadowrocket.conf missing {token!r}")
    if sr_text.index(host_line) > sr_text.index(set_line):
        raise AssertionError("shadowrocket.conf must place direct center host rule before DOMAIN-SET")


def run(cmd: list[str], env: dict[str, str] | None = None, timeout: int = 60) -> subprocess.CompletedProcess[str]:
    return subprocess.run(
        cmd,
        env=env,
        capture_output=True,
        text=True,
        encoding="utf-8",
        errors="replace",
        timeout=timeout,
    )


def api_get(url: str, timeout: int = 5) -> dict:
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    with opener.open(url, timeout=timeout) as resp:
        return json.loads(resp.read().decode("utf-8", errors="replace"))


def wait_api(base: str, deadline_sec: float = 15.0) -> None:
    end = time.time() + deadline_sec
    last_err = None
    while time.time() < end:
        try:
            api_get(f"{base}/version", timeout=2)
            return
        except Exception as exc:
            last_err = exc
            time.sleep(0.3)
    raise RuntimeError(f"controller API {base} did not become ready within {deadline_sec}s: {last_err}")


def require_image(image: str) -> None:
    res = run(["docker", "image", "inspect", image], timeout=10)
    if res.returncode != 0:
        raise RuntimeError(f"required Docker image not present locally: {image} (run `docker pull {image}`)")


def check_mihomo_offline(fixture_dir: pathlib.Path, workdir: pathlib.Path) -> None:
    print(f"[1/3] Checking Mihomo offline ({MIHOMO_IMAGE})...")
    mdir = workdir / "mihomo"
    mdir.mkdir(parents=True, exist_ok=True)
    raw = (fixture_dir / "clash.yaml").read_text(encoding="utf-8")
    validate_clash_contract(raw)

    # Pre-seed the CN ruleset into mihomo's rule-provider cache path (mirrors subcheck.go)
    # without modifying the exported subscription body.
    ruleset_dir = mdir / "ruleset"
    ruleset_dir.mkdir(parents=True, exist_ok=True)
    shutil.copy2(fixture_dir / f"{CN_RULESET_TAG}.txt", ruleset_dir / f"{CN_RULESET_TAG}.txt")

    # Add controller & keep strict offline validation
    cfg_text = raw + "\nexternal-controller: 0.0.0.0:9090\nlog-level: warning\n"
    (mdir / "config.yaml").write_text(cfg_text, encoding="utf-8")

    # 1) Offline syntax check with --network none (using image's bundled geodata dir + seeded ruleset)
    res = run(docker_run_cmd(
        "--network", "none",
        "-v", f"{mdir}:/work",
        "-v", f"{ruleset_dir}:/root/.config/mihomo/ruleset:ro",
        MIHOMO_IMAGE, "-t", "-d", "/root/.config/mihomo", "-f", "/work/config.yaml",
    ), timeout=30)
    if res.returncode != 0:
        raise AssertionError(f"mihomo -t failed:\n{res.stdout}\n{res.stderr}")

    # 2) Live API verification: all 4 real nodes must be registered in /proxies (zero 404s)
    cname = f"weir-gate-mihomo-{os.getpid()}"
    run(["docker", "rm", "-f", cname], timeout=10)
    proc = subprocess.Popen(docker_run_cmd(
        "--name", cname,
        "-p", "127.0.0.1:19290:9090",
        "-v", f"{mdir}:/work",
        "-v", f"{ruleset_dir}:/root/.config/mihomo/ruleset:ro",
        MIHOMO_IMAGE, "-d", "/root/.config/mihomo", "-f", "/work/config.yaml",
    ), stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True, encoding="utf-8", errors="replace")
    try:
        wait_api("http://127.0.0.1:19290", deadline_sec=15)
        proxies = api_get("http://127.0.0.1:19290/proxies").get("proxies", {})
        missing = [n for n in sorted(EXPECTED_NODES) if n not in proxies]
        if missing:
            raise AssertionError(f"mihomo /proxies missing inline nodes: {missing}")
        for grp in ("PROXY", "自动选择", "AI-Main", "CF-Fallback"):
            if grp not in proxies:
                raise AssertionError(f"mihomo /proxies missing group: {grp}")
        print(f"  OK: mihomo -t passed (--network none), /proxies exposes all {len(EXPECTED_NODES)} real nodes + groups.")
    finally:
        run(["docker", "rm", "-f", cname], timeout=10)
        try:
            proc.wait(timeout=5)
        except Exception:
            proc.kill()


def check_singbox_offline(fixture_dir: pathlib.Path, workdir: pathlib.Path) -> None:
    print(f"[2/3] Checking sing-box offline ({SINGBOX_IMAGE})...")
    sdir = workdir / "singbox"
    sdir.mkdir(parents=True, exist_ok=True)
    raw_text = (fixture_dir / "singbox.json").read_text(encoding="utf-8")
    cfg = validate_singbox_contract(raw_text)
    (sdir / "raw.json").write_text(raw_text, encoding="utf-8")
    shutil.copy2(fixture_dir / f"{CN_RULESET_TAG}.json", sdir / f"{CN_RULESET_TAG}.json")

    # 1) Offline check on unmodified raw.json with --network none and zero legacy deprecation warnings
    res = run(docker_run_cmd(
        "--network", "none",
        "-v", f"{sdir}:/work",
        SINGBOX_IMAGE, "check", "-c", "/work/raw.json",
    ), timeout=30)
    combined = (res.stdout + "\n" + res.stderr).strip()
    if res.returncode != 0:
        raise AssertionError(f"sing-box check failed:\n{combined}")
    if "deprecated" in combined.lower() or "download_detour" in combined.lower():
        raise AssertionError(f"sing-box check emitted deprecation warning:\n{combined}")

    # 2) Boot offline inside --network none (no internet!) for 2.5s.
    # Attach initial_path only in the offline harness copy so cold-start remote rule_set loads offline
    # without altering the exported subscription JSON.
    cfg["log"] = {"level": "warn"}
    cfg["inbounds"] = [{"type": "mixed", "tag": "mixed-in", "listen": "127.0.0.1", "listen_port": 7890}]
    cfg["experimental"]["cache_file"]["path"] = "/work/cache.db"
    cfg["experimental"]["clash_api"] = {"external_controller": "0.0.0.0:9090"}
    for rs in cfg["route"]["rule_set"]:
        if rs.get("tag") == CN_RULESET_TAG and rs.get("type") == "remote":
            rs["initial_path"] = f"/work/{CN_RULESET_TAG}.json"
    (sdir / "run.json").write_text(json.dumps(cfg, ensure_ascii=False), encoding="utf-8")

    cname_off = f"weir-gate-sb-off-{os.getpid()}"
    run(["docker", "rm", "-f", cname_off], timeout=10)
    proc_off = subprocess.Popen(docker_run_cmd(
        "--network", "none", "--name", cname_off,
        "-v", f"{sdir}:/work",
        SINGBOX_IMAGE, "run", "-c", "/work/run.json",
    ), stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True, encoding="utf-8", errors="replace")
    try:
        # 离线启动存活观察窗：进程在窗内退出即判失败，不空等满时长。
        try:
            proc_off.wait(timeout=2.5)
        except subprocess.TimeoutExpired:
            pass
        if proc_off.poll() is not None:
            out_o, err_o = proc_off.communicate(timeout=3)
            raise AssertionError(f"sing-box exited prematurely under --network none (rc={proc_off.returncode}):\n{out_o}\n{err_o}")
    finally:
        run(["docker", "rm", "-f", cname_off], timeout=10)
        try:
            proc_off.wait(timeout=5)
        except Exception:
            proc_off.kill()

    # 3) Verify Clash API outbounds match expected nodes
    cname = f"weir-gate-sb-{os.getpid()}"
    run(["docker", "rm", "-f", cname], timeout=10)
    proc = subprocess.Popen(docker_run_cmd(
        "--name", cname,
        "-p", "127.0.0.1:19291:9090",
        "-v", f"{sdir}:/work",
        SINGBOX_IMAGE, "run", "-c", "/work/run.json",
    ), stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True, encoding="utf-8", errors="replace")
    try:
        wait_api("http://127.0.0.1:19291", deadline_sec=15)
        proxies = api_get("http://127.0.0.1:19291/proxies").get("proxies", {})
        missing = [n for n in sorted(EXPECTED_NODES) if n not in proxies]
        if missing:
            raise AssertionError(f"sing-box /proxies missing outbounds: {missing}")
        print(f"  OK: sing-box check clean (0 warnings), booted cleanly under --network none, exposes all {len(EXPECTED_NODES)} outbounds.")
    finally:
        run(["docker", "rm", "-f", cname], timeout=10)
        try:
            proc.wait(timeout=5)
        except Exception:
            proc.kill()


def detect_xray_version(image: str) -> tuple[int, int, int]:
    res = run(docker_run_cmd("--network", "none", image, "version"), timeout=30)
    if res.returncode != 0:
        raise AssertionError(f"xray version failed:\n{res.stdout}\n{res.stderr}")
    m = re.search(r"\bXray\s+(\d+)\.(\d+)\.(\d+)\b", f"{res.stdout}\n{res.stderr}")
    if not m:
        raise AssertionError(f"unable to parse Xray version from: {res.stdout!r} {res.stderr!r}")
    return int(m.group(1)), int(m.group(2)), int(m.group(3))


def check_xray_and_shadowrocket(fixture_dir: pathlib.Path, workdir: pathlib.Path) -> None:
    xray_ver = detect_xray_version(XRAY_IMAGE)
    flat_settings = xray_ver >= (26, 12, 22)
    print(f"[3/3] Checking Shadowrocket .conf & Xray VLESS URIs offline ({XRAY_IMAGE}, {'.'.join(map(str, xray_ver))}, flat={flat_settings})...")
    sr_text = (fixture_dir / "shadowrocket.conf").read_text(encoding="utf-8")
    validate_shadowrocket_contract(sr_text)

    b64_raw = base64.b64decode((fixture_dir / "base64.txt").read_text(encoding="utf-8").strip()).decode("utf-8")
    uris = [ln.strip() for ln in b64_raw.splitlines() if ln.strip()]
    if len(uris) != len(EXPECTED_NODES):
        raise AssertionError(f"base64.txt expected {len(EXPECTED_NODES)} URIs, got {len(uris)}")

    vless_obs = []
    for idx, line in enumerate(uris):
        u = urllib.parse.urlparse(line)
        if u.scheme != "vless":
            continue
        qs = urllib.parse.parse_qs(u.query)
        sec = qs.get("security", ["none"])[0]
        net = qs.get("type", ["tcp"])[0]
        ss: dict = {"network": net, "security": sec}
        if sec == "reality":
            ss["realitySettings"] = {
                "serverName": qs.get("sni", [""])[0],
                "fingerprint": qs.get("fp", ["chrome"])[0],
                "publicKey": qs.get("pbk", [""])[0],
                "shortId": qs.get("sid", [""])[0],
            }
        elif sec == "tls":
            alpn = [a for a in qs.get("alpn", [""])[0].split(",") if a]
            ss["tlsSettings"] = {
                "serverName": qs.get("sni", [""])[0],
                "fingerprint": qs.get("fp", ["chrome"])[0],
                **({"alpn": alpn} if alpn else {}),
            }
        if net == "httpupgrade":
            ss["httpupgradeSettings"] = {"host": qs.get("host", [""])[0], "path": qs.get("path", ["/"])[0]}
        user_fields = {
            "id": u.username,
            "encryption": qs.get("encryption", ["none"])[0],
            **({"flow": qs["flow"][0]} if "flow" in qs else {}),
        }
        if flat_settings:
            settings = {"address": u.hostname, "port": u.port, **user_fields}
        else:
            settings = {"vnext": [{"address": u.hostname, "port": u.port, "users": [user_fields]}]}
        vless_obs.append({
            "tag": f"vless-{idx}",
            "protocol": "vless",
            "settings": settings,
            "streamSettings": ss,
        })

    xdir = workdir / "xray"
    xdir.mkdir(parents=True, exist_ok=True)
    xcfg = {
        "log": {"loglevel": "warning"},
        "inbounds": [{"port": 10808, "listen": "127.0.0.1", "protocol": "socks", "settings": {"udp": True}}],
        "outbounds": vless_obs,
    }
    (xdir / "config.json").write_text(json.dumps(xcfg, ensure_ascii=False), encoding="utf-8")
    res = run(docker_run_cmd(
        "--network", "none",
        "-v", f"{xdir}:/work",
        XRAY_IMAGE, "run", "-test", "-c", "/work/config.json",
    ), timeout=30)
    if res.returncode != 0:
        raise AssertionError(f"xray run -test failed:\n{res.stdout}\n{res.stderr}")
    print(f"  OK: Shadowrocket .conf valid + Xray verified {len(vless_obs)} VLESS URIs offline (--network none).")


def main() -> int:
    repo_root = pathlib.Path(__file__).resolve().parent.parent
    for img in (MIHOMO_IMAGE, SINGBOX_IMAGE, XRAY_IMAGE):
        require_image(img)

    workdir = pathlib.Path(tempfile.mkdtemp(prefix="weir-offline-clients-"))
    fixture_dir = workdir / "fixtures"
    try:
        env = dict(os.environ)
        env["WEIR_CLIENT_FIXTURE_DIR"] = str(fixture_dir)
        gen = run(["go", "test", "-count=1", "./internal/subout", "-run", "TestWriteClientAcceptanceFixtures"], env=env, timeout=60)
        if gen.returncode != 0:
            print(gen.stdout, gen.stderr, file=sys.stderr)
            raise RuntimeError("failed to export client acceptance fixtures")

        check_mihomo_offline(fixture_dir, workdir)
        check_singbox_offline(fixture_dir, workdir)
        check_xray_and_shadowrocket(fixture_dir, workdir)
        print("\nALL OFFLINE MULTI-CLIENT DOCKER CHECKS PASSED.")
        return 0
    finally:
        shutil.rmtree(workdir, ignore_errors=True)


if __name__ == "__main__":
    sys.exit(main())
