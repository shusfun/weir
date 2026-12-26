"""Export a reviewed Git tree without sharing its objects or working directory."""
import argparse
import collections
import contextlib
import fnmatch
import hashlib
import io
import ipaddress
import json
import os
import pathlib
import posixpath
import re
import subprocess
import sys
import time
import urllib.parse
import uuid


OPERATION_ID = os.environ.get("WEIR_OPERATION_ID") or os.environ.get("GITHUB_RUN_ID") or uuid.uuid4().hex
START = "<!-- private-only:start -->"
END = "<!-- private-only:end -->"
MAX_SCAN_BYTES = 20 * 1024 * 1024
DENY_LIST_RELATIVE = pathlib.PurePosixPath("private/public-export-deny.json")
ALLOWED_DENY_KEYS = frozenset({"literals", "patterns", "ipv4_allow", "exempt_paths"})
# Container service user for Laya (/home/ollaya/ is inside the container image, not a local developer path).
ALLOWED_LOCAL_USERS = frozenset({"example", "ollaya", "user", "runner", "username"})

# Default non-sensitive IPv4 allowlist for public source scanning:
# private/reserved/documentation/loopback/link-local/CGNAT/benchmarking/multicast/IETF special-purpose,
# common public DNS resolver /24 blocks, test placeholders, and Cloudflare's published IPv4 ranges
# (source: https://www.cloudflare.com/ips-v4, checked 2026-12-26).
ALLOWED_IPV4_NETWORKS = tuple(ipaddress.IPv4Network(cidr) for cidr in (
    "0.0.0.0/8",
    "10.0.0.0/8",
    "100.64.0.0/10",
    "127.0.0.0/8",
    "169.254.0.0/16",
    "172.16.0.0/12",
    "192.0.0.0/24",
    "192.0.2.0/24",
    "192.88.99.0/24",
    "192.168.0.0/16",
    "198.18.0.0/15",
    "198.51.100.0/24",
    "203.0.113.0/24",
    "224.0.0.0/3",
    # Common public DNS resolver /24 blocks.
    "1.0.0.0/24",
    "1.1.1.0/24",
    "8.8.4.0/24",
    "8.8.8.0/24",
    "9.9.9.0/24",
    "114.114.114.0/24",
    "119.29.29.0/24",
    "223.5.5.0/24",
    "223.6.6.0/24",
    # Conventional test placeholder addresses.
    "1.2.3.0/24",
    "2.2.2.2/32",
    # Cloudflare IPv4 ranges (https://www.cloudflare.com/ips-v4).
    "103.21.244.0/22",
    "103.22.200.0/22",
    "103.31.4.0/22",
    "104.16.0.0/13",
    "104.24.0.0/14",
    "108.162.192.0/18",
    "131.0.72.0/22",
    "141.101.64.0/18",
    "162.158.0.0/15",
    "172.64.0.0/13",
    "173.245.48.0/20",
    "188.114.96.0/20",
    "190.93.240.0/20",
    "197.234.240.0/22",
    "198.41.128.0/17",
))

IPV4_RE = re.compile(r"(?<![\d.])(\d{1,3}(?:\.\d{1,3}){3})(?![\d.])")
VERSION_PREFIX_RE = re.compile(
    r"(?:(?<![A-Za-z0-9_])[vV]|(?i:\b(?:app_?version|schema_?version|api_?version|version|ver|windows\s+nt)\s*[:=\s\"']*)|(?:Mozilla|AppleWebKit|Chrome|Chromium|Safari|Firefox|Edg|OPR|Version|Android|CFNetwork|Darwin)/)$"
)
VERSION_SUFFIX_RE = re.compile(r"^(?:[-+](?:alpha|beta|rc|dev|pre|snapshot)[A-Za-z0-9.-]*)\b", re.IGNORECASE)
PRIVATE_KEY_RE = re.compile(r"-----BEGIN [A-Z0-9 ]{0,40}PRIVATE KEY-----")
WINDOWS_USER_PATH_RE = re.compile(r"(?<![A-Za-z0-9_])[A-Za-z]:(?P<sep>\\+|/)Users(?P=sep)([A-Za-z0-9._-]+)(?=\\|/)", re.IGNORECASE)
POSIX_USER_PATH_RE = re.compile(r"(?<![A-Za-z0-9_.-])(?<![A-Za-z0-9_.-]/)(?:/Users|/home)/([A-Za-z0-9._-]+)(?=/)")
DEV_EMAIL_DOMAIN_RE = re.compile(r"@dev\.test(?![A-Za-z0-9-]|(?:\.[A-Za-z0-9-]))", re.IGNORECASE)


