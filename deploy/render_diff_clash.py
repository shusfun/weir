"""Clash YAML subscription diffing for render-diff."""
from __future__ import annotations

import copy

from render_diff_normalize import (
    AUTO_GROUPS,
    CENTER_DIRECT_GROUP,
    _apply_renames,
    _build_rename_map,
    _matches_center_host,
    _node_endpoint_key,
    _snippet_diff,
    _split_center_direct_rules,
    _stable_canonical_json,
)
from render_diff_redact import redact_obj


def _diff_clash(old_raw: str, new_raw: str, center_hosts: set[str], token_map: dict[str, str]) -> dict:
    import yaml

    old = yaml.safe_load(old_raw) or {}
    new = yaml.safe_load(new_raw) or {}
    expected = []
    unexpected = []
    renames = {}

    if not isinstance(old, dict) or not isinstance(new, dict):
        if old != new:
            unexpected.append({"kind": "non_dict_diff", "diff": _snippet_diff(old_raw, new_raw, token_map)})
        return {"expected": expected, "unexpected": unexpected, "renames": renames}

    # 1. Proxies & renames
    old_proxies = old.get("proxies") or []
    new_proxies = new.get("proxies") or []
    old_pairs = [(_node_endpoint_key(p), str(p.get("name", ""))) for p in old_proxies if isinstance(p, dict)]
    new_pairs = [(_node_endpoint_key(p), str(p.get("name", ""))) for p in new_proxies if isinstance(p, dict)]
    renames = _build_rename_map(old_pairs, new_pairs)
    if renames:
        expected.append({"kind": "node_renamed_stable_id", "detail": renames})
    old_p_norm = []
    for p in old_proxies:
        if isinstance(p, dict):
            cp = copy.deepcopy(p)
            cp["name"] = _apply_renames(str(cp.get("name", "")), renames)
            old_p_norm.append(cp)
    old_p_map = {str(p.get("name", "")): p for p in old_p_norm}
    new_p_map = {str(p.get("name", "")): p for p in new_proxies if isinstance(p, dict)}
    if old_p_map != new_p_map:
        only_old = sorted(set(old_p_map) - set(new_p_map))
        only_new = sorted(set(new_p_map) - set(old_p_map))
        changed = sorted(k for k in set(old_p_map) & set(new_p_map) if old_p_map[k] != new_p_map[k])
        unexpected.append({
            "kind": "proxies_changed",
            "only_old": only_old,
            "only_new": only_new,
            "changed": changed,
            "diff": _snippet_diff(
                _stable_canonical_json(redact_obj([old_p_map[k] for k in changed], token_map)),
                _stable_canonical_json(redact_obj([new_p_map[k] for k in changed], token_map)),
                token_map,
            ) if changed else [],
        })
    elif [p.get("name") for p in old_p_norm] != [p.get("name") for p in new_proxies if isinstance(p, dict)]:
        unexpected.append({
            "kind": "proxies_order_changed",
            "diff": _snippet_diff(
                "\n".join(str(p.get("name")) for p in old_p_norm),
                "\n".join(str(p.get("name")) for p in new_proxies if isinstance(p, dict)),
                token_map,
            ),
        })

    # 2. Proxy groups
    old_groups = {str(g.get("name", "")): g for g in (old.get("proxy-groups") or []) if isinstance(g, dict)}
    new_groups = {str(g.get("name", "")): g for g in (new.get("proxy-groups") or []) if isinstance(g, dict)}
    if CENTER_DIRECT_GROUP in new_groups and CENTER_DIRECT_GROUP not in old_groups:
        cg = new_groups.pop(CENTER_DIRECT_GROUP)
        expected.append({
            "kind": "center_direct_group_added",
            "detail": {k: cg.get(k) for k in ("name", "type", "hidden", "proxies", "url", "interval", "expected-status", "timeout", "lazy")},
        })
    for gname in sorted(set(old_groups) | set(new_groups)):
        og = copy.deepcopy(old_groups.get(gname))
        ng = copy.deepcopy(new_groups.get(gname))
        if og is None or ng is None:
            unexpected.append({"kind": "proxy_group_added_or_removed", "group": gname, "in_old": og is not None, "in_new": ng is not None})
            continue
        if isinstance(og.get("proxies"), list):
            og["proxies"] = [_apply_renames(str(x), renames) for x in og["proxies"]]
        if og != ng:
            old_members = og.get("proxies") or []
            new_members = ng.get("proxies") or []
            og_rest = {k: v for k, v in og.items() if k != "proxies"}
            ng_rest = {k: v for k, v in ng.items() if k != "proxies"}
            if og_rest == ng_rest and gname in AUTO_GROUPS:
                added = [m for m in new_members if m not in old_members]
                removed = [m for m in old_members if m not in new_members]
                expected.append({
                    "kind": "group_membership_eligibility_fix",
                    "group": gname,
                    "added": added,
                    "removed": removed,
                })
            elif og_rest == ng_rest and set(old_members) == set(new_members):
                unexpected.append({
                    "kind": "group_member_order_changed",
                    "group": gname,
                    "diff": _snippet_diff("\n".join(old_members), "\n".join(new_members), token_map),
                })
            else:
                unexpected.append({
                    "kind": "proxy_group_changed",
                    "group": gname,
                    "diff": _snippet_diff(_stable_canonical_json(redact_obj(og, token_map)), _stable_canonical_json(redact_obj(ng, token_map)), token_map),
                })

    # 3. Rules
    prepended, rem_new_rules, removed_direct, rem_old_rules = _split_center_direct_rules(
        list(old.get("rules") or []),
        list(new.get("rules") or []),
        center_hosts,
    )
    if prepended:
        expected.append({"kind": "center_host_rule_prepended", "detail": prepended})
    if removed_direct:
        expected.append({"kind": "center_host_direct_removed", "section": "rules", "detail": removed_direct})
    if rem_old_rules != rem_new_rules:
        unexpected.append({
            "kind": "rules_changed",
            "diff": _snippet_diff("\n".join(rem_old_rules), "\n".join(rem_new_rules), token_map),
        })

    # 4. rule-providers
    old_rp = copy.deepcopy(old.get("rule-providers") or {})
    new_rp = copy.deepcopy(new.get("rule-providers") or {})
    if old_rp != new_rp:
        for k in sorted(set(old_rp) | set(new_rp)):
            ov, nv = old_rp.get(k), new_rp.get(k)
            if isinstance(ov, dict) and isinstance(nv, dict):
                ov_copy, nv_copy = dict(ov), dict(nv)
                if ov_copy.get("proxy") == "DIRECT" and nv_copy.get("proxy") == CENTER_DIRECT_GROUP:
                    ov_copy.pop("proxy", None)
                    nv_copy.pop("proxy", None)
                    if ov_copy == nv_copy:
                        expected.append({"kind": "clash_rule_provider_proxy_center_direct", "provider": k})
                        continue
            if ov != nv:
                unexpected.append({
                    "kind": "rule_provider_changed",
                    "provider": k,
                    "diff": _snippet_diff(_stable_canonical_json(redact_obj(ov, token_map)), _stable_canonical_json(redact_obj(nv, token_map)), token_map),
                })

    # 5. dns (fake-ip-filter & nameserver-policy) & tun (route-exclude-address)
    old_dns = copy.deepcopy(old.get("dns") or {})
    new_dns = copy.deepcopy(new.get("dns") or {})
    for list_key in ("fake-ip-filter",):
        ov = old_dns.get(list_key)
        nv = new_dns.get(list_key)
        if isinstance(ov, list):
            kept = [x for x in ov if not _matches_center_host(str(x), center_hosts)]
            removed = [x for x in ov if _matches_center_host(str(x), center_hosts)]
            if removed and kept == (nv or []):
                expected.append({"kind": "center_host_direct_removed", "section": f"dns.{list_key}", "detail": removed})
                old_dns.pop(list_key, None)
                new_dns.pop(list_key, None)
    for map_key in ("nameserver-policy",):
        ov = old_dns.get(map_key)
        nv = new_dns.get(map_key)
        if isinstance(ov, dict):
            removed = {k: v for k, v in ov.items() if _matches_center_host(str(k), center_hosts)}
            kept = {k: v for k, v in ov.items() if not _matches_center_host(str(k), center_hosts)}
            if removed and kept == (nv or {}):
                expected.append({"kind": "center_host_direct_removed", "section": f"dns.{map_key}", "detail": list(removed.keys())})
                old_dns.pop(map_key, None)
                new_dns.pop(map_key, None)
    if old_dns != new_dns:
        unexpected.append({
            "kind": "dns_changed",
            "diff": _snippet_diff(_stable_canonical_json(redact_obj(old_dns, token_map)), _stable_canonical_json(redact_obj(new_dns, token_map)), token_map),
        })

    # 6. Remaining top-level keys
    skip = {"proxies", "proxy-groups", "rules", "rule-providers", "dns"}
    for k in sorted((set(old) | set(new)) - skip):
        ov, nv = copy.deepcopy(old.get(k)), copy.deepcopy(new.get(k))
        if k == "tun" and isinstance(ov, dict) and isinstance(nv, dict):
            rea_old = ov.get("route-exclude-address")
            rea_new = nv.get("route-exclude-address")
            if isinstance(rea_old, list):
                removed = [x for x in rea_old if _matches_center_host(str(x), center_hosts)]
                kept = [x for x in rea_old if not _matches_center_host(str(x), center_hosts)]
                if removed and kept == (rea_new or []):
                    expected.append({"kind": "center_host_direct_removed", "section": "tun.route-exclude-address", "detail": removed})
                    ov.pop("route-exclude-address", None)
                    nv.pop("route-exclude-address", None)
        if ov != nv:
            unexpected.append({
                "kind": f"top_key_changed:{k}",
                "diff": _snippet_diff(_stable_canonical_json(redact_obj(ov, token_map)), _stable_canonical_json(redact_obj(nv, token_map)), token_map),
            })

    return {"expected": expected, "unexpected": unexpected, "renames": renames}
