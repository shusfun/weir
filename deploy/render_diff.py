"""Pure normalization, secret redaction, and diff classification for subscription renders."""
from __future__ import annotations

from collections.abc import Iterable

from render_diff_clash import _diff_clash
from render_diff_formats import _diff_base64, _diff_ini, _diff_weir
from render_diff_normalize import (
    AUTO_GROUPS,
    CENTER_DIRECT_GROUP,
    EXPECTED_SINGBOX_CENTER_WARNING,
    EXPECTED_TARGETS,
    INI_TARGETS,
    ParsedRule,
    _matches_center_host,
    _parse_csv_rule,
)
from render_diff_redact import assert_no_leaks, collect_raw_secrets, redact_obj, redact_text
from render_diff_singbox import _diff_singbox


def parse_targets(raw: str) -> list[str]:
    targets = [t.strip() for t in raw.split(",") if t.strip()]
    if not targets:
        raise ValueError(f"no render targets specified in {raw!r} (expected non-empty subset of {', '.join(EXPECTED_TARGETS)})")
    unknown = [t for t in targets if t not in EXPECTED_TARGETS]
    if unknown:
        raise ValueError(f"unsupported render targets: {unknown} (expected subset of {', '.join(EXPECTED_TARGETS)})")
    return targets


def _check_preserved_domains(old_text: str, new_text: str, preserved_domains: Iterable[str] = ()) -> list[str]:
    issues = []
    for raw in preserved_domains:
        needle = raw.strip().lower()
        if not needle:
            continue
        old_lines = [l.strip() for l in old_text.splitlines() if needle in l.lower()]
        new_lines = [l.strip() for l in new_text.splitlines() if needle in l.lower()]
        if old_lines != new_lines:
            issues.append(f"{needle}: old={old_lines[:5]} new={new_lines[:5]}")
    return issues


def compare_render(
    target: str,
    old_raw: str,
    new_raw: str,
    center_hosts: set[str],
    token_map: dict[str, str] | None = None,
    preserved_domains: Iterable[str] = (),
) -> dict:
    if target == "clash":
        dispatch = lambda tmap: _diff_clash(old_raw, new_raw, center_hosts, tmap)
    elif target == "singbox":
        dispatch = lambda tmap: _diff_singbox(old_raw, new_raw, center_hosts, tmap)
    elif target == "weir":
        dispatch = lambda tmap: _diff_weir(old_raw, new_raw, center_hosts, tmap)
    elif target == "base64":
        dispatch = lambda tmap: _diff_base64(old_raw, new_raw, tmap)
    elif target in INI_TARGETS:
        dispatch = lambda tmap: _diff_ini(old_raw, new_raw, center_hosts, tmap)
    else:
        raise ValueError(f"unsupported render target: {target!r} (expected one of {', '.join(EXPECTED_TARGETS)})")

    if old_raw == new_raw:
        return {"identical": True, "expected": [], "unexpected": [], "renames": {}, "preserved_domain_issues": []}

    tmap = token_map or {}
    preserved_domain_issues = _check_preserved_domains(old_raw, new_raw, preserved_domains)
    res = dispatch(tmap)

    if preserved_domain_issues:
        res["unexpected"].append({"kind": "preserved_domain_changed", "detail": preserved_domain_issues})
    res["identical"] = not res["expected"] and not res["unexpected"]
    res["preserved_domain_issues"] = preserved_domain_issues
    return res


__all__ = [
    "AUTO_GROUPS",
    "CENTER_DIRECT_GROUP",
    "EXPECTED_SINGBOX_CENTER_WARNING",
    "EXPECTED_TARGETS",
    "INI_TARGETS",
    "ParsedRule",
    "_matches_center_host",
    "_parse_csv_rule",
    "assert_no_leaks",
    "collect_raw_secrets",
    "compare_render",
    "parse_targets",
    "redact_obj",
    "redact_text",
]
