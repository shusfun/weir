"""sing-box JSON subscription diffing for render-diff."""
from __future__ import annotations

import copy
import json

from render_diff_normalize import (
    AUTO_GROUPS,
    CENTER_DIRECT_GROUP,
    _apply_renames,
    _build_rename_map,
    _matches_center_host,
    _snippet_diff,
    _stable_canonical_json,
)
from render_diff_redact import redact_obj


def _singbox_node_key(ob: dict) -> str:
    return json.dumps({k: v for k, v in ob.items() if k != "tag"}, sort_keys=True, ensure_ascii=False)


def _singbox_rule_matches_center_direct(rule: dict, center_hosts: set[str]) -> bool:
    if rule.get("outbound") != CENTER_DIRECT_GROUP:
        return False
    domains = rule.get("domain") or []
    cidrs = rule.get("ip_cidr") or []
    vals = list(domains) + list(cidrs)
    return bool(vals) and all(_matches_center_host(str(v), center_hosts) for v in vals)


def _singbox_rule_strip_center_direct(rule: dict, center_hosts: set[str]) -> tuple[dict | None, list[str]]:
    if rule.get("outbound") != "direct" and rule.get("action") != "route":
        return rule, []
    if rule.get("outbound") != "direct":
        return rule, []
    cp = copy.deepcopy(rule)
    removed = []
    for k in ("domain", "ip_cidr", "domain_suffix"):
        if isinstance(cp.get(k), list):
            kept = []
            for v in cp[k]:
                if _matches_center_host(str(v), center_hosts):
                    removed.append(f"{k}:{v}")
                else:
                    kept.append(v)
            if kept:
                cp[k] = kept
            else:
                cp.pop(k, None)
    # Remove rule if it became empty of matchers
    matchers = set(cp.keys()) - {"outbound", "action"}
    if removed and not matchers:
        return None, removed
    return cp, removed


