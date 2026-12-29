"""Fetch pinned native protocol servers and embedded datasets for Weir."""
import argparse
import hashlib
import io
import ipaddress
import json
import pathlib
import re
import sys
import tarfile
import tempfile
import urllib.request
import zipfile

SNELL_URL = 'https://dl.nssurge.com/snell/snell-server-v4.1.1-linux-amd64.zip'
SNELL_SHA256 = 'cc2271b79c7506888b34e651e8741b3aa7fc7d5f60aa65ef8bb096f3313a193b'
SSR_COMMIT = 'fd723a92c488d202b407323f0512987346944136'
SSR_URL = 'https://codeload.github.com/shadowsocksrr/shadowsocksr/tar.gz/' + SSR_COMMIT
SSR_SHA256 = '932fa17657ff21221fe78872229c2bbc66cac07290125613bd638eafab3e758f'
CN_DOMAINS_COMMIT = 'cec9ce1eb38bc8feced1282cf494a82e4e8b1e5f'
CN_DOMAINS_URL = (
    'https://raw.githubusercontent.com/felixonmars/dnsmasq-china-list/'
    + CN_DOMAINS_COMMIT
    + '/accelerated-domains.china.conf'
)
CN_DOMAINS_SHA256 = '480cb73504d5de7fd02d697e7b861a2de1e566f098666d1b23f40e88fa9dc300'
CN_DOMAIN_LINE_RE = re.compile(r'^server=/([^/]+)/\S+$')
CN_DOMAIN_SAFE_RE = re.compile(r'^[a-z0-9](?:[a-z0-9.-]*[a-z0-9])?$')
# dnsmasq-china-list lists TLDs whose registries run authoritative DNS in China
# (e.g. .top, .wang, .公司, .网络), not sites hosted in China. Treating whole generic
# TLDs as direct breaks overseas sites behind them; only CN ccTLDs are kept.
CN_DOMAINS_ALLOWED_TLDS = frozenset(('cn', 'xn--fiqs8s', 'xn--fiqz9s'))
GEOIP_CN_URL = 'https://ftp.apnic.net/stats/apnic/delegated-apnic-latest'
GEOIP_CN_FORMAT_DOC_URL = (
    'https://www.apnic.net/about-apnic/corporate-documents/documents/'
    'resource-guidelines/rir-statistics-exchange-format/'
)
GEOIP_CN_MAX_BYTES = 20 * 1024 * 1024
GEOIP_CN_MIN_IPV4_RECORDS = 1000
GEOIP_CN_HEADER_RE = re.compile(r'^2\|apnic\|(\d+)\|(\d+)\|(\d{8})\|(\d{8})\|([+-]\d{4})$')
GEOIP_CN_STATUSES = frozenset(('allocated', 'assigned'))


def fetch_url(url, max_bytes):
    with urllib.request.urlopen(url, timeout=90) as response:
        body = response.read(max_bytes + 1)
    if len(body) > max_bytes:
        raise ValueError(f'Download exceeds {max_bytes} byte limit: {url}')
    return body


def fetch(url, digest):
    try:
        body = fetch_url(url, 8 * 1024 * 1024)
    except ValueError as exc:
        raise ValueError('Protocol fixture checksum mismatch: ' + url) from exc
    if hashlib.sha256(body).hexdigest() != digest:
        raise ValueError('Protocol fixture checksum mismatch: ' + url)
    return body


def prepare(destination, download=fetch):
    destination = pathlib.Path(destination)
    destination.mkdir(parents=True, exist_ok=True)
    with zipfile.ZipFile(io.BytesIO(download(SNELL_URL, SNELL_SHA256))) as archive:
        binary = destination / 'snell-server'
        binary.write_bytes(archive.read('snell-server'))
        binary.chmod(0o755)
    with tarfile.open(fileobj=io.BytesIO(download(SSR_URL, SSR_SHA256)), mode='r:gz') as archive:
        root = 'shadowsocksr-' + SSR_COMMIT
        prefix = root + '/'
        for member in archive.getmembers():
            if member.name.rstrip('/') == root and member.isdir():
                continue
            if not member.name.startswith(prefix):
                raise ValueError('Unexpected SSR archive root')
            relative = pathlib.PurePosixPath(member.name[len(prefix):])
            if relative.is_absolute() or '..' in relative.parts or any(c in member.name for c in ('\\', ':')) or not (member.isfile() or member.isdir()):
                raise ValueError('Unsafe SSR archive member')
            if member.isfile():
                target = destination / 'ssr' / relative
                target.parent.mkdir(parents=True, exist_ok=True)
                target.write_bytes(archive.extractfile(member).read())
    manifest = {'snell': {'version': '4.1.1', 'url': SNELL_URL, 'archive_sha256': SNELL_SHA256},
                'ssr': {'commit': SSR_COMMIT, 'url': SSR_URL, 'archive_sha256': SSR_SHA256}}
    (destination / 'sources.json').write_text(json.dumps(manifest, indent=2) + '\n', encoding='utf-8')
    print('Protocol fixtures ready: Snell 4.1.1; SSR ' + SSR_COMMIT)