def event(stage, **fields):
    print(json.dumps({"operation_id": OPERATION_ID, "stage": stage, **fields}, ensure_ascii=False), file=sys.stderr, flush=True)


@contextlib.contextmanager
def stage(name, **fields):
    started = time.monotonic()
    event(name, status="started", **fields)
    try:
        yield
    except BaseException as exc:
        event(name, status="failed", elapsed_ms=round((time.monotonic() - started) * 1000), error=str(exc), **fields)
        raise
    else:
        event(name, status="succeeded", elapsed_ms=round((time.monotonic() - started) * 1000), **fields)


def git(repo, *args, input=None):
    result = subprocess.run(["git", "-C", str(repo), *args], input=input, capture_output=True, check=False)
    if result.returncode:
        # Remote URLs can contain authentication material; do not echo arguments.
        raise ValueError("git operation failed: " + result.stderr.decode("utf-8", "replace").strip())
    return result.stdout


def policy():
    return json.loads(pathlib.Path(__file__).with_name("public-export.json").read_text(encoding="utf-8"))


def public_path(name, rules):
    path = pathlib.PurePosixPath(name)
    if path.is_absolute() or ".." in path.parts or "\\" in name or any(ord(c) < 32 for c in name):
        raise ValueError("unsafe source path")
    lowered = [part.casefold() for part in path.parts]
    if any(part in {p.casefold() for p in rules["private_directories"]} for part in lowered):
        return False
    if path.name.casefold() in {p.casefold() for p in rules["private_names"]}:
        return False
    folded_name_part = path.name.casefold()
    if (folded_name_part.startswith(".env") and folded_name_part != ".env.example") or path.suffix.casefold() in {".pem", ".key", ".p12", ".pyc"}:
        return False
    folded_path = name.casefold()
    if any(folded_path == p.casefold() or folded_path.startswith(p.casefold() + "/") for p in rules["private_paths"]):
        return False
    if path.parts[0] == ".github":
        if any(fnmatch.fnmatchcase(name, p) for p in rules["github"]):
            return True
    elif len(path.parts) > 1 and path.parts[0] in rules["directories"]:
        return True
    elif len(path.parts) == 1 and any(fnmatch.fnmatchcase(name, p) for p in rules["files"]):
        return True
    raise ValueError("source path needs an explicit export rule: " + name)


def strip_private(data):
    text = data.decode("utf-8")
    result = []
    inside = False
    for line in text.splitlines(keepends=True):
        marker = line.strip()
        if marker == START:
            if inside:
                raise ValueError("nested private-only block")
            inside = True
        elif marker == END:
            if not inside:
                raise ValueError("unmatched private-only end")
            inside = False
        elif "private-only:" in line:
            raise ValueError("invalid private-only marker")
        elif not inside:
            result.append(line)
    if inside:
        raise ValueError("unclosed private-only block")
    return "".join(result).encode("utf-8")


