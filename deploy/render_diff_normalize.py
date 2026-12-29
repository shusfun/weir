"""Normalization, protected-host matching, CSV rule parsing, and rename helpers."""
from __future__ import annotations

import base64
from dataclasses import dataclass
import difflib
import ipaddress
import json
import re
from urllib.parse import unquote

from render_diff_redact import redact_text

CENTER_DIRECT_GROUP = "中心直达"
AUTO_GROUPS = ("自动选择", "AI 专线 · 主备切换")
INI_TARGETS = ("shadowrocket", "surge", "loon", "quanx", "egern")
EXPECTED_TARGETS = ("base64", "clash", "singbox", *INI_TARGETS, "weir")
EXPECTED_SINGBOX_CENTER_WARNING = "sing-box 不支持 fallback，『中心直达』按测速择优"

NO_VALUE_RULE_KINDS = frozenset({"MATCH", "FINAL"})
DOMAIN_RULE_KINDS = frozenset({"DOMAIN", "HOST"})
CIDR_RULE_KINDS = frozenset({"IP-CIDR", "IP-CIDR6"})

# Ignore wall-clock generation timestamps in INI headers.
DYNAMIC_COMMENT_RE = re.compile(r"(?i)^[#;]\s*(?:generated(?:_at|\s+at)?|updated(?:_at|\s+at)?|生成时间|更新时间)\b")
MANAGED_CONFIG_TS_RE = re.compile(r"(?i)(#!MANAGED-CONFIG\s+)(\S+)")


@dataclass(frozen=True)
class ParsedRule:
    kind: str
    value: str
    policy: str
    options: tuple[str, ...] = ()


def _parse_protected_ip(raw: str) -> ipaddress.IPv4Address | ipaddress.IPv6Address | None:
    """Parse an IP literal matching internal/subout/protected_hosts.go:parseProtectedIP."""
    s = raw.strip()
    if len(s) >= 2 and s[0] == "[" and s[-1] == "]":
        s = s[1:-1]
    if not s or "%" in s:
        return None
    try:
        addr = ipaddress.ip_address(s)
    except ValueError:
        return None
    if isinstance(addr, ipaddress.IPv6Address) and addr.ipv4_mapped is not None:
        return addr.ipv4_mapped
    return addr


def _parse_exact_ip_or_cidr(raw: str) -> ipaddress.IPv4Address | ipaddress.IPv6Address | None:
    """Accept bare IPs or host prefixes (/32 IPv4, /128 IPv6, or IPv4-mapped /128) only."""
    s = raw.strip()
    if not s:
        return None
    addr = _parse_protected_ip(s)
    if addr is not None:
        return addr
    if "/" not in s:
        return None
    host_part, _ = s.split("/", 1)
    if "%" in host_part:
        return None
    try:
        net = ipaddress.ip_network(s, strict=False)
    except ValueError:
        return None
    addr = net.network_address
    bits = net.prefixlen
    if isinstance(addr, ipaddress.IPv6Address) and addr.ipv4_mapped is not None and bits >= 96:
        addr = addr.ipv4_mapped
        bits -= 96
    if bits != addr.max_prefixlen:
        return None
    return addr


def _normalize_host(value: str) -> str:
    s = value.strip()
    if not s:
        return ""
    addr = _parse_protected_ip(s)
    if addr is not None:
        return str(addr)
    return s.lower().rstrip(".")


def _split_rule_fields(text: str) -> list[str]:
    fields: list[str] = []
    start = 0
    depth = 0
    for idx, ch in enumerate(text):
        if ch == "(":
            depth += 1
        elif ch == ")":
            depth -= 1
            if depth < 0:
                raise ValueError(f"unbalanced parentheses in rule: {text!r}")
        elif ch == "," and depth == 0:
            fields.append(text[start:idx].strip())
            start = idx + 1
    if depth != 0:
        raise ValueError(f"unbalanced parentheses in rule: {text!r}")
    fields.append(text[start:].strip())
    return fields


def _parse_csv_rule(rule: str) -> ParsedRule | None:
    """Parse a Clash/INI CSV rule line by rule kind; return None for blank/comment lines."""
    text = rule.strip()
    if not text or text.startswith(("#", ";")):
        return None
    parts = _split_rule_fields(text)
    kind = parts[0].upper()
    if not kind:
        raise ValueError(f"invalid empty rule kind: {text!r}")
    if kind in NO_VALUE_RULE_KINDS:
        if len(parts) < 2 or not parts[1]:
            raise ValueError(f"invalid {kind} rule field count: {text!r}")
        return ParsedRule(kind=kind, value="", policy=parts[1], options=tuple(parts[2:]))
    if len(parts) < 3 or not parts[1] or not parts[2]:
        raise ValueError(f"invalid {kind} rule field count: {text!r}")
    return ParsedRule(kind=kind, value=parts[1], policy=parts[2], options=tuple(parts[3:]))


def _host_sets(center_hosts: set[str]) -> tuple[set[str], set[ipaddress.IPv4Address | ipaddress.IPv6Address]]:
    norm_hosts: set[str] = set()
    host_ips: set[ipaddress.IPv4Address | ipaddress.IPv6Address] = set()
    for raw in center_hosts:
        if not raw:
            continue
        ip = _parse_protected_ip(raw)
        if ip is not None:
            host_ips.add(ip)
            norm_hosts.add(str(ip))
        else:
            norm = _normalize_host(raw)
            if norm:
                norm_hosts.add(norm)
    return norm_hosts, host_ips