def _diff_singbox(old_raw: str, new_raw: str, center_hosts: set[str], token_map: dict[str, str]) -> dict:
    old = json.loads(old_raw)
    new = json.loads(new_raw)
    expected = []
    unexpected = []
    renames = {}

    # http_clients detour removed
    old_hc = copy.deepcopy(old.get("http_clients"))
    new_hc = copy.deepcopy(new.get("http_clients"))
    if old_hc != new_hc and isinstance(old_hc, list) and isinstance(new_hc, list):
        norm_old = []
        removed_detours = []
        for item in old_hc:
            if isinstance(item, dict) and item.get("detour") == "direct":
                it = dict(item)
                it.pop("detour")
                removed_detours.append(item.get("tag", ""))
                norm_old.append(it)
            else:
                norm_old.append(item)
        if removed_detours and norm_old == new_hc:
            expected.append({"kind": "singbox_http_client_detour_removed", "tags": removed_detours})
            old["http_clients"] = new_hc

    # Outbounds: separate leaf nodes vs group outbounds
    group_types = {"selector", "urltest"}
    old_obs = list(old.get("outbounds") or [])
    new_obs = list(new.get("outbounds") or [])
    old_leaves = [o for o in old_obs if isinstance(o, dict) and o.get("type") not in group_types]
    new_leaves = [o for o in new_obs if isinstance(o, dict) and o.get("type") not in group_types]
    renames = _build_rename_map(
        [(_singbox_node_key(o), str(o.get("tag", ""))) for o in old_leaves],
        [(_singbox_node_key(o), str(o.get("tag", ""))) for o in new_leaves],
    )
    if renames:
        expected.append({"kind": "node_renamed_stable_id", "detail": renames})

    old_l_norm = []
    for o in old_leaves:
        cp = copy.deepcopy(o)
        cp["tag"] = _apply_renames(str(cp.get("tag", "")), renames)
        old_l_norm.append(cp)
    old_l_map = {str(o.get("tag", "")): o for o in old_l_norm}
    new_l_map = {str(o.get("tag", "")): o for o in new_leaves}
    if old_l_map != new_l_map:
        unexpected.append({
            "kind": "outbounds_changed",
            "only_old": sorted(set(old_l_map) - set(new_l_map)),
            "only_new": sorted(set(new_l_map) - set(old_l_map)),
            "changed": sorted(k for k in set(old_l_map) & set(new_l_map) if old_l_map[k] != new_l_map[k]),
        })

    old_grps = {str(o.get("tag", "")): o for o in old_obs if isinstance(o, dict) and o.get("type") in group_types}
    new_grps = {str(o.get("tag", "")): o for o in new_obs if isinstance(o, dict) and o.get("type") in group_types}
    if CENTER_DIRECT_GROUP in new_grps and CENTER_DIRECT_GROUP not in old_grps:
        cg = new_grps.pop(CENTER_DIRECT_GROUP)
        expected.append({"kind": "center_direct_group_added", "detail": cg})
    for gname in sorted(set(old_grps) | set(new_grps)):
        og = copy.deepcopy(old_grps.get(gname))
        ng = copy.deepcopy(new_grps.get(gname))
        if og is None or ng is None:
            unexpected.append({"kind": "group_added_or_removed", "group": gname, "in_old": og is not None, "in_new": ng is not None})
            continue
        if isinstance(og.get("outbounds"), list):
            og["outbounds"] = [_apply_renames(str(x), renames) for x in og["outbounds"]]
        if og != ng:
            og_rest = {k: v for k, v in og.items() if k != "outbounds"}
            ng_rest = {k: v for k, v in ng.items() if k != "outbounds"}
            if og_rest == ng_rest and gname in AUTO_GROUPS:
                om, nm = og.get("outbounds") or [], ng.get("outbounds") or []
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

    # Route rules
    old_route = copy.deepcopy(old.get("route") or {})
    new_route = copy.deepcopy(new.get("route") or {})
    old_rules = list(old_route.pop("rules", []) or [])
    new_rules = list(new_route.pop("rules", []) or [])
    rem_new_rules = []
    prepended_real = []
    for r in new_rules:
        if isinstance(r, dict) and _singbox_rule_matches_center_direct(r, center_hosts):
            prepended_real.append(r)
        else:
            rem_new_rules.append(r)
    if prepended_real:
        expected.append({"kind": "center_host_rule_prepended", "detail": prepended_real})
    rem_old_rules = []
    removed_direct = []
    for r in old_rules:
        if isinstance(r, dict):
            kept, rem = _singbox_rule_strip_center_direct(r, center_hosts)
            if rem:
                removed_direct.extend(rem)
            if kept is not None:
                rem_old_rules.append(kept)
        else:
            rem_old_rules.append(r)
    if removed_direct:
        expected.append({"kind": "center_host_direct_removed", "section": "route.rules", "detail": removed_direct})
    if rem_old_rules != rem_new_rules:
        unexpected.append({
            "kind": "route_rules_changed",
            "diff": _snippet_diff(_stable_canonical_json(redact_obj(rem_old_rules, token_map)), _stable_canonical_json(redact_obj(rem_new_rules, token_map)), token_map),
        })
    if old_route != new_route:
        unexpected.append({
            "kind": "route_other_changed",
            "diff": _snippet_diff(_stable_canonical_json(redact_obj(old_route, token_map)), _stable_canonical_json(redact_obj(new_route, token_map)), token_map),
        })

    # Remaining top-level keys (strip matching center hosts from dns.rules where appropriate)
    old_dns = copy.deepcopy(old.get("dns") or {})
    new_dns = copy.deepcopy(new.get("dns") or {})
    if old_dns != new_dns:
        od_r = list(old_dns.get("rules") or [])
        nd_r = list(new_dns.get("rules") or [])
        stripped = []
        od_kept = []
        for r in od_r:
            if isinstance(r, dict):
                cp = copy.deepcopy(r)
                for k in ("domain", "domain_suffix", "ip_cidr"):
                    if isinstance(cp.get(k), list):
                        keep = [v for v in cp[k] if not _matches_center_host(str(v), center_hosts)]
                        drop = [v for v in cp[k] if _matches_center_host(str(v), center_hosts)]
                        if drop:
                            stripped.extend(f"{k}:{v}" for v in drop)
                            if keep:
                                cp[k] = keep
                            else:
                                cp.pop(k, None)
                matchers = set(cp.keys()) - {"server", "action", "strategy", "rewrite_ttl", "disable_cache"}
                if stripped and not matchers and set(r.keys()) - set(cp.keys()):
                    continue
                od_kept.append(cp)
            else:
                od_kept.append(r)
        if stripped and od_kept == nd_r:
            expected.append({"kind": "center_host_direct_removed", "section": "dns.rules", "detail": stripped})
            old_dns["rules"] = nd_r
        if old_dns != new_dns:
            unexpected.append({
                "kind": "dns_changed",
                "diff": _snippet_diff(_stable_canonical_json(redact_obj(old_dns, token_map)), _stable_canonical_json(redact_obj(new_dns, token_map)), token_map),
            })

    skip = {"outbounds", "route", "dns", "http_clients"}
    for k in sorted((set(old) | set(new)) - skip):
        if old.get(k) != new.get(k):
            unexpected.append({
                "kind": f"top_key_changed:{k}",
                "diff": _snippet_diff(_stable_canonical_json(redact_obj(old.get(k), token_map)), _stable_canonical_json(redact_obj(new.get(k), token_map)), token_map),
            })

    return {"expected": expected, "unexpected": unexpected, "renames": renames}
