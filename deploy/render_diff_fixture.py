"""Isolated container runner that renders subscriptions from old and new center binaries."""
from __future__ import annotations

import argparse
from contextlib import ExitStack
import json
import os
import pathlib
import secrets
import shutil
import socket
import subprocess
import time
from urllib.error import HTTPError, URLError
from urllib.request import Request, build_opener

from render_diff import EXPECTED_TARGETS, parse_targets


def render_fixture_main(argv):
    from check_upgrade import CenterFixture

    parser = argparse.ArgumentParser(prog="check_upgrade.py --render-fixture")
    parser.add_argument("--links-json", type=pathlib.Path, required=True)
    parser.add_argument("--pg-host", default="postgres")
    parser.add_argument("--redis-old", default="redis-old:6379")
    parser.add_argument("--redis-new", default="redis-new:6379")
    parser.add_argument("--targets", default=",".join(EXPECTED_TARGETS))
    parser.add_argument("--request-host", default="")
    args = parser.parse_args(argv)
    targets = parse_targets(args.targets)
    password = os.environ["WEIR_UPGRADE_FIXTURE_PASSWORD"]
    work = pathlib.Path("/work")
    raw_dir = work / "raw"
    raw_dir.mkdir(parents=True, exist_ok=True)
    links = json.loads(args.links_json.read_text(encoding="utf-8"))
    metrics = {}

    def make_cfg(side, listen, db_name, redis_addr):
        cfg_path = work / f"center-{side}.json"
        data_dir = work / f"data-{side}"
        data_dir.mkdir(parents=True, exist_ok=True)
        cfg = {
            "listen": listen,
            "installed": True,
            "data_dir": str(data_dir),
            "encryption_key": secrets.token_hex(32),
            "gate_updates_paused": True,
            "store": {
                "driver": "postgres",
                "postgres": {
                    "host": args.pg_host,
                    "port": 5432,
                    "user": "weir",
                    "password": password,
                    "database": db_name,
                    "ssl_mode": "disable",
                },
                "redis": {
                    "address": redis_addr,
                    "username": "default",
                    "password": password,
                },
            },
        }
        cfg_path.write_text(json.dumps(cfg), encoding="utf-8")
        return cfg_path

    def stage_bin(name):
        dst = pathlib.Path("/tmp") / name
        shutil.copyfile(pathlib.Path("/inputs") / name, dst)
        dst.chmod(0o700)
        return dst

    def wait_health(proc, origin, timeout_sec=120):
        t0 = time.monotonic()
        deadline = t0 + timeout_sec
        while time.monotonic() < deadline:
            if proc.poll() is not None:
                raise RuntimeError(f"center exited early rc={proc.returncode}")
            try:
                req = Request(origin + "/healthz")
                with build_opener().open(req, timeout=5) as resp:
                    if resp.status == 200:
                        data = json.loads(resp.read())
                        if data.get("status") == "ok":
                            return round((time.monotonic() - t0) * 1000, 1)
            except (URLError, TimeoutError, OSError, ValueError):
                pass
            time.sleep(0.2)
        raise TimeoutError(f"center at {origin} did not become healthy within {timeout_sec}s")

    old_bin = stage_bin("released")
    new_bin = stage_bin("candidate")
    old_cfg = make_cfg("old", "127.0.0.1:18080", "weir_old", args.redis_old)
    new_cfg = make_cfg("new", "127.0.0.1:18081", "weir_new", args.redis_new)

    # Mandatory fail-closed egress check BEFORE launching either center process.
    egress_probe = {}
    for label, kind, target in (
        ("https_telegram", "url", "https://api.telegram.org"),
        ("https_cloudflare", "url", "https://api.cloudflare.com"),
        ("tcp_1_1_1_1_443", "tcp", ("1.1.1.1", 443)),
    ):
        try:
            if kind == "url":
                with build_opener().open(Request(target), timeout=3) as resp:
                    raise RuntimeError(f"EGRESS NOT BLOCKED: {label} returned HTTP {resp.status}")
            else:
                with socket.create_connection(target, timeout=3):
                    raise RuntimeError(f"EGRESS NOT BLOCKED: {label} connected")
        except RuntimeError:
            raise
        except Exception as exc:
            egress_probe[label] = {"blocked": True, "error": f"{type(exc).__name__}: {exc}"}
            print(f"[egress-check] {label} blocked: {type(exc).__name__}: {exc}", flush=True)
    metrics["egress_probe"] = egress_probe

    with ExitStack() as stack:
        for side, binary, cfg_path, origin in (
            ("old", old_bin, old_cfg, "http://127.0.0.1:18080"),
            ("new", new_bin, new_cfg, "http://127.0.0.1:18081"),
        ):
            ver = subprocess.check_output([str(binary), "center", "--version"], text=True, timeout=15).strip()
            log_path = work / f"center-{side}.log"
            log_file = stack.enter_context(log_path.open("wb"))
            t_start = time.monotonic()
            proc = subprocess.Popen(
                [str(binary), "center", "--serve", "--listen", origin.removeprefix("http://"), "--config", str(cfg_path)],
                stdout=log_file,
                stderr=log_file,
            )
            stack.callback(CenterFixture(work, "postgres", side).stop, proc)
            ready_ms = wait_health(proc, origin, timeout_sec=180)
            metrics[side] = {
                "version": ver,
                "ready_ms": ready_ms,
                "total_boot_ms": round((time.monotonic() - t_start) * 1000, 1),
            }
            print(f"[render-fixture] {side} ready in {ready_ms} ms ({ver})", flush=True)

        ruleset_fetched = False
        for idx, link in enumerate(links, start=1):
            tok = link["token"]
            ldir = raw_dir / str(idx)
            ldir.mkdir(parents=True, exist_ok=True)
            for target in targets:
                for side, origin in (("old", "http://127.0.0.1:18080"), ("new", "http://127.0.0.1:18081")):
                    headers = {"User-Agent": "weir-render-diff/1.0", "X-Forwarded-Proto": "https"}
                    if args.request_host:
                        headers["Host"] = args.request_host
                        headers["X-Forwarded-Host"] = args.request_host
                    req = Request(f"{origin}/sub/{tok}?target={target}", headers=headers)
                    status = 0
                    resp_headers = {}
                    body = b""
                    try:
                        with build_opener().open(req, timeout=60) as resp:
                            status = resp.status
                            resp_headers = {k.lower(): v for k, v in resp.headers.items()}
                            body = resp.read()
                    except HTTPError as err:
                        status = err.code
                        resp_headers = {k.lower(): v for k, v in err.headers.items()}
                        body = err.read()
                    (ldir / f"{target}.{side}.body").write_bytes(body)
                    meta = {
                        "status": status,
                        "content_type": resp_headers.get("content-type", ""),
                        "etag": resp_headers.get("etag", ""),
                        "has_x_weir_generated_at": "x-weir-generated-at" in resp_headers,
                        "profile_update_interval": resp_headers.get("profile-update-interval", ""),
                    }
                    (ldir / f"{target}.{side}.meta.json").write_text(json.dumps(meta), encoding="utf-8")
            if not ruleset_fetched:
                headers = {"User-Agent": "mihomo/1.19", "X-Forwarded-Proto": "https"}
                if args.request_host:
                    headers["Host"] = args.request_host
                    headers["X-Forwarded-Host"] = args.request_host
                req = Request(f"http://127.0.0.1:18081/sub/{tok}/ruleset/weir-cn-domains?format=clash", headers=headers)
                try:
                    with build_opener().open(req, timeout=30) as resp:
                        if resp.status == 200:
                            (work / "weir-cn-domains.txt").write_bytes(resp.read())
                            ruleset_fetched = True
                except (HTTPError, URLError, OSError):
                    pass

    metrics["ruleset_fetched"] = ruleset_fetched
    (work / "startup-metrics.json").write_text(json.dumps(metrics, indent=2), encoding="utf-8")
    return 0
