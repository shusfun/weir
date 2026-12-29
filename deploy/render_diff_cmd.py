"""Host-side CLI subcommand for isolated render-diff comparison."""
from __future__ import annotations

import argparse
from contextlib import ExitStack
import hashlib
import json
import os
import pathlib
import re
import secrets
import shutil
import subprocess
import time
from urllib.parse import urlsplit

from render_diff import (
    EXPECTED_TARGETS,
    assert_no_leaks,
    collect_raw_secrets,
    compare_render,
    parse_targets,
    redact_obj,
    redact_text,
)

ROOT = pathlib.Path(__file__).resolve().parent.parent
_VERSION_LINE_RE = re.compile(r"\bWeir\s+(?:control|gate)\s+(\S+)(?:\s+\(commit:\s*([^)]+)\))?")
_ARCHIVE_VERSION_RE = re.compile(r"(?:^|/)weir-(v?\d+\.\d+\.\d+(?:[-+.\w]*)?)-linux-")


def _parse_settings_rows(rows: list[str]) -> dict:
    settings = {}
    for row in rows:
        k, v = row.split("\t", 1)
        try:
            settings[k] = json.loads(v)
        except json.JSONDecodeError as exc:
            raise ValueError(f"invalid JSON in weir.settings[{k!r}]: {exc}") from exc
    return settings


def _extract_version_label(version_output: str, archive_name: str = "") -> str:
    text = (version_output or "").strip()
    if text:
        m = _VERSION_LINE_RE.search(text)
        if m:
            ver, commit = m.group(1), (m.group(2) or "").strip()
            if re.match(r"^\d+\.\d+\.\d+", ver):
                return f"v{ver}"
            if ver == "development" and commit and commit != "unrecorded":
                return f"{ver} ({commit})"
            return ver
        return text
    if archive_name:
        m = _ARCHIVE_VERSION_RE.search(archive_name)
        if m:
            ver = m.group(1)
            return ver if ver.startswith("v") else f"v{ver}"
    return "unknown"


def _psql_query(container, db, sql):
    res = subprocess.run(
        ["docker", "exec", container, "psql", "-U", "weir", "-d", db, "-v", "ON_ERROR_STOP=1", "-t", "-A", "-F", "\t", "-c", sql],
        capture_output=True, text=True, encoding="utf-8", errors="replace", check=True, timeout=60,
    )
    return [line for line in res.stdout.splitlines() if line]


