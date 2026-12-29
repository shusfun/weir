"""Secret extraction, redaction, and leak-gate checks for render-diff outputs."""
from __future__ import annotations

import base64
import json
import re
from urllib.parse import parse_qsl, urlencode, urlsplit, urlunsplit

UUID_RE = re.compile(r"\b[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}\b")
SUB_TOKEN_PATH_RE = re.compile(r"(/sub/)(?!<TOKEN)[^/?#\s\"',]+")
PRIVATE_KEY_BLOCK_RE = re.compile(r"-----BEGIN [A-Z ]*PRIVATE KEY-----.*?-----END [A-Z ]*PRIVATE KEY-----", re.S)
KV_SECRET_RE = re.compile(
    r"(?i)((?:password|passwd|uuid|token|auth_str|auth-str|auth|psk|private_key|private-key|"
    r"public_key|public-key|short_id|short-id|pre_shared_key|pre-shared-key|"
    r"obfs_password|obfs-password|secret|api_key|api-key|client_secret)\s*[:=]\s*)"
    r"(\"[^\"]*\"|'[^']*'|[^\s,;&\"'\}]+)"
)
URI_SECRET_QUERY_KEYS = {
    "password", "passwd", "uuid", "token", "auth", "auth_str", "psk",
    "private_key", "private-key", "public_key", "public-key", "pbk",
    "short_id", "short-id", "sid", "spx", "obfs-password", "obfs_password",
    "secret", "pre_shared_key", "pre-shared-key",
}
DICT_SECRET_KEYS = {
    "password", "passwd", "uuid", "token", "auth", "auth_str", "auth-str",
    "psk", "private_key", "private-key", "public_key", "public-key",
    "short_id", "short-id", "pre_shared_key", "pre-shared-key",
    "obfs_password", "obfs-password", "secret", "api_key", "api-key",
    "client_secret", "authorization",
}
URI_SCHEMES = (
    "vless://", "vmess://", "trojan://", "ss://", "ssr://",
    "hysteria2://", "hy2://", "tuic://", "anytls://", "socks://", "socks5://",
)
INLINE_URI_RE = re.compile(
    r"(?i)\b(?:vless|vmess|trojan|ssr?|hysteria2|hy2|tuic|anytls|socks5?)://[^\s\"',;\]\)]+"
)
# INI proxy lines (Surge / Shadowrocket / Loon / QuanX / Egern) carry positional credentials after host, port.
INI_PROXY_CRED_RE = re.compile(
    r"(?i)(=\s*(?:hysteria2|hy2|trojan|vless|tuic|anytls|socks5?)\s*,\s*[^,\s]+\s*,\s*\d+\s*,\s*)([^,\r\n]+)"
)
INI_SS_CRED_RE = re.compile(
    r"(?i)(=\s*(?:shadowsocks|ss)\s*,\s*[^,\s]+\s*,\s*\d+\s*,\s*[^,\s]+\s*,\s*)([^,\r\n]+)"
)
INI_VMESS_CRED_RE = re.compile(
    r"(?i)(=\s*vmess\s*,\s*[^,\s]+\s*,\s*\d+\s*,\s*[^,\s]+\s*,\s*)([^,\r\n]+)"
)
QUANX_PROXY_CRED_RE = re.compile(
    r"(?i)(?:password|passwd|auth)\s*=\s*([^,\s;\r\n]+)"
)


def collect_raw_secrets(text: str, extra_secrets: set[str] | None = None) -> set[str]:
    """Extract high-entropy credential strings from raw config text for leak verification."""
    found = set(extra_secrets or ())
    for m in UUID_RE.finditer(text):
        found.add(m.group(0))
    for m in KV_SECRET_RE.finditer(text):
        val = m.group(2).strip().strip("\"'")
        if len(val) >= 8 and not val.startswith("<") and val.lower() not in ("true", "false", "null", "none"):
            found.add(val)
    return found


