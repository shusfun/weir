"""Compare cached proxy nodes without changing the user's running client."""
import argparse
import collections
import json
import os
import pathlib
import socket
import statistics
import subprocess
import tempfile
import time

try:
    from deploy.scenario_run import ScenarioRun
except ImportError:
    from scenario_run import ScenarioRun


def _parse_provider_doc(files):
    import yaml
    by_name = {}
    for filename in files:
        doc = yaml.safe_load(pathlib.Path(filename).read_text(encoding="utf-8"))
        if not isinstance(doc, dict) or not isinstance(doc.get("proxies"), list):
            raise ValueError("Expected a proxy provider file")
        for node in doc["proxies"]:
            if not isinstance(node, dict) or not isinstance(node.get("name"), str):
                raise ValueError("Invalid proxy provider member")
            name = node["name"]
            if name in by_name and by_name[name] != node:
                raise ValueError("Conflicting definitions of a selected node")
            by_name[name] = node
    return by_name


def load_nodes_with_upstreams(files, names):
    by_name = _parse_provider_doc(files)
    if any(name not in by_name for name in names):
        raise ValueError("A selected node is missing from the provider files")
    needed = {}
    for name in names:
        seen = set()
        current = name
        while current:
            if current in seen or current not in by_name:
                raise ValueError("A dependent proxy needs its complete upstream configuration without cycles")
            seen.add(current)
            needed[current] = by_name[current]
            current = by_name[current].get("dialer-proxy")
    return [by_name[name] for name in names], list(needed.values())


def load_nodes(files, names):
    targets, _ = load_nodes_with_upstreams(files, names)
    return targets


def free_ports(count):
    sockets = []
    try:
        for _ in range(count):
            s = socket.socket()
            sockets.append(s)
            s.bind(("127.0.0.1", 0))
        return [s.getsockname()[1] for s in sockets]
    finally:
        for s in sockets:
            s.close()


def stop_process(process):
    if process.poll() is None:
        process.terminate()
        try:
            process.wait(timeout=5)
        except subprocess.TimeoutExpired:
            process.kill()
            process.wait(timeout=5)


def validate_dns_servers(servers):
    cleaned = []
    for raw in servers or ():
        s = raw.strip()
        if not s or any(ch in s for ch in "# \t\r\n\x00"):
            raise ValueError(f"Invalid DNS server {raw!r}")
        cleaned.append(s)
    return cleaned


def parse_trace_body(body):
    parsed = {}
    for line in body.splitlines():
        if "=" not in line:
            continue
        k, v = line.split("=", 1)
        k = k.strip()
        # Strip client source IP if present so diagnostics stay clean of local WAN IP.
        if k in ("loc", "colo", "warp", "tls", "http", "sliver", "sni"):
            parsed[k] = v.strip()
    return parsed


def check_direct_egress(port, url, timeout=12):
    curl_bin = "curl.exe" if os.name == "nt" else "curl"
    result = subprocess.run(
        [
            curl_bin,
            "--proxy", f"http://127.0.0.1:{port}",
            "--noproxy", "",
            "--max-time", str(timeout),
            "--silent",
            "--show-error",
            "--write-out", "\n%{json}",
            url,
        ],
        capture_output=True,
        text=True,
        timeout=timeout + 5,
    )
    stdout = result.stdout or ""
    body, _, meta_raw = stdout.rpartition("\n")
    try:
        meta = json.loads(meta_raw) if meta_raw.strip().startswith("{") else {}
    except ValueError:
        meta = {}
        body = stdout
    out = {
        "exit_code": result.returncode,
        "http_code": meta.get("http_code"),
        "time_total": meta.get("time_total"),
    }
    out.update(parse_trace_body(body))
    return out