def tree(repo, ref):
    commit = git(repo, "rev-parse", "--verify", ref + "^{commit}").decode().strip()
    entries = []
    for record in git(repo, "ls-tree", "-rz", "--full-tree", commit).split(b"\0"):
        if not record:
            continue
        metadata, name = record.split(b"\t", 1)
        mode, kind, oid = metadata.decode().split()
        entries.append((name.decode("utf-8"), mode, kind, oid))
    objects = io.BytesIO(git(repo, "cat-file", "--batch", input="".join(e[3] + "\n" for e in entries).encode()))
    files = {}
    for name, mode, kind, oid in entries:
        header = objects.readline().decode().split()
        if len(header) != 3 or header[0] != oid or header[1] != "blob":
            raise ValueError("submodules and non-blob source entries are unsupported")
        data = objects.read(int(header[2]))
        if objects.read(1) != b"\n":
            raise ValueError("invalid Git object stream")
        files[name] = (mode, data)
    return commit, files


def check_links(files):
    for name, (_, data) in files.items():
        if pathlib.PurePosixPath(name).suffix.lower() not in {".md", ".html"}:
            continue
        text = data.decode("utf-8")
        links = re.findall(r"\]\(<?([^\s)>]+)>?(?:\s+[^)]*)?\)", text)
        links += re.findall(r'''(?:href|src)\s*=\s*["']([^"']+)["']''', text, re.I)
        for link in links:
            parsed = urllib.parse.urlsplit(link)
            if parsed.scheme or parsed.netloc or not parsed.path or parsed.path.startswith("/"):
                continue
            target = posixpath.normpath(posixpath.join(posixpath.dirname(name), urllib.parse.unquote(parsed.path)))
            if target not in files and not any(p.startswith(target.rstrip("/") + "/") for p in files):
                raise ValueError(f"broken public document link in {name}: {link}")


def _validate_rule_path(value, label):
    if not isinstance(value, str) or not value:
        raise ValueError(f"invalid deny list path at {label}")
    if "\\" in value or any(ord(c) < 32 for c in value):
        raise ValueError(f"invalid deny list path at {label}")
    path = pathlib.PurePosixPath(value)
    if path.is_absolute() or ".." in path.parts:
        raise ValueError(f"unsafe deny list path at {label}")
    return value


def _path_matches_rule(name, rule):
    if any(ch in rule for ch in "*?["):
        return fnmatch.fnmatchcase(name, rule)
    prefix = rule.rstrip("/")
    return name == prefix or name.startswith(prefix + "/")


def load_deny_list(repo, deny_path=None, require=False, skip=False):
    if skip:
        return None
    explicit = deny_path is not None
    path = pathlib.Path(deny_path) if explicit else pathlib.Path(repo) / DENY_LIST_RELATIVE
    if not path.is_file():
        if explicit or require:
            raise ValueError(f"missing private deny list: {DENY_LIST_RELATIVE.as_posix()} (pass --skip-deny-list for local preview only)")
        return None
    try:
        raw = json.loads(path.read_text(encoding="utf-8"))
    except (OSError, UnicodeDecodeError, json.JSONDecodeError) as exc:
        raise ValueError(f"invalid deny list JSON: {exc.__class__.__name__}") from None
    if not isinstance(raw, dict):
        raise ValueError("deny list must be a JSON object")
    unknown = sorted(set(raw) - ALLOWED_DENY_KEYS)
    if unknown:
        raise ValueError("unknown deny list keys: " + ", ".join(unknown))

    literals_raw = raw.get("literals", [])
    if not isinstance(literals_raw, list):
        raise ValueError("deny list literals must be a list")
    literals = []
    for idx, item in enumerate(literals_raw):
        if not isinstance(item, str) or not item:
            raise ValueError(f"invalid deny list literal at literals[{idx}]")
        literals.append(item.casefold())

    patterns_raw = raw.get("patterns", [])
    if not isinstance(patterns_raw, list):
        raise ValueError("deny list patterns must be a list")
    patterns = []
    for idx, item in enumerate(patterns_raw):
        if not isinstance(item, str) or not item:
            raise ValueError(f"invalid deny list regex at patterns[{idx}]")
        try:
            patterns.append(re.compile(item, re.IGNORECASE))
        except re.error:
            raise ValueError(f"invalid deny list regex at patterns[{idx}]") from None

    ipv4_allow_raw = raw.get("ipv4_allow", {})
    if not isinstance(ipv4_allow_raw, dict):
        raise ValueError("deny list ipv4_allow must be an object")
    ipv4_allow = []
    for entry_idx, (rule, entries) in enumerate(ipv4_allow_raw.items()):
        _validate_rule_path(rule, f"ipv4_allow entry #{entry_idx}")
        if not isinstance(entries, list):
            raise ValueError(f"deny list ipv4_allow entry #{entry_idx} must be a list")
        nets = []
        for idx, item in enumerate(entries):
            if not isinstance(item, str) or not item:
                raise ValueError(f"invalid deny list IPv4 entry at ipv4_allow[{rule}][{idx}]")
            try:
                nets.append(ipaddress.IPv4Network(item, strict=False))
            except ValueError:
                raise ValueError(f"invalid deny list IPv4 entry at ipv4_allow[{rule}][{idx}]") from None
        ipv4_allow.append((rule, tuple(nets)))

    exempt_raw = raw.get("exempt_paths", [])
    if not isinstance(exempt_raw, list):
        raise ValueError("deny list exempt_paths must be a list")
    exempt_paths = []
    for idx, item in enumerate(exempt_raw):
        exempt_paths.append(_validate_rule_path(item, f"exempt_paths[{idx}]"))

    return {
        "literals": tuple(literals),
        "patterns": tuple(patterns),
        "ipv4_allow": tuple(ipv4_allow),
        "exempt_paths": tuple(exempt_paths),
    }