def _redact_uri(uri: str) -> str:
    stripped = uri.strip()
    # Normalize Go json.Marshal HTML-escaped ampersands so query params parse reliably.
    has_escaped_amp = "\\u0026" in stripped
    work_uri = stripped.replace("\\u0026", "&") if has_escaped_amp else stripped
    if work_uri.lower().startswith("vmess://"):
        payload = work_uri[8:].split("#", 1)[0]
        frag = "#" + work_uri.split("#", 1)[1] if "#" in work_uri else ""
        pad = "=" * (-len(payload) % 4)
        try:
            decoded = json.loads(base64.urlsafe_b64decode(payload + pad).decode("utf-8"))
            if isinstance(decoded, dict):
                for k in ("id", "aid", "password", "token", "secret", "pbk", "sid"):
                    if k in decoded and decoded[k] not in ("", None, 0, "0"):
                        decoded[k] = "<REDACTED>"
                return f"vmess://{json.dumps(decoded, sort_keys=True, ensure_ascii=False)}{frag}"
        except Exception:
            return f"vmess://<REDACTED>{frag}"
    if work_uri.lower().startswith("ss://") and "@" in work_uri:
        head, tail = work_uri[5:].split("@", 1)
        frag = ""
        if "#" in tail:
            tail, f = tail.split("#", 1)
            frag = "#" + f
        method = "ss"
        if ":" in head:
            method = head.split(":", 1)[0]
        else:
            pad = "=" * (-len(head) % 4)
            try:
                dec = base64.urlsafe_b64decode(head + pad).decode("utf-8", errors="ignore")
                if ":" in dec:
                    method = dec.split(":", 1)[0]
            except Exception:
                pass
        return f"ss://{method}:<REDACTED>@{tail}{frag}"
    try:
        parts = urlsplit(work_uri)
        if not parts.scheme:
            return work_uri
        netloc = parts.netloc
        if "@" in netloc:
            _, hostpart = netloc.rsplit("@", 1)
            netloc = f"<REDACTED>@{hostpart}"
        q_pairs = []
        for k, v in parse_qsl(parts.query, keep_blank_values=True):
            if k.lower() in URI_SECRET_QUERY_KEYS and v:
                q_pairs.append((k, "<REDACTED>"))
            else:
                q_pairs.append((k, v))
        query = urlencode(q_pairs, doseq=True) if q_pairs else ""
        return urlunsplit((parts.scheme, netloc, parts.path, query, parts.fragment))
    except Exception:
        return f"{work_uri.split(':', 1)[0]}://<REDACTED>"


def redact_text(text: str, token_map: dict[str, str] | None = None, extra_secrets: set[str] | None = None) -> str:
    if not text:
        return text
    out = PRIVATE_KEY_BLOCK_RE.sub("<PRIVATE_KEY_REDACTED>", text)
    if token_map:
        for tok, label in sorted(token_map.items(), key=lambda kv: -len(kv[0])):
            if tok:
                out = out.replace(tok, label)
    out = SUB_TOKEN_PATH_RE.sub(r"\1<TOKEN>", out)
    # Redact inline URIs anywhere in the text (including JSON strings and unified diffs).
    out = INLINE_URI_RE.sub(lambda m: _redact_uri(m.group(0)), out)
    # Redact positional credentials in INI proxy lines (Loon/Surge/Shadowrocket/QuanX/Egern).
    out = INI_SS_CRED_RE.sub(r"\1<REDACTED>", out)
    out = INI_VMESS_CRED_RE.sub(r"\1<REDACTED>", out)
    out = INI_PROXY_CRED_RE.sub(
        lambda m: m.group(0) if "=" in m.group(2) else f"{m.group(1)}<REDACTED>",
        out,
    )
    out = QUANX_PROXY_CRED_RE.sub(
        lambda m: m.group(0).replace(m.group(1), "<REDACTED>") if not m.group(1).startswith("<") else m.group(0),
        out,
    )
    out = UUID_RE.sub("<UUID>", out)
    out = KV_SECRET_RE.sub(r"\1<REDACTED>", out)
    if extra_secrets:
        for s in sorted(extra_secrets, key=len, reverse=True):
            if s and len(s) >= 8 and not s.startswith("<"):
                out = out.replace(s, "<REDACTED>")
    return out


def redact_obj(obj, token_map: dict[str, str] | None = None, extra_secrets: set[str] | None = None):
    if isinstance(obj, dict):
        res = {}
        for k, v in obj.items():
            lk = str(k).lower()
            if lk in DICT_SECRET_KEYS and isinstance(v, str) and v:
                res[k] = "<REDACTED>"
            elif lk == "uri" and isinstance(v, str):
                res[k] = redact_text(_redact_uri(v), token_map, extra_secrets)
            elif lk == "password" and v not in ("", None):
                res[k] = "<REDACTED>"
            else:
                res[k] = redact_obj(v, token_map, extra_secrets)
        return res
    if isinstance(obj, list):
        return [redact_obj(x, token_map, extra_secrets) for x in obj]
    if isinstance(obj, str):
        return redact_text(obj, token_map, extra_secrets)
    return obj


def assert_no_leaks(text: str, forbidden: set[str]) -> list[str]:
    leaks = []
    for item in forbidden:
        if item and len(item) >= 8 and item in text:
            leaks.append(f"len={len(item)}")
    return leaks