def summarize_samples(samples):
    ok_samples = [
        s for s in samples
        if s.get("exit_code") == 0 and s.get("http_code") in (200, 204)
    ]
    ttfb_vals = [
        round(float(s["time_starttransfer"]) * 1000, 2)
        for s in ok_samples
        if isinstance(s.get("time_starttransfer"), (int, float))
    ]
    total_vals = [
        round(float(s["time_total"]) * 1000, 2)
        for s in ok_samples
        if isinstance(s.get("time_total"), (int, float))
    ]
    # Prefer bulk transfer samples when available so 204 probe does not drag down Mbps median.
    bulk_speeds = [
        round(float(s["speed_download"]) * 8 / 1_000_000, 3)
        for s in ok_samples
        if isinstance(s.get("speed_download"), (int, float))
        and float(s.get("speed_download")) > 0
        and isinstance(s.get("size_download"), (int, float))
        and float(s.get("size_download")) >= 65536
    ]
    if not bulk_speeds:
        bulk_speeds = [
            round(float(s["speed_download"]) * 8 / 1_000_000, 3)
            for s in ok_samples
            if isinstance(s.get("speed_download"), (int, float)) and float(s.get("speed_download")) > 0
        ]
    return {
        "ok": len(ok_samples),
        "fail": len(samples) - len(ok_samples),
        "ttfb_ms_median": round(statistics.median(ttfb_vals), 2) if ttfb_vals else None,
        "total_ms_median": round(statistics.median(total_vals), 2) if total_vals else None,
        "speed_mbps_median": round(statistics.median(bulk_speeds), 3) if bulk_speeds else None,
    }


def _sample(port, url, timeout=12):
    try:
        from deploy.client_diagnostics import sample
    except ImportError:
        from client_diagnostics import sample
    return sample(port, url, timeout)


def compare(
    binary,
    nodes,
    interface,
    targets,
    repeats,
    out,
    measure=_sample,
    dns_servers=None,
    direct_check_url=None,
    expect_direct_loc=None,
    upstream_proxies=None,
    direct_check_fn=check_direct_egress,
):
    clean_dns = validate_dns_servers(dns_servers)
    port_count = len(nodes) + (1 if direct_check_url else 0)
    ports = free_ports(port_count)
    node_ports = ports[:len(nodes)]
    direct_port = ports[-1] if direct_check_url else None

    report = {
        "interface": interface,
        "dns_servers": [f"{s}#{interface}" for s in clean_dns],
        "nodes": [],
        "complete": False,
        "process_stopped": False,
        "tun": False,
        "controller": False,
    }
    out = pathlib.Path(out)
    out.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(prefix="client-", dir=out) as directory:
        all_proxies = upstream_proxies if upstream_proxies is not None else nodes
        proxies = [{**proxy, "interface-name": interface} for proxy in all_proxies]
        listeners = [
            {"name": f"listener-{i}", "type": "mixed", "listen": "127.0.0.1", "port": port, "proxy": nodes[i]["name"]}
            for i, port in enumerate(node_ports)
        ]
        if direct_port is not None:
            listeners.append(
                {"name": "listener-direct-check", "type": "mixed", "listen": "127.0.0.1", "port": direct_port, "proxy": "DIRECT"}
            )
        dns_cfg = {"enable": False}
        if clean_dns:
            bound = [f"{s}#{interface}" for s in clean_dns]
            dns_cfg = {
                "enable": True,
                "enhanced-mode": "normal",
                "default-nameserver": bound,
                "nameserver": bound,
            }
        config = {
            "allow-lan": False,
            "mode": "rule",
            "log-level": "warning",
            "ipv6": False,
            "interface-name": interface,
            "tun": {"enable": False},
            "external-controller": "",
            "external-controller-pipe": "",
            "dns": dns_cfg,
            "proxies": proxies,
            "listeners": listeners,
            "rules": ["MATCH,REJECT"],
            "profile": {"store-selected": False},
        }
        path = pathlib.Path(directory) / "config.json"
        path.write_text(json.dumps(config, ensure_ascii=False), encoding="utf-8")
        command = [str(binary), "-d", directory, "-f", str(path)]
        options = {"creationflags": subprocess.CREATE_NO_WINDOW} if os.name == "nt" else {}
        check = subprocess.run(command + ["-t"], capture_output=True, timeout=15, **options)
        if check.returncode:
            raise RuntimeError("Isolated client configuration check failed; no client was started")
        with (pathlib.Path(directory) / "client.log").open("wb") as log:
            process = subprocess.Popen(command, stdout=log, stderr=log, **options)
            report["pid"] = process.pid
            try:
                deadline = time.monotonic() + 10
                for port in ports:
                    while True:
                        if process.poll() is not None or time.monotonic() >= deadline:
                            raise RuntimeError("Isolated client failed to listen")
                        try:
                            with socket.create_connection(("127.0.0.1", port), timeout=.2):
                                break
                        except OSError:
                            time.sleep(.05)
                if direct_port is not None:
                    dc = direct_check_fn(direct_port, direct_check_url)
                    report["direct_check"] = dc
                    if dc.get("exit_code") != 0 or dc.get("http_code") != 200:
                        raise RuntimeError(f"Direct egress check failed: exit={dc.get('exit_code')} http={dc.get('http_code')}")
                    if expect_direct_loc and dc.get("loc") != expect_direct_loc:
                        raise RuntimeError(f"Direct egress loc={dc.get('loc')!r} did not match expected {expect_direct_loc!r}")

                report["nodes"] = [{"name": n["name"], "type": n.get("type"), "samples": []} for n in nodes]
                # Alternate paths so a time-varying upstream is not compared in separate blocks.
                for iteration in range(repeats):
                    for target in targets:
                        for port, result in zip(node_ports, report["nodes"]):
                            result["samples"].append({"iteration": iteration + 1, "target": target,
                                                      **measure(port, target, 15)})
                for result in report["nodes"]:
                    result["summary"] = summarize_samples(result["samples"])
                report["complete"] = True
            finally:
                for result in report["nodes"]:
                    if "summary" not in result:
                        result["summary"] = summarize_samples(result["samples"])
                stop_process(process)
                report["process_stopped"] = process.poll() is not None
                (out / "comparison.json").write_text(json.dumps(report, ensure_ascii=False, indent=2), encoding="utf-8")
        log_text = (pathlib.Path(directory) / "client.log").read_text(encoding="utf-8", errors="replace")
        report["log_counts"] = dict(collections.Counter(
            label for line in log_text.splitlines() for label in
            ("timeout", "502 Bad Gateway", "connection reset", "unreachable") if label in line))
    (out / "comparison.json").write_text(json.dumps(report, ensure_ascii=False, indent=2), encoding="utf-8")
    return report