def _line_has_disallowed_ipv4(line, extra_nets):
    for match in IPV4_RE.finditer(line):
        raw = match.group(1)
        parts = raw.split(".")
        if any(len(p) > 1 and p.startswith("0") for p in parts):
            continue
        if any(int(p) > 255 for p in parts):
            continue
        prefix = line[max(0, match.start() - 64):match.start()]
        suffix = line[match.end():match.end() + 32]
        if VERSION_PREFIX_RE.search(prefix) or VERSION_SUFFIX_RE.search(suffix):
            continue
        addr = ipaddress.IPv4Address(raw)
        if any(addr in net for net in ALLOWED_IPV4_NETWORKS):
            continue
        if any(addr in net for net in extra_nets):
            continue
        return True
    return False


def _line_has_local_user_path(line):
    for match in WINDOWS_USER_PATH_RE.finditer(line):
        if match.group(2).casefold() not in ALLOWED_LOCAL_USERS:
            return True
    for match in POSIX_USER_PATH_RE.finditer(line):
        if match.group(1).casefold() not in ALLOWED_LOCAL_USERS:
            return True
    return False


def check_content(files, deny=None):
    findings = []
    # Data-file exemptions and fixture IPv4 allowances hold no secrets, so they live in the public
    # policy: the public release check runs without the private deny list and must see them too.
    rules = policy()
    exempt_paths = tuple(rules.get("content_exempt_paths", ())) + (deny["exempt_paths"] if deny else ())
    ipv4_allow = tuple((rule, tuple(ipaddress.IPv4Network(n, strict=False) for n in nets)) for rule, nets in rules.get("content_ipv4_allow", {}).items()) + (deny["ipv4_allow"] if deny else ())
    literals = deny["literals"] if deny else ()
    patterns = deny["patterns"] if deny else ()
    for name in sorted(files):
        if any(_path_matches_rule(name, rule) for rule in exempt_paths):
            continue
        _, data = files[name]
        if len(data) > MAX_SCAN_BYTES or b"\x00" in data[:8192]:
            continue
        try:
            text = data.decode("utf-8")
        except UnicodeDecodeError:
            continue
        extra_nets = tuple(net for rule, nets in ipv4_allow if _path_matches_rule(name, rule) for net in nets)
        for line_no, line in enumerate(text.splitlines(), 1):
            if _line_has_disallowed_ipv4(line, extra_nets):
                findings.append((name, line_no, "public-ipv4"))
            if PRIVATE_KEY_RE.search(line):
                findings.append((name, line_no, "private-key"))
            if _line_has_local_user_path(line):
                findings.append((name, line_no, "local-user-path"))
            if DEV_EMAIL_DOMAIN_RE.search(line):
                findings.append((name, line_no, "dev-email-domain"))
            if literals or patterns:
                folded = line.casefold() if literals else ""
                for idx, literal in enumerate(literals):
                    if literal in folded:
                        findings.append((name, line_no, f"deny-literal[{idx}]"))
                for idx, pattern in enumerate(patterns):
                    if pattern.search(line):
                        findings.append((name, line_no, f"deny-pattern[{idx}]"))
    if findings:
        counts = dict(sorted(collections.Counter(rule for _, _, rule in findings).items()))
        event("content-gate-summary", hit_count=len(findings), counts=counts)
        formatted = "\n".join(f"{name}:{line_no}:{rule}" for name, line_no, rule in findings)
        raise ValueError("content gate failed:\n" + formatted)


