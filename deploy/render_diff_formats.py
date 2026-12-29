"""Weir JSON, Base64 URI list, and INI subscription diffing for render-diff."""
from __future__ import annotations

import base64
import copy
import json

from render_diff_normalize import (
    AUTO_GROUPS,
    CENTER_DIRECT_GROUP,
    _apply_renames,
    _build_rename_map,
    _matches_center_host,
    _node_endpoint_key,
    _parse_ini_sections,
    _snippet_diff,
    _split_center_direct_rules,
    _stable_canonical_json,
    _uri_endpoint_key,
)
from render_diff_redact import redact_obj


def _diff_weir(old_raw: str, new_raw: str, center_hosts: set[str], token_map: dict[str, str]) -> dict:
    old = json.loads(old_raw)
    new = json.loads(new_raw)
    expected = []
    unexpected = []
    renames = {}

    if "generated_at" in old and "generated_at" not in new:
        old.pop("generated_at", None)
        expected.append({"kind": "weir_generated_at_removed"})

    # Nodes & renames
    old_nodes = list(old.get("nodes") or [])
    new_nodes = list(new.get("nodes") or [])
    renames = _build_rename_map(
        [(_node_endpoint_key(n), str(n.get("name", ""))) for n in old_nodes if isinstance(n, dict)],
        [(_node_endpoint_key(n), str(n.get("name", ""))) for n in new_nodes if isinstance(n, dict)],
    )
    if renames:
        expected.append({"kind": "node_renamed_stable_id", "detail": renames})
    old_n_norm = []
    for n in old_nodes:
        if isinstance(n, dict):
            cp = copy.deepcopy(n)
            cp["name"] = _apply_renames(str(cp.get("name", "")), renames)
            old_n_norm.append(cp)
    old_n_map = {str(n.get("ref", n.get("name", ""))): n for n in old_n_norm}
    new_n_map = {str(n.get("ref", n.get("name", ""))): n for n in new_nodes if isinstance(n, dict)}
    if old_n_map != new_n_map:
        only_obs = []
        real_diffs = []
        obs_keys = {"rank", "health", "rate_bps", "rate_minutes", "rate_from"}
        for k in sorted(set(old_n_map) | set(new_n_map)):
            ov, nv = old_n_map.get(k), new_n_map.get(k)
            if ov is None or nv is None:
                real_diffs.append({"ref": k, "in_old": ov is not None, "in_new": nv is not None})
                continue
            ov_s = {fk: fv for fk, fv in ov.items() if fk not in obs_keys}
            nv_s = {fk: fv for fk, fv in nv.items() if fk not in obs_keys}
            if ov_s != nv_s:
                if set(ov_s.keys()) | set(nv_s.keys()) and {fk: fv for fk, fv in ov_s.items() if fk != "auto"} == {fk: fv for fk, fv in nv_s.items() if fk != "auto"}:
                    expected.append({"kind": "group_membership_eligibility_fix", "node": nv_s.get("name"), "auto_old": ov_s.get("auto"), "auto_new": nv_s.get("auto")})
                else:
                    real_diffs.append({"ref": k, "diff": _snippet_diff(_stable_canonical_json(redact_obj(ov_s, token_map)), _stable_canonical_json(redact_obj(nv_s, token_map)), token_map)})
            elif ov != nv:
                only_obs.append(k)
        if only_obs:
            expected.append({"kind": "weir_live_observation_jitter", "refs": only_obs})
        if real_diffs:
            unexpected.append({"kind": "weir_nodes_changed", "detail": real_diffs})

    # Groups
    old_grps = {str(g.get("name", "")): g for g in (old.get("groups") or []) if isinstance(g, dict)}
    new_grps = {str(g.get("name", "")): g for g in (new.get("groups") or []) if isinstance(g, dict)}
    if CENTER_DIRECT_GROUP in new_grps and CENTER_DIRECT_GROUP not in old_grps:
        cg = new_grps.pop(CENTER_DIRECT_GROUP)
        expected.append({"kind": "center_direct_group_added", "detail": cg})
    for gname in sorted(set(old_grps) | set(new_grps)):
        og, ng = copy.deepcopy(old_grps.get(gname)), copy.deepcopy(new_grps.get(gname))
        if og is None or ng is None:
            unexpected.append({"kind": "group_added_or_removed", "group": gname, "in_old": og is not None, "in_new": ng is not None})
            continue
        if isinstance(og.get("members"), list):
            og["members"] = [_apply_renames(str(x), renames) for x in og["members"]]
        if og != ng:
            og_rest = {k: v for k, v in og.items() if k != "members"}
            ng_rest = {k: v for k, v in ng.items() if k != "members"}
            if og_rest == ng_rest and gname in AUTO_GROUPS:
                om, nm = og.get("members") or [], ng.get("members") or []
                expected.append({
                    "kind": "group_membership_eligibility_fix",
                    "group": gname,
                    "added": [m for m in nm if m not in om],
                    "removed": [m for m in om if m not in nm],
                })
            else:
                unexpected.append({
                    "kind": "group_changed",
                    "group": gname,
                    "diff": _snippet_diff(_stable_canonical_json(redact_obj(og, token_map)), _stable_canonical_json(redact_obj(ng, token_map)), token_map),
                })

    # Rules
    old_rules = list(old.get("rules") or [])
    new_rules = list(new.get("rules") or [])
    prepended = []
    idx = 0
    while idx < len(new_rules):
        r = new_rules[idx]
        vals = (r.get("values") or []) if isinstance(r, dict) else []
        if isinstance(r, dict) and r.get("policy") == CENTER_DIRECT_GROUP and bool(vals) and all(_matches_center_host(str(v), center_hosts) for v in vals):
            prepended.append(r)
            idx += 1
        else:
            break
    if prepended:
        expected.append({"kind": "center_host_rule_prepended", "detail": prepended})
    rem_new = new_rules[idx:]
    rem_old = []
    removed_direct = []
    for r in old_rules:
        if isinstance(r, dict) and str(r.get("policy", "")).upper() == "DIRECT" and isinstance(r.get("values"), list):
            keep = [v for v in r["values"] if not _matches_center_host(str(v), center_hosts)]
            drop = [v for v in r["values"] if _matches_center_host(str(v), center_hosts)]
            if drop:
                removed_direct.extend(drop)
            if keep:
                cp = copy.deepcopy(r)
                cp["values"] = keep
                rem_old.append(cp)
        else:
            rem_old.append(r)
    if removed_direct:
        expected.append({"kind": "center_host_direct_removed", "section": "rules", "detail": removed_direct})
    if rem_old != rem_new:
        unexpected.append({
            "kind": "rules_changed",
            "diff": _snippet_diff(_stable_canonical_json(redact_obj(rem_old, token_map)), _stable_canonical_json(redact_obj(rem_new, token_map)), token_map),
        })

    skip = {"nodes", "groups", "rules", "generated_at"}
    for k in sorted((set(old) | set(new)) - skip):
        if old.get(k) != new.get(k):
            unexpected.append({
                "kind": f"top_key_changed:{k}",
                "diff": _snippet_diff(_stable_canonical_json(redact_obj(old.get(k), token_map)), _stable_canonical_json(redact_obj(new.get(k), token_map)), token_map),
            })

    return {"expected": expected, "unexpected": unexpected, "renames": renames}