def _validate_public_https(raw):
    from urllib.parse import urlsplit
    url = urlsplit(raw)
    if url.scheme != "https" or not url.hostname or url.username or url.password or url.fragment:
        raise ValueError(f"Targets must be public HTTPS URLs without credentials or fragments: {raw!r}")
    return raw


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--binary", type=pathlib.Path, required=True)
    parser.add_argument("--provider", action="append", required=True)
    parser.add_argument("--node", action="append", required=True)
    parser.add_argument("--interface", required=True)
    parser.add_argument("--target", action="append", required=True)
    parser.add_argument("--repeats", type=int, choices=range(1, 6), default=2)
    parser.add_argument("--dns", help="Comma-separated DNS servers bound to --interface")
    parser.add_argument("--direct-check-url", help="Public HTTPS trace URL checked via DIRECT on --interface before proxied samples")
    parser.add_argument("--expect-direct-loc", help="Expected loc code from --direct-check-url (e.g. CN)")
    args = parser.parse_args()
    if not args.binary.is_file() or not 1 <= len(args.node) <= 24 or not 1 <= len(args.target) <= 8:
        parser.error("Provide a binary, 1-24 nodes and 1-8 targets")
    for target in args.target:
        try:
            _validate_public_https(target)
        except ValueError as exc:
            parser.error(str(exc))
    if args.direct_check_url:
        try:
            _validate_public_https(args.direct_check_url)
        except ValueError as exc:
            parser.error(str(exc))
    dns_servers = args.dns.split(",") if args.dns else None
    nodes, upstream_proxies = load_nodes_with_upstreams(args.provider, args.node)
    root = pathlib.Path(__file__).resolve().parent.parent
    with ScenarioRun(root, root / "dist" / "diagnostics") as run:
        run.run("client-version", [str(args.binary), "-v"], timeout=10)
        report = compare(
            args.binary,
            nodes,
            args.interface,
            args.target,
            args.repeats,
            run.path,
            dns_servers=dns_servers,
            direct_check_url=args.direct_check_url,
            expect_direct_loc=args.expect_direct_loc,
            upstream_proxies=upstream_proxies,
        )
        run.require("comparison completed and isolated process stopped",
                    report["complete"] and report["process_stopped"], "Inspect comparison.json before rerunning")
        print(json.dumps({"run_id": run.id, "comparison": str(run.path / "comparison.json"),
                          "complete": report["complete"],
                          "direct_check": report.get("direct_check")}, ensure_ascii=True), flush=True)
    return run.exit_code


if __name__ == "__main__":
    raise SystemExit(main())