def snapshot(repo, ref="HEAD", strict=False, deny_path=None, skip_deny_list=False, require_deny=False):
    with stage("read-source"):
        commit, original = tree(repo, ref)
        rules = policy()
        files = {}
        for name, (mode, data) in original.items():
            if not public_path(name, rules):
                if strict:
                    raise ValueError("private file in public source: " + name)
                continue
            if mode not in {"100644", "100755"}:
                raise ValueError("source symlinks are unsupported: " + name)
            if pathlib.PurePosixPath(name).suffix.lower() in {".md", ".html"}:
                transformed = strip_private(data)
                if strict and transformed != data:
                    raise ValueError("private-only content in public source: " + name)
                data = transformed
            files[name] = (mode, data)
    with stage("check-links"):
        check_links(files)
    with stage("check-content"):
        deny = load_deny_list(repo, deny_path=deny_path, require=require_deny, skip=skip_deny_list)
        check_content(files, deny)
    return commit, files


def manifest(files):
    records = [{"path": name, "mode": mode, "sha256": hashlib.sha256(data).hexdigest()}
               for name, (mode, data) in sorted(files.items())]
    digest = hashlib.sha256(json.dumps(records, sort_keys=True, separators=(",", ":")).encode()).hexdigest()
    return {"digest": digest, "files": records}


def write_tree(files, destination):
    destination = pathlib.Path(destination)
    if destination.exists() and any(destination.iterdir()):
        raise ValueError("export destination must be empty")
    destination.mkdir(parents=True, exist_ok=True)
    for name, (mode, data) in files.items():
        path = destination / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes(data)
        path.chmod(0o755 if mode == "100755" else 0o644)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--repo", default=".")
    parser.add_argument("--ref", default="HEAD")
    parser.add_argument("--output")
    parser.add_argument("--manifest")
    parser.add_argument("--check", action="store_true", help="Reject private files instead of filtering them")
    parser.add_argument("--deny-list", help="Path to private content deny list JSON (defaults to <repo>/private/public-export-deny.json)")
    parser.add_argument("--skip-deny-list", action="store_true", help="Skip the private deny list for local preview only; generic rules still run")
    args = parser.parse_args()
    with stage("export"):
        commit, files = snapshot(
            args.repo,
            args.ref,
            args.check,
            deny_path=args.deny_list,
            skip_deny_list=args.skip_deny_list,
            require_deny=not args.skip_deny_list,
        )
        report = {"source_commit": commit, "operation_id": OPERATION_ID, **manifest(files)}
        if args.manifest:
            report_path = pathlib.Path(args.manifest).resolve()
            if args.output and report_path.is_relative_to(pathlib.Path(args.output).resolve()):
                raise ValueError("private manifest must be outside the public export")
            report_path.write_text(json.dumps(report, indent=2) + "\n", encoding="utf-8")
        if args.output:
            write_tree(files, args.output)
        event("export-result", source_commit=commit, digest=report["digest"], file_count=len(files))


if __name__ == "__main__":
    main()