def _diff_base64(old_raw: str, new_raw: str, token_map: dict[str, str]) -> dict:
    def decode_lines(raw: str) -> list[str]:
        cleaned = "".join(raw.split())
        pad = "=" * (-len(cleaned) % 4)
        return base64.b64decode(cleaned + pad).decode("utf-8").splitlines()

    old_lines = decode_lines(old_raw)
    new_lines = decode_lines(new_raw)
    old_pairs = [_uri_endpoint_key(l) for l in old_lines if l.strip()]
    new_pairs = [_uri_endpoint_key(l) for l in new_lines if l.strip()]
    renames = _build_rename_map(old_pairs, new_pairs)
    expected = []
    unexpected = []
    if renames:
        expected.append({"kind": "node_renamed_stable_id", "detail": renames})
    norm_old = [(ep, _apply_renames(name, renames)) for ep, name in old_pairs]
    if norm_old != new_pairs:
        if sorted(norm_old) == sorted(new_pairs):
            unexpected.append({"kind": "base64_order_changed", "count": len(new_pairs)})
        else:
            old_eps = {ep for ep, _ in norm_old}
            new_eps = {ep for ep, _ in new_pairs}
            unexpected.append({
                "kind": "base64_nodes_changed",
                "only_old_count": len(old_eps - new_eps),
                "only_new_count": len(new_eps - old_eps),
                "diff": _snippet_diff("\n".join(old_lines), "\n".join(new_lines), token_map),
            })
    return {"expected": expected, "unexpected": unexpected, "renames": renames}