def _rule_matches_center_host(rule: ParsedRule, center_hosts: set[str]) -> bool:
    if not center_hosts or rule.kind in NO_VALUE_RULE_KINDS:
        return False
    norm_hosts, host_ips = _host_sets(center_hosts)
    if rule.kind in DOMAIN_RULE_KINDS:
        return _normalize_host(rule.value) in norm_hosts
    if rule.kind in CIDR_RULE_KINDS:
        target = _parse_exact_ip_or_cidr(rule.value)
        return target is not None and target in host_ips
    return False


def _matches_center_host(rule_kind_or_text: str | ParsedRule, center_hosts: set[str]) -> bool:
    if not center_hosts:
        return False
    if isinstance(rule_kind_or_text, ParsedRule):
        return _rule_matches_center_host(rule_kind_or_text, center_hosts)
    text = rule_kind_or_text.strip()
    if not text:
        return False
    if "," in text:
        parsed = _parse_csv_rule(text)
        return parsed is not None and _rule_matches_center_host(parsed, center_hosts)
    norm_hosts, host_ips = _host_sets(center_hosts)
    if "/" in text:
        target = _parse_exact_ip_or_cidr(text)
        return target is not None and target in host_ips
    ip = _parse_protected_ip(text)
    if ip is not None:
        return ip in host_ips
    return _normalize_host(text) in norm_hosts


def _split_center_direct_rules(
    old_rules: list,
    new_rules: list,
    center_hosts: set[str],
) -> tuple[list[str], list[str], list[str], list[str]]:
    """Extract prepended center-direct rules from new_rules and removed DIRECT rules from old_rules."""
    prepended: list[str] = []
    idx = 0
    while idx < len(new_rules):
        rule_text = str(new_rules[idx])
        parsed = _parse_csv_rule(rule_text)
        if parsed is not None and parsed.policy == CENTER_DIRECT_GROUP and _rule_matches_center_host(parsed, center_hosts):
            prepended.append(rule_text)
            idx += 1
        else:
            break
    rem_new = [str(r) for r in new_rules[idx:]]
    removed_direct: list[str] = []
    rem_old: list[str] = []
    for raw in old_rules:
        rule_text = str(raw)
        parsed = _parse_csv_rule(rule_text)
        if parsed is not None and parsed.policy.upper() == "DIRECT" and _rule_matches_center_host(parsed, center_hosts):
            removed_direct.append(rule_text)
        else:
            rem_old.append(rule_text)
    return prepended, rem_new, removed_direct, rem_old


def _stable_canonical_json(obj) -> str:
    return json.dumps(obj, ensure_ascii=False, sort_keys=True, indent=2)


def _node_endpoint_key(node: dict) -> str:
    # Identity key ignoring display name so we can pair renamed nodes cleanly.
    if "uri" in node and isinstance(node["uri"], str):
        return node["uri"].split("#", 1)[0]
    keys = ("type", "server", "port", "uuid", "password", "network", "tls", "servername", "sni", "cipher")
    return json.dumps({k: node.get(k) for k in keys if k in node}, sort_keys=True, ensure_ascii=False)


def _uri_endpoint_key(uri: str) -> tuple[str, str]:
    s = uri.strip()
    if s.lower().startswith("vmess://"):
        payload = s[8:].split("#", 1)[0]
        pad = "=" * (-len(payload) % 4)
        try:
            d = json.loads(base64.urlsafe_b64decode(payload + pad).decode("utf-8"))
            name = str(d.pop("ps", ""))
            return json.dumps(d, sort_keys=True, ensure_ascii=False), name
        except Exception:
            return s, ""
    if "#" in s:
        base, frag = s.split("#", 1)
        return base, unquote(frag)
    return s, ""


def _build_rename_map(old_pairs: list[tuple[str, str]], new_pairs: list[tuple[str, str]]) -> dict[str, str]:
    old_by_ep: dict[str, list[str]] = {}
    for ep, name in old_pairs:
        old_by_ep.setdefault(ep, []).append(name)
    new_by_ep: dict[str, list[str]] = {}
    for ep, name in new_pairs:
        new_by_ep.setdefault(ep, []).append(name)
    renames = {}
    for ep, old_names in old_by_ep.items():
        new_names = new_by_ep.get(ep, [])
        if len(old_names) == len(new_names):
            for o, n in zip(old_names, new_names):
                if o != n:
                    renames[o] = n
    return renames


def _apply_renames(name: str, renames: dict[str, str]) -> str:
    return renames.get(name, name)


def _parse_ini_sections(text: str) -> list[tuple[str, list[str]]]:
    sections: list[tuple[str, list[str]]] = []
    cur_name = ""
    cur_lines: list[str] = []
    for raw_line in text.splitlines():
        line = raw_line.strip()
        if not line or DYNAMIC_COMMENT_RE.match(line):
            continue
        if line.startswith("[") and line.endswith("]") and len(line) > 2:
            if cur_name or cur_lines:
                sections.append((cur_name, cur_lines))
            cur_name = line
            cur_lines = []
        else:
            cur_lines.append(line)
    if cur_name or cur_lines:
        sections.append((cur_name, cur_lines))
    return sections


def _snippet_diff(old_str: str, new_str: str, token_map: dict[str, str] | None = None, limit: int = 80) -> list[str]:
    old_lines = redact_text(old_str, token_map).splitlines()
    new_lines = redact_text(new_str, token_map).splitlines()
    diff = list(difflib.unified_diff(old_lines, new_lines, fromfile="old", tofile="new", lineterm="", n=2))
    return diff[:limit]