def convert_cn_domains(raw_text):
    domains = set()
    for line_no, raw_line in enumerate(raw_text.splitlines(), 1):
        line = raw_line.strip()
        if not line or line.startswith('#'):
            continue
        match = CN_DOMAIN_LINE_RE.match(line)
        if not match:
            raise ValueError(f'Unexpected dnsmasq-china-list line {line_no}: {line}')
        domain = match.group(1).strip('.').lower()
        if not domain or '..' in domain or not CN_DOMAIN_SAFE_RE.match(domain):
            raise ValueError(f'Invalid domain on line {line_no}: {domain!r}')
        domains.add(domain)
    # Drop disallowed single-label TLDs before ancestor pruning so explicit CN subdomains survive.
    dropped_tlds = sorted(d for d in domains if '.' not in d and d not in CN_DOMAINS_ALLOWED_TLDS)
    if dropped_tlds:
        print(
            'Dropped non-ccTLD single-label entries from cn-domains: ' + ', '.join(dropped_tlds),
            file=sys.stderr,
        )
        domains.difference_update(dropped_tlds)
    # Remove subdomains already covered by an ancestor suffix for deterministic minimal output.
    kept = set()
    for domain in sorted(domains, key=lambda d: (d.count('.'), d)):
        parts = domain.split('.')
        if any('.'.join(parts[i:]) in kept for i in range(1, len(parts))):
            continue
        kept.add(domain)
    return sorted(kept)


def refresh_cn_domains(destination, input_file=None, download=fetch):
    destination = pathlib.Path(destination)
    if input_file is not None:
        raw_bytes = pathlib.Path(input_file).read_bytes()
        if hashlib.sha256(raw_bytes).hexdigest() != CN_DOMAINS_SHA256:
            raise ValueError('CN domains input checksum mismatch: ' + str(input_file))
    else:
        raw_bytes = download(CN_DOMAINS_URL, CN_DOMAINS_SHA256)
    domains = convert_cn_domains(raw_bytes.decode('utf-8'))
    if not domains:
        raise ValueError('CN domains dataset is empty')
    destination.parent.mkdir(parents=True, exist_ok=True)
    tmp = destination.with_suffix(destination.suffix + '.tmp')
    tmp.write_bytes(('\n'.join(domains) + '\n').encode('utf-8'))
    tmp.replace(destination)
    print(f'CN domains dataset ready: {len(domains)} suffixes ({CN_DOMAINS_COMMIT}) -> {destination}')
    return domains


def _write_atomic(destination, payload):
    destination.parent.mkdir(parents=True, exist_ok=True)
    tmp_path = None
    try:
        with tempfile.NamedTemporaryFile(
            dir=destination.parent,
            prefix=destination.name + '.',
            suffix='.tmp',
            delete=False,
        ) as handle:
            tmp_path = pathlib.Path(handle.name)
            handle.write(payload)
        tmp_path.replace(destination)
        tmp_path = None
    finally:
        if tmp_path is not None and tmp_path.exists():
            tmp_path.unlink()