def _render_diff_main(argv):
    from check_upgrade import extract_binary, free_fixture_subnet

    parser = argparse.ArgumentParser(prog="deploy/check_upgrade.py render-diff")
    parser.add_argument("--dump", type=pathlib.Path, required=True, help="PostgreSQL custom-format dump of weir schema")
    parser.add_argument("--archive", type=pathlib.Path, required=True)
    parser.add_argument("--checksums", type=pathlib.Path, required=True)
    parser.add_argument("--candidate", type=pathlib.Path, required=True)
    parser.add_argument("--workdir", type=pathlib.Path, required=True, help="Temporary run dir (caller cleans data copy)")
    parser.add_argument("--out-json", type=pathlib.Path, required=True)
    parser.add_argument("--out-md", type=pathlib.Path, required=True)
    parser.add_argument("--mihomo-image", default="metacubex/mihomo:latest")
    parser.add_argument("--singbox-image", default="ghcr.io/sagernet/sing-box:latest")
    parser.add_argument("--targets", default=",".join(EXPECTED_TARGETS))
    parser.add_argument("--request-host", default="")
    parser.add_argument("--preserved-domains", default="", help="Comma-separated domains whose rule lines must stay unchanged")
    args = parser.parse_args(argv)

    targets = parse_targets(args.targets)
    preserved_domains = tuple(d.strip().lower() for d in args.preserved_domains.split(",") if d.strip())

    run_id = hashlib.sha256(secrets.token_bytes(16)).hexdigest()[:10]
    work = args.workdir.resolve()
    inputs = work / "inputs"
    inputs.mkdir(parents=True, exist_ok=True)
    extract_binary(args.archive, args.checksums, inputs / "released")
    shutil.copyfile(args.candidate, inputs / "candidate")
    dump_file = args.dump.resolve()

    docker = ["docker"]
    labels = ["--label", "project=weir", "--label", "weir.task=render-diff", "--label", f"weir.run={run_id}"]
    password = secrets.token_hex(16)
    network = f"weir-rd-{run_id}"
    pg_name = f"weir-rd-pg-{run_id}"
    rd_old = f"weir-rd-redis-old-{run_id}"
    rd_new = f"weir-rd-redis-new-{run_id}"
    runner_name = f"weir-rd-runner-{run_id}"
    networks = subprocess.check_output(docker + ["network", "ls", "-q"], text=True, timeout=30).split()
    subnets = subprocess.check_output(
        docker + ["network", "inspect", "--format", "{{range .IPAM.Config}}{{println .Subnet}}{{end}}", *networks],
        text=True, timeout=30,
    ).split()
    subnet = free_fixture_subnet(subnets)
    env = dict(os.environ, WEIR_UPGRADE_FIXTURE_PASSWORD=password, POSTGRES_PASSWORD=password, REDISCLI_AUTH=password)

    with ExitStack() as stack:
        subprocess.run(docker + ["network", "create", *labels, "--internal", "--subnet", str(subnet), network], check=True, timeout=30)
        stack.callback(subprocess.run, docker + ["network", "rm", network], check=False, timeout=30)

        subprocess.run(
            docker + ["run", "-d", "--name", pg_name, *labels, "--network", network, "--network-alias", "postgres",
                      "--memory", "2g", "-e", "POSTGRES_USER=weir", "-e", "POSTGRES_DB=weir", "-e", "POSTGRES_PASSWORD",
                      "--tmpfs", "/var/lib/postgresql", "-v", f"{dump_file}:/inputs/db.dump:ro", "postgres:18-alpine"],
            env=env, check=True, timeout=60,
        )
        stack.callback(subprocess.run, docker + ["rm", "-fv", pg_name], check=False, timeout=30)

        for rname, alias in ((rd_old, "redis-old"), (rd_new, "redis-new")):
            subprocess.run(
                docker + ["run", "-d", "--name", rname, *labels, "--network", network, "--network-alias", alias,
                          "--memory", "256m", "-e", "WEIR_UPGRADE_FIXTURE_PASSWORD", "redis:8-alpine", "sh", "-c",
                          'exec docker-entrypoint.sh redis-server --save "" --appendonly no --requirepass "$WEIR_UPGRADE_FIXTURE_PASSWORD"'],
                env=env, check=True, timeout=60,
            )
            stack.callback(subprocess.run, docker + ["rm", "-fv", rname], check=False, timeout=30)

        subprocess.run(
            docker + ["exec", pg_name, "sh", "-c",
                      "for i in $(seq 1 60); do pg_isready -h 127.0.0.1 -U weir -d weir && exit 0; sleep 0.5; done; exit 1"],
            check=True, timeout=60,
        )

        # Restore into two isolated databases (weir_old, weir_new)
        t_restore0 = time.monotonic()
        for db in ("weir_old", "weir_new"):
            subprocess.run(docker + ["exec", pg_name, "createdb", "-U", "weir", db], check=True, timeout=30)
            subprocess.run(
                docker + ["exec", pg_name, "pg_restore", "--no-owner", "--no-privileges", "--exit-on-error",
                          "-U", "weir", "-d", db, "/inputs/db.dump"],
                check=True, timeout=180,
            )
        restore_ms = round((time.monotonic() - t_restore0) * 1000, 1)

        # Inspect DB metadata (non-secret) and links
        mig_tables = _psql_query(
            pg_name, "weir_old",
            "SELECT table_name FROM information_schema.tables WHERE table_schema='weir' AND table_name LIKE '%migrat%' ORDER BY 1;",
        )
        old_mig = []
        if "schema_migrations" in mig_tables:
            old_mig = _psql_query(pg_name, "weir_old", "SELECT version, left(checksum, 12) FROM weir.schema_migrations ORDER BY version;")

        settings_rows = _psql_query(
            pg_name, "weir_old",
            "SELECT key, value::text FROM weir.settings WHERE key IN ('center-origin', 'sub_protected_hosts', 'gate-origin') ORDER BY key;",
        )
        settings = _parse_settings_rows(settings_rows)

        center_hosts = set()
        request_host = args.request_host
        co = settings.get("center-origin")
        if isinstance(co, dict):
            origin_str = str(co.get("origin") or co.get("url") or co.get("value") or "")
        elif isinstance(co, str):
            origin_str = co
        else:
            origin_str = ""
        if origin_str:
            parsed = urlsplit(origin_str if "://" in origin_str else "https://" + origin_str)
            if parsed.hostname:
                center_hosts.add(parsed.hostname.lower())
                if not request_host:
                    request_host = parsed.netloc
        ph = settings.get("sub_protected_hosts")
        if isinstance(ph, list):
            for item in ph:
                if isinstance(item, str) and item.strip():
                    center_hosts.add(item.strip().lower())
        elif isinstance(ph, dict):
            for item in ph.get("hosts") or []:
                if isinstance(item, str) and item.strip():
                    center_hosts.add(item.strip().lower())

        link_rows = _psql_query(
            pg_name, "weir_old",
            "SELECT l.id, l.token, l.name, l.user_id, l.enabled, u.enabled, u.role "
            "FROM weir.links l JOIN weir.users u ON u.id = l.user_id ORDER BY l.id;",
        )
        all_links = []
        enabled_links = []
        token_map = {}
        for row in link_rows:
            lid, tok, name, uid, l_en, u_en, role = row.split("\t")
            entry = {
                "id": int(lid), "token": tok, "name": name, "user_id": int(uid),
                "link_enabled": l_en == "t", "user_enabled": u_en == "t", "role": role,
            }
            all_links.append(entry)
            if l_en == "t" and u_en == "t":
                enabled_links.append(entry)
                token_map[tok] = f"<TOKEN_#{len(enabled_links)}>"

        pull_rows = _psql_query(
            pg_name, "weir_old",
            "SELECT link_id, target, count(*) FROM weir.sub_pulls GROUP BY link_id, target ORDER BY link_id, count(*) DESC;",
        )
        pulls_by_link = {}
        for row in pull_rows:
            lid, tgt, cnt = row.split("\t")
            pulls_by_link.setdefault(int(lid), {})[tgt] = int(cnt)

        links_json = work / "links.json"
        links_json.write_text(json.dumps(enabled_links), encoding="utf-8")

        runner_cmd = docker + [
            "run", "--rm", "--name", runner_name, *labels, "--network", network,
            "--memory", "2g", "-e", "WEIR_UPGRADE_FIXTURE_PASSWORD",
            "-v", f"{ROOT / 'deploy'}:/runner:ro",
            "-v", f"{inputs}:/inputs:ro",
            "-v", f"{work}:/work",
            "python:3.12-slim", "python", "-B", "/runner/check_upgrade.py",
            "--render-fixture", "--links-json", "/work/links.json",
            "--targets", args.targets,
        ]
        if request_host:
            runner_cmd += ["--request-host", request_host]
        subprocess.run(runner_cmd, env=env, check=True, timeout=600)

        new_mig = []
        if "schema_migrations" in mig_tables:
            new_mig = _psql_query(pg_name, "weir_new", "SELECT version, left(checksum, 12) FROM weir.schema_migrations ORDER BY version;")

    metrics = json.loads((work / "startup-metrics.json").read_text(encoding="utf-8"))
    new_log = (work / "center-new.log").read_text(encoding="utf-8", errors="replace") if (work / "center-new.log").exists() else ""
    migration_lines = [
        redact_text(line, token_map) for line in new_log.splitlines()
        if any(k in line.lower() for k in ("migrat", "schema", "2026122810"))
    ][:30]

    # Collect raw secrets across all raw bodies for post-report leak assertion
    forbidden_secrets = set(token_map.keys())
    raw_dir = work / "raw"

    # Run diff across every enabled link and target
    expected_summary = {}
    unexpected_items = []
    per_link_results = []
    format_counts = {t: {"total": 0, "identical": 0, "expected_only": 0, "unexpected": 0, "status_mismatch": 0, "non_200": 0} for t in targets}
    renames_by_link = {}
    group_changes_by_link = {}
    preserved_domain_check_issues = []

    for idx, link in enumerate(enabled_links, start=1):
        ldir = raw_dir / str(idx)
        link_rec = {
            "link_index": idx,
            "role": link["role"],
            "observed_targets": pulls_by_link.get(link["id"], {}),
            "formats": {},
        }
        for target in targets:
            old_body_p = ldir / f"{target}.old.body"
            new_body_p = ldir / f"{target}.new.body"
            old_meta = json.loads((ldir / f"{target}.old.meta.json").read_text(encoding="utf-8"))
            new_meta = json.loads((ldir / f"{target}.new.meta.json").read_text(encoding="utf-8"))
            old_raw = old_body_p.read_text(encoding="utf-8", errors="replace")
            new_raw = new_body_p.read_text(encoding="utf-8", errors="replace")
            forbidden_secrets |= collect_raw_secrets(old_raw)
            forbidden_secrets |= collect_raw_secrets(new_raw)

            fc = format_counts[target]
            fc["total"] += 1
            if old_meta["status"] != new_meta["status"]:
                fc["status_mismatch"] += 1
                unexpected_items.append({
                    "link_index": idx, "target": target, "kind": "status_mismatch",
                    "old_status": old_meta["status"], "new_status": new_meta["status"],
                    "old_body": redact_text(old_raw[:400], token_map),
                    "new_body": redact_text(new_raw[:400], token_map),
                })
                link_rec["formats"][target] = {"status": "unexpected", "old_http": old_meta["status"], "new_http": new_meta["status"]}
                continue
            if new_meta["status"] != 200:
                fc["non_200"] += 1
                link_rec["formats"][target] = {"status": "non_200", "http": new_meta["status"], "same_body": old_raw == new_raw}
                if old_raw != new_raw:
                    unexpected_items.append({
                        "link_index": idx, "target": target, "kind": "non_200_body_changed",
                        "http": new_meta["status"],
                        "old_body": redact_text(old_raw[:400], token_map),
                        "new_body": redact_text(new_raw[:400], token_map),
                    })
                continue

            res = compare_render(
                target, old_raw, new_raw, center_hosts, token_map,
                preserved_domains=preserved_domains,
            )
            for e in res["expected"]:
                k = e["kind"]
                expected_summary[k] = expected_summary.get(k, 0) + 1
                if k == "group_membership_eligibility_fix":
                    group_changes_by_link.setdefault(idx, []).append({"target": target, **redact_obj(e, token_map)})
            if res["renames"]:
                renames_by_link.setdefault(idx, {})[target] = redact_obj(res["renames"], token_map)
            if res["preserved_domain_issues"]:
                preserved_domain_check_issues.append({"link_index": idx, "target": target, "issues": redact_obj(res["preserved_domain_issues"], token_map)})

            if res["unexpected"]:
                fc["unexpected"] += 1
                for u in res["unexpected"]:
                    unexpected_items.append({"link_index": idx, "target": target, **redact_obj(u, token_map)})
                link_rec["formats"][target] = {"status": "unexpected", "expected_count": len(res["expected"]), "unexpected_count": len(res["unexpected"])}
            elif res["expected"]:
                fc["expected_only"] += 1
                link_rec["formats"][target] = {"status": "expected_only", "expected_kinds": [e["kind"] for e in res["expected"]]}
            else:
                fc["identical"] += 1
                link_rec["formats"][target] = {"status": "identical"}
            if target == "weir" and new_meta.get("has_x_weir_generated_at"):
                link_rec["formats"][target]["x_weir_generated_at_header"] = True
        per_link_results.append(link_rec)

    # Core syntax checks on NEW rendered Clash & sing-box configs
    clash_check = {"image": args.mihomo_image, "total": 0, "passed": 0, "failed": 0, "failures": []}
    singbox_check = {"image": args.singbox_image, "total": 0, "passed": 0, "failed": 0, "failures": []}
    mihomo_ver = subprocess.check_output(docker + ["run", "--rm", *labels, "--network", "none", args.mihomo_image, "-v"], text=True, timeout=30).splitlines()[0]
    singbox_ver = subprocess.check_output(docker + ["run", "--rm", *labels, "--network", "none", args.singbox_image, "version"], text=True, timeout=30).splitlines()[0]
    clash_check["version"] = mihomo_ver
    singbox_check["version"] = singbox_ver

    ruleset_src = work / "weir-cn-domains.txt"
    ruleset_dir = work / "mihomo-ruleset"
    ruleset_dir.mkdir(exist_ok=True)
    if ruleset_src.exists():
        shutil.copy2(ruleset_src, ruleset_dir / "weir-cn-domains.txt")

    check_dir = work / "core-checks"
    check_dir.mkdir(exist_ok=True)
    for idx in range(1, len(enabled_links) + 1):
        ldir = raw_dir / str(idx)
        cm_meta = ldir / "clash.new.meta.json"
        if cm_meta.exists() and json.loads(cm_meta.read_text(encoding="utf-8"))["status"] == 200:
            clash_check["total"] += 1
            cfg_p = check_dir / f"clash-{idx}.yaml"
            shutil.copy2(ldir / "clash.new.body", cfg_p)
            res = subprocess.run(
                docker + ["run", "--rm", *labels, "--network", "none",
                          "-v", f"{cfg_p}:/work/config.yaml:ro",
                          "-v", f"{ruleset_dir}:/root/.config/mihomo/ruleset:ro",
                          args.mihomo_image, "-t", "-d", "/root/.config/mihomo", "-f", "/work/config.yaml"],
                capture_output=True, text=True, encoding="utf-8", errors="replace", timeout=45,
            )
            if res.returncode == 0:
                clash_check["passed"] += 1
            else:
                clash_check["failed"] += 1
                clash_check["failures"].append({
                    "link_index": idx,
                    "rc": res.returncode,
                    "output": redact_text((res.stdout + "\n" + res.stderr)[-800:], token_map),
                })
        sb_meta = ldir / "singbox.new.meta.json"
        if sb_meta.exists() and json.loads(sb_meta.read_text(encoding="utf-8"))["status"] == 200:
            singbox_check["total"] += 1
            cfg_p = check_dir / f"singbox-{idx}.json"
            shutil.copy2(ldir / "singbox.new.body", cfg_p)
            res = subprocess.run(
                docker + ["run", "--rm", *labels, "--network", "none",
                          "-v", f"{cfg_p}:/work/config.json:ro",
                          args.singbox_image, "check", "-c", "/work/config.json"],
                capture_output=True, text=True, encoding="utf-8", errors="replace", timeout=45,
            )
            if res.returncode == 0:
                singbox_check["passed"] += 1
            else:
                singbox_check["failed"] += 1
                singbox_check["failures"].append({
                    "link_index": idx,
                    "rc": res.returncode,
                    "output": redact_text((res.stdout + "\n" + res.stderr)[-800:], token_map),
                })

    report = {
        "restore_ms": restore_ms,
        "startup": metrics,
        "migrations": {"old": old_mig, "new": new_mig, "new_log_lines": migration_lines},
        "center_hosts": sorted(center_hosts),
        "request_host": request_host,
        "preserved_domains": list(preserved_domains),
        "total_links": len(all_links),
        "enabled_links": len(enabled_links),
        "targets": targets,
        "format_counts": format_counts,
        "expected_summary": expected_summary,
        "unexpected_count": len(unexpected_items),
        "unexpected": unexpected_items,
        "renames_by_link": renames_by_link,
        "group_changes_by_link": group_changes_by_link,
        "preserved_domain_check_issues": preserved_domain_check_issues,
        "clash_check": clash_check,
        "singbox_check": singbox_check,
        "per_link": per_link_results,
    }
    report = redact_obj(report, token_map, forbidden_secrets)
    json_text = json.dumps(report, ensure_ascii=False, indent=2)
    leaks = assert_no_leaks(json_text, forbidden_secrets)
    if leaks:
        raise RuntimeError(f"SECRET LEAK GUARD TRIGGERED in JSON report ({len(leaks)} matches); refusing to write")
    args.out_json.parent.mkdir(parents=True, exist_ok=True)
    args.out_json.write_text(json_text, encoding="utf-8")

    # Write concise human-readable markdown draft
    egress_lines = [
        f"- `{k}`: blocked=`{v['blocked']}` (`{v['error']}`)"
        for k, v in sorted((metrics.get("egress_probe") or {}).items())
    ]
    old_label = _extract_version_label(metrics["old"].get("version", ""), args.archive.name)
    new_label = _extract_version_label(metrics["new"].get("version", ""))
    md_lines = [
        f"# 灰度渲染比对报告（{old_label} → {new_label}）",
        "",
        f"- 链接总数：{len(all_links)}（启用且用户启用：{len(enabled_links)}）",
        f"- 保护主机（center_hosts）：`{', '.join(sorted(center_hosts)) or '（空）'}`",
        f"- 数据库恢复耗时：{restore_ms} ms",
        f"- 旧版启动耗时：{metrics['old']['ready_ms']} ms（{metrics['old']['version']}）",
        f"- 新版启动（含迁移）耗时：{metrics['new']['ready_ms']} ms（{metrics['new']['version']}）",
        f"- 迁移版本：`{old_mig}` → `{new_mig}`",
        f"- mihomo `-t`（{mihomo_ver}）：{clash_check['passed']}/{clash_check['total']} 通过，{clash_check['failed']} 失败",
        f"- sing-box `check`（{singbox_ver}）：{singbox_check['passed']}/{singbox_check['total']} 通过，{singbox_check['failed']} 失败",
        f"- 意外变化总数：{len(unexpected_items)}",
        "",
        "## 容器出网隔离预检",
        "",
        *(egress_lines or ["（无记录）"]),
        "",
        "## 各格式统计",
        "",
        "| 格式 | 总数 | 完全一致 | 仅预期变化 | 意外变化 | 状态码不同 | 非200 |",
        "|---|---:|---:|---:|---:|---:|---:|",
    ]
    for t in targets:
        fc = format_counts[t]
        md_lines.append(f"| `{t}` | {fc['total']} | {fc['identical']} | {fc['expected_only']} | {fc['unexpected']} | {fc['status_mismatch']} | {fc['non_200']} |")
    md_lines += ["", "## 预期变化统计", ""]
    for k, v in sorted(expected_summary.items()):
        md_lines.append(f"- `{k}`：{v}")
    md_lines += ["", "## 意外变化清单", ""]
    if not unexpected_items:
        md_lines.append("无。")
    else:
        for item in unexpected_items:
            md_lines.append(f"### link#{item['link_index']} / `{item['target']}` / `{item['kind']}`")
            md_lines.append("```json")
            md_lines.append(json.dumps(item, ensure_ascii=False, indent=2)[:2000])
            md_lines.append("```")
    md_text = redact_text("\n".join(md_lines) + "\n", token_map, forbidden_secrets)
    md_leaks = assert_no_leaks(md_text, forbidden_secrets)
    if md_leaks:
        raise RuntimeError(f"SECRET LEAK GUARD TRIGGERED in MD report ({len(md_leaks)} matches); refusing to write")
    args.out_md.parent.mkdir(parents=True, exist_ok=True)
    args.out_md.write_text(md_text, encoding="utf-8")
    print(f"render-diff done: links={len(enabled_links)} unexpected={len(unexpected_items)} "
          f"clash={clash_check['passed']}/{clash_check['total']} singbox={singbox_check['passed']}/{singbox_check['total']}", flush=True)
    return 0
