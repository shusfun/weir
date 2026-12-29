import contextlib
import hashlib
import io
import pathlib
import tarfile
import tempfile
import unittest
import zipfile
from unittest.mock import patch

import prepare_protocols as fixtures


class ProtocolFixtureTests(unittest.TestCase):
    def archive(self, member=None):
        body = io.BytesIO()
        with tarfile.open(fileobj=body, mode='w:gz') as archive:
            root = tarfile.TarInfo('shadowsocksr-' + fixtures.SSR_COMMIT)
            root.type = tarfile.DIRTYPE
            archive.addfile(root)
            if member is None:
                member = tarfile.TarInfo(root.name + '/shadowsocks/server.py')
                member.size = 3
            archive.addfile(member, io.BytesIO(b'abc') if member.isfile() else None)
        return body.getvalue()

    def download(self, ssr):
        body = io.BytesIO()
        with zipfile.ZipFile(body, 'w') as archive:
            archive.writestr('snell-server', b'fixture')
        return lambda url, digest: body.getvalue() if url == fixtures.SNELL_URL else ssr

    def test_root_directory_and_source_are_extracted(self):
        with tempfile.TemporaryDirectory() as destination:
            fixtures.prepare(destination, self.download(self.archive()))
            self.assertEqual((pathlib.Path(destination) / 'ssr/shadowsocks/server.py').read_bytes(), b'abc')

    def test_untrusted_archive_paths_and_links_are_rejected(self):
        prefix = 'shadowsocksr-' + fixtures.SSR_COMMIT + '/'
        for name, kind in [(prefix + '../escape', tarfile.REGTYPE),
                           (prefix + '/escape', tarfile.REGTYPE),
                           (prefix + '..\\escape', tarfile.REGTYPE),
                           (prefix + 'C:/escape', tarfile.REGTYPE),
                           ('another-root/file', tarfile.REGTYPE),
                           (prefix + 'link', tarfile.SYMTYPE),
                           (prefix + 'hardlink', tarfile.LNKTYPE),
                           (prefix + 'device', tarfile.CHRTYPE)]:
            with self.subTest(name=name, kind=kind), tempfile.TemporaryDirectory() as destination:
                member = tarfile.TarInfo(name)
                member.type = kind
                member.linkname = '/tmp/escape'
                with self.assertRaises(ValueError):
                    fixtures.prepare(destination, self.download(self.archive(member)))

    def test_download_digest_and_size_are_checked(self):
        for body, digest in [(b'bad', '0' * 64), (b'x' * (8 * 1024 * 1024 + 1), '')]:
            with patch.object(fixtures.urllib.request, 'urlopen', return_value=io.BytesIO(body)):
                with self.assertRaises(ValueError):
                    fixtures.fetch('https://fixture.test/server', digest)
        with patch.object(fixtures.urllib.request, 'urlopen', return_value=io.BytesIO(b'ok')):
            self.assertEqual(fixtures.fetch('https://fixture.test/server', hashlib.sha256(b'ok').hexdigest()), b'ok')

    def test_convert_cn_domains_sorts_dedups_and_prunes(self):
        raw = "\n".join([
            "# comment",
            "",
            "server=/Tencent.com/114.114.114.114",
            "server=/cloud.tencent.com/114.114.114.114",
            "server=/tencent.com/114.114.114.114",
            "server=/cn/114.114.114.114",
            "server=/foo.cn/114.114.114.114",
            "server=/byteimg.com/114.114.114.114",
        ])
        self.assertEqual(fixtures.convert_cn_domains(raw), ['byteimg.com', 'cn', 'tencent.com'])
        with self.assertRaises(ValueError):
            fixtures.convert_cn_domains("invalid-line\n")
        with self.assertRaises(ValueError):
            fixtures.convert_cn_domains("server=/bad..domain/114.114.114.114\n")

    def test_convert_cn_domains_drops_non_cctld_single_labels(self):
        raw = "\n".join([
            "server=/top/114.114.114.114",
            "server=/example.top/114.114.114.114",
            "server=/wang/114.114.114.114",
            "server=/xn--55qx5d/114.114.114.114",
            "server=/xn--io0a7i/114.114.114.114",
            "server=/cn/114.114.114.114",
            "server=/xn--fiqs8s/114.114.114.114",
            "server=/xn--fiqz9s/114.114.114.114",
        ])
        stderr = io.StringIO()
        with contextlib.redirect_stderr(stderr):
            result = fixtures.convert_cn_domains(raw)
        self.assertEqual(result, ['cn', 'example.top', 'xn--fiqs8s', 'xn--fiqz9s'])
        err_text = stderr.getvalue()
        for dropped in ('top', 'wang', 'xn--55qx5d', 'xn--io0a7i'):
            self.assertIn(dropped, err_text)

    def _apnic_sample(self):
        return "\n".join([
            "# CONDITIONS OF USE",
            "",
            "2|apnic|20261226|9|19830613|20261224|+1000",
            "apnic|*|asn|*|1|summary",
            "apnic|*|ipv4|*|5|summary",
            "apnic|*|ipv6|*|3|summary",
            "apnic|CN|asn|4134|1|20020801|allocated",
            "apnic|JP|ipv4|203.0.113.0|256|20200101|allocated",
            "apnic|CN|ipv4|198.18.0.0|768|20200101|allocated",
            "apnic|CN|ipv4|198.18.3.0|256|20200102|assigned",
            "apnic|CN|ipv4|198.18.8.0|384|20200103|allocated",
            "apnic|CN|ipv4|198.18.12.0|256|20200104|available",
            "apnic|JP|ipv6|2001:db8:1::|48|20200101|allocated",
            "apnic|CN|ipv6|2001:db8:2::|48|20200101|allocated",
            "apnic|CN|ipv6|2001:db8:3::|48|20200102|assigned",
            "apnic|CN|ipv6|2001:db8:4::|48|20200103|reserved",
        ]) + "\n"

    def test_convert_apnic_geoip_cn_collapses_and_filters(self):
        meta, cidrs = fixtures.convert_apnic_geoip_cn(self._apnic_sample(), min_ipv4_records=3)
        self.assertEqual(meta['serial'], '20261226')
        self.assertEqual(meta['enddate'], '20261224')
        self.assertEqual(meta['ipv4_records'], 3)
        self.assertEqual(meta['ipv6_records'], 2)
        self.assertEqual(meta['ipv4_count'], 3)
        self.assertEqual(meta['ipv6_count'], 1)
        self.assertEqual(cidrs, [
            '198.18.0.0/22',
            '198.18.8.0/24',
            '198.18.9.0/25',
            '2001:db8:2::/47',
        ])

    def test_convert_apnic_geoip_cn_validates_header_lines_and_minimum(self):
        for bad in [
            "# only comments\n",
            "2|arin|20261226|1|19830613|20261224|+1000\n",
            "2|apnic|20261226|1|19830613|bad|+1000\n",
            "2|apnic|20261226|1|19830613|20261224|+1000\nbad|line\n",
            "2|apnic|20261226|1|19830613|20261224|+1000\napnic|CN|ipv4|198.51.100.0|0|20200101|allocated\n",
            "2|apnic|20261226|1|19830613|20261224|+1000\napnic|CN|ipv6|2001:db8::1|48|20200101|allocated\n",
        ]:
            with self.subTest(bad=bad), self.assertRaises(ValueError):
                fixtures.convert_apnic_geoip_cn(bad, min_ipv4_records=1)
        with self.assertRaises(ValueError):
            fixtures.convert_apnic_geoip_cn(self._apnic_sample())

    def test_refresh_geoip_cn_writes_atomic_header_and_is_deterministic(self):
        raw_bytes = self._apnic_sample().encode('utf-8')
        digest = hashlib.sha256(raw_bytes).hexdigest()
        with tempfile.TemporaryDirectory() as tmpdir:
            root = pathlib.Path(tmpdir)
            dest_dl = root / 'dl' / 'geoip-cn.txt'
            dest_in = root / 'in' / 'geoip-cn.txt'
            src = root / 'delegated-apnic-latest'
            src.write_bytes(raw_bytes)
            fixtures.refresh_geoip_cn(
                dest_dl,
                download=lambda url, max_bytes: raw_bytes,
                min_ipv4_records=3,
            )
            fixtures.refresh_geoip_cn(
                dest_in,
                input_file=src,
                min_ipv4_records=3,
            )
            content = dest_dl.read_bytes()
            self.assertEqual(content, dest_in.read_bytes())
            self.assertEqual(list(dest_dl.parent.iterdir()), [dest_dl])
            text = content.decode('utf-8')
            self.assertIn(f'# Snapshot: serial=20261226 enddate=20261224 sha256={digest}', text)
            self.assertIn('# Entries: 4 (ipv4=3, ipv6=1)', text)
            self.assertNotIn('\r\n', text)

            # Failed refresh must leave the previous file untouched and leave no temp file.
            bad_src = root / 'bad'
            bad_src.write_bytes(b'2|apnic|20261227|0|19830613|20261225|+1000\n')
            with self.assertRaises(ValueError):
                fixtures.refresh_geoip_cn(dest_in, input_file=bad_src, min_ipv4_records=3)
            self.assertEqual(dest_in.read_bytes(), content)
            self.assertEqual(list(dest_in.parent.iterdir()), [dest_in])

    def test_fetch_url_enforces_size_limit(self):
        oversized = b'x' * (fixtures.GEOIP_CN_MAX_BYTES + 1)
        with patch.object(fixtures.urllib.request, 'urlopen', return_value=io.BytesIO(oversized)):
            with self.assertRaises(ValueError):
                fixtures.fetch_url('https://fixture.test/apnic', fixtures.GEOIP_CN_MAX_BYTES)
        with patch.object(fixtures.urllib.request, 'urlopen', return_value=io.BytesIO(b'ok')):
            self.assertEqual(fixtures.fetch_url('https://fixture.test/apnic', fixtures.GEOIP_CN_MAX_BYTES), b'ok')


if __name__ == '__main__':
    unittest.main()