def convert_apnic_geoip_cn(raw_text, min_ipv4_records=GEOIP_CN_MIN_IPV4_RECORDS):
    header = None
    ipv4_records = 0
    ipv6_records = 0
    ipv4_nets = []
    ipv6_nets = []
    for line_no, raw_line in enumerate(raw_text.splitlines(), 1):
        line = raw_line.strip()
        if not line or line.startswith('#'):
            continue
        if header is None:
            match = GEOIP_CN_HEADER_RE.match(line)
            if not match:
                raise ValueError(f'Invalid APNIC delegated header on line {line_no}: {line}')
            header = {
                'serial': match.group(1),
                'records': int(match.group(2)),
                'startdate': match.group(3),
                'enddate': match.group(4),
                'utc_offset': match.group(5),
            }
            continue
        parts = line.split('|')
        if len(parts) == 6 and parts[5] == 'summary':
            continue
        if len(parts) < 7:
            raise ValueError(f'Unexpected APNIC delegated line {line_no}: {line}')
        registry, cc, rtype, start, value, _date, status = parts[:7]
        if registry != 'apnic' or cc != 'CN' or status not in GEOIP_CN_STATUSES:
            continue
        if rtype == 'ipv4':
            start_ip = ipaddress.IPv4Address(start)
            count = int(value)
            if count < 1 or int(start_ip) + count - 1 > 0xFFFFFFFF:
                raise ValueError(f'Invalid APNIC IPv4 count on line {line_no}: {line}')
            end_ip = ipaddress.IPv4Address(int(start_ip) + count - 1)
            ipv4_records += 1
            ipv4_nets.extend(ipaddress.summarize_address_range(start_ip, end_ip))
        elif rtype == 'ipv6':
            prefix_len = int(value)
            if prefix_len < 0 or prefix_len > 128:
                raise ValueError(f'Invalid APNIC IPv6 prefix length on line {line_no}: {line}')
            ipv6_records += 1
            ipv6_nets.append(ipaddress.IPv6Network(f'{start}/{prefix_len}', strict=True))
    if header is None:
        raise ValueError('APNIC delegated file is missing version header')
    if ipv4_records < min_ipv4_records:
        raise ValueError(
            f'APNIC CN IPv4 record count {ipv4_records} is below minimum {min_ipv4_records}'
        )
    collapsed_v4 = list(ipaddress.collapse_addresses(ipv4_nets))
    collapsed_v6 = list(ipaddress.collapse_addresses(ipv6_nets))
    cidrs = [str(net) for net in collapsed_v4] + [str(net) for net in collapsed_v6]
    meta = {
        **header,
        'ipv4_records': ipv4_records,
        'ipv6_records': ipv6_records,
        'ipv4_count': len(collapsed_v4),
        'ipv6_count': len(collapsed_v6),
    }
    return meta, cidrs


def refresh_geoip_cn(
    destination,
    input_file=None,
    download=fetch_url,
    min_ipv4_records=GEOIP_CN_MIN_IPV4_RECORDS,
):
    destination = pathlib.Path(destination)
    if input_file is not None:
        raw_bytes = pathlib.Path(input_file).read_bytes()
        if len(raw_bytes) > GEOIP_CN_MAX_BYTES:
            raise ValueError(f'GeoIP CN input exceeds {GEOIP_CN_MAX_BYTES} byte limit: {input_file}')
    else:
        raw_bytes = download(GEOIP_CN_URL, GEOIP_CN_MAX_BYTES)
    digest = hashlib.sha256(raw_bytes).hexdigest()
    meta, cidrs = convert_apnic_geoip_cn(
        raw_bytes.decode('utf-8'),
        min_ipv4_records=min_ipv4_records,
    )
    header_lines = [
        f'# Source: APNIC delegated-apnic-latest ({GEOIP_CN_URL})',
        f'# Format: RIR statistics exchange format ({GEOIP_CN_FORMAT_DOC_URL})',
        f'# Snapshot: serial={meta["serial"]} enddate={meta["enddate"]} sha256={digest}',
        f'# Entries: {len(cidrs)} (ipv4={meta["ipv4_count"]}, ipv6={meta["ipv6_count"]})',
    ]
    payload = ('\n'.join(header_lines + cidrs) + '\n').encode('utf-8')
    _write_atomic(destination, payload)
    print(
        f'GeoIP CN dataset ready: {len(cidrs)} CIDRs '
        f'(ipv4={meta["ipv4_count"]}, ipv6={meta["ipv6_count"]}, '
        f'serial={meta["serial"]}, enddate={meta["enddate"]}, sha256={digest}) -> {destination}'
    )
    return meta, cidrs


if __name__ == '__main__':
    repo_root = pathlib.Path(__file__).resolve().parent.parent
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--out', type=pathlib.Path, default=repo_root / 'dist/cores/protocols')
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument('--cn-domains', action='store_true', help='Refresh internal/subout/data/cn-domains.txt from pinned dnsmasq-china-list')
    mode.add_argument('--geoip-cn', action='store_true', help='Refresh internal/subout/data/geoip-cn.txt from APNIC delegated-apnic-latest')
    parser.add_argument('--cn-domains-out', type=pathlib.Path, default=repo_root / 'internal/subout/data/cn-domains.txt')
    parser.add_argument('--cn-domains-input', type=pathlib.Path, default=None, help='Use a pre-downloaded accelerated-domains.china.conf (SHA-256 verified)')
    parser.add_argument('--geoip-cn-out', type=pathlib.Path, default=repo_root / 'internal/subout/data/geoip-cn.txt')
    parser.add_argument('--geoip-cn-input', type=pathlib.Path, default=None, help='Use a pre-downloaded delegated-apnic-latest file')
    args = parser.parse_args()
    if args.cn_domains:
        refresh_cn_domains(args.cn_domains_out, input_file=args.cn_domains_input)
    elif args.geoip_cn:
        refresh_geoip_cn(args.geoip_cn_out, input_file=args.geoip_cn_input)
    else:
        prepare(args.out)