def _diff_ini(old_raw: str, new_raw: str, center_hosts: set[str], token_map: dict[str, str]) -> dict:
    expected = []
    unexpected = []
    renames = {}

    old_parsed = _parse_ini_sections(old_raw)
    new_parsed = _parse_ini_sections(new_raw)
    old_secs = dict(old_parsed)
    new_secs = dict(new_parsed)
    old_order = [k for k, _ in old_parsed]
    new_order = [k for k, _ in new_parsed]
    if old_order != new_order:
        unexpected.append({"kind": "ini_section_order_changed", "old": old_order, "new": new_order})

    # Detect node renames from [Proxy] / [server_local] sections
    for sec in ("[Proxy]", "[server_local]"):
        if sec in old_secs and sec in new_secs:
            def parse_entries(lines: list[str]) -> list[tuple[str, str]]:
                out = []
                for l in lines:
                    if "=" in l and not l.startswith("#"):
                        name, rest = l.split("=", 1)
                        out.append((rest.strip(), name.strip()))
                    else:
                        out.append((l, ""))
                return out
            renames = _build_rename_map(parse_entries(old_secs[sec]), parse_entries(new_secs[sec]))
            if renames:
                expected.append({"kind": "node_renamed_stable_id", "detail": renames})

    all_secs = list(dict.fromkeys(old_order + new_order))
    for sec in all_secs:
        ol = list(old_secs.get(sec, []))
        nl = list(new_secs.get(sec, []))
        if ol == nl:
            continue
        sec_low = sec.lower()
        # Rules section
        if "rule" in sec_low or "filter_local" in sec_low:
            prepended, rem_new, removed_direct, rem_old = _split_center_direct_rules(ol, nl, center_hosts)
            if prepended:
                expected.append({"kind": "center_host_rule_prepended", "section": sec, "detail": prepended})
            if removed_direct:
                expected.append({"kind": "center_host_direct_removed", "section": sec, "detail": removed_direct})
            if rem_old != rem_new:
                unexpected.append({
                    "kind": "ini_rules_changed",
                    "section": sec,
                    "diff": _snippet_diff("\n".join(rem_old), "\n".join(rem_new), token_map),
                })
            continue

        # Policy / Proxy Group section
        if "group" in sec_low or "policy" in sec_low:
            def split_group(line: str) -> tuple[str, str]:
                if "=" in line:
                    n, r = line.split("=", 1)
                    return n.strip(), r.strip()
                return line, ""
            og_map = dict(split_group(l) for l in ol)
            ng_map = dict(split_group(l) for l in nl)
            if CENTER_DIRECT_GROUP in ng_map and CENTER_DIRECT_GROUP not in og_map:
                val = ng_map.pop(CENTER_DIRECT_GROUP)
                expected.append({"kind": "center_direct_group_added", "section": sec, "detail": f"{CENTER_DIRECT_GROUP} = {val}"})
            for gname in sorted(set(og_map) | set(ng_map)):
                ov, nv = og_map.get(gname), ng_map.get(gname)
                if ov is None or nv is None:
                    unexpected.append({"kind": "ini_group_added_or_removed", "section": sec, "group": gname, "in_old": ov is not None, "in_new": nv is not None})
                    continue
                o_parts = [_apply_renames(p.strip(), renames) for p in ov.split(",")]
                n_parts = [p.strip() for p in nv.split(",")]
                if o_parts != n_parts:
                    if gname in AUTO_GROUPS and o_parts[:1] == n_parts[:1]:
                        o_kv = sorted(p for p in o_parts if "=" in p)
                        n_kv = sorted(p for p in n_parts if "=" in p)
                        if o_kv == n_kv:
                            o_mem = [p for p in o_parts[1:] if "=" not in p]
                            n_mem = [p for p in n_parts[1:] if "=" not in p]
                            expected.append({
                                "kind": "group_membership_eligibility_fix",
                                "section": sec,
                                "group": gname,
                                "added": [m for m in n_mem if m not in o_mem],
                                "removed": [m for m in o_mem if m not in n_mem],
                            })
                            continue
                    unexpected.append({
                        "kind": "ini_group_changed",
                        "section": sec,
                        "group": gname,
                        "diff": _snippet_diff(ov, nv, token_map),
                    })
            continue

        # [General] skip-proxy / bypass / always-real-ip stripping
        if sec_low in ("[general]", "[mitm]", "[host]", ""):
            if ol != nl:
                def strip_hosts_from_kv(lines: list[str]) -> tuple[list[str], list[str]]:
                    out = []
                    stripped = []
                    for l in lines:
                        if "=" in l:
                            k, v = l.split("=", 1)
                            lk = k.strip().lower()
                            if lk in ("skip-proxy", "tun-excluded-routes", "always-real-ip", "bypass-tun", "bypass-system"):
                                items = [x.strip() for x in v.split(",")]
                                keep = [x for x in items if not _matches_center_host(x, center_hosts)]
                                drop = [x for x in items if _matches_center_host(x, center_hosts)]
                                if drop:
                                    stripped.extend(f"{lk}:{x}" for x in drop)
                                    out.append(f"{k.strip()} = {', '.join(keep)}")
                                    continue
                        out.append(l)
                    return out, stripped
                ol_s, stripped = strip_hosts_from_kv(ol)
                if stripped and ol_s == nl:
                    expected.append({"kind": "center_host_direct_removed", "section": sec, "detail": stripped})
                    continue
                unexpected.append({
                    "kind": "ini_section_changed",
                    "section": sec,
                    "diff": _snippet_diff("\n".join(ol), "\n".join(nl), token_map),
                })
            continue

        # [Proxy] / [server_local] after applying rename
        if sec in ("[Proxy]", "[server_local]") and renames:
            ol_ren = []
            for l in ol:
                if "=" in l:
                    n, r = l.split("=", 1)
                    ol_ren.append(f"{_apply_renames(n.strip(), renames)} = {r.strip()}")
                else:
                    ol_ren.append(l)
            if ol_ren == nl:
                continue

        unexpected.append({
            "kind": "ini_section_changed",
            "section": sec,
            "diff": _snippet_diff("\n".join(ol), "\n".join(nl), token_map),
        })

    return {"expected": expected, "unexpected": unexpected, "renames": renames}
