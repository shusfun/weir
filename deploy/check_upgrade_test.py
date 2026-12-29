import hashlib
import io
import pathlib
import sqlite3
import tarfile
import tempfile
import unittest

from check_upgrade import CenterFixture, extract_binary, free_fixture_subnet
from render_diff import assert_no_leaks, collect_raw_secrets, compare_render, redact_obj, redact_text


class UpgradeTests(unittest.TestCase):
    def test_upgrade_subnet_does_not_overlap_existing_test_networks(self):
        network = free_fixture_subnet(["192.0.2.0/24", "198.51.100.0/25", "2001:db8::/32"])
        self.assertEqual(str(network), "198.51.100.128/27")

    def test_checks_archive_before_extracting_release(self):
        with tempfile.TemporaryDirectory() as directory:
            root = pathlib.Path(directory)
            archive, checksums, binary = root / "release.tar.gz", root / "checksums.txt", root / "weir"
            content = b"test executable"
            with tarfile.open(archive, "w:gz") as package:
                entry = tarfile.TarInfo("./weir")
                entry.size = len(content)
                package.addfile(entry, io.BytesIO(content))
            checksums.write_text("invalid  release.tar.gz\n")
            with self.assertRaisesRegex(ValueError, "checksum mismatch"):
                extract_binary(archive, checksums, binary)
            self.assertFalse(binary.exists())
            digest = hashlib.sha256(archive.read_bytes()).hexdigest()
            checksums.write_text(f"{digest}  release.tar.gz\n")
            extract_binary(archive, checksums, binary)
            self.assertEqual(binary.read_bytes(), content)

    def test_sqlite_backup_preserves_committed_wal_data(self):
        with tempfile.TemporaryDirectory() as directory:
            root = pathlib.Path(directory)
            source, backup = root / "source.db", root / "backup.db"
            db = sqlite3.connect(source)
            try:
                db.execute("PRAGMA journal_mode=WAL")
                db.execute("CREATE TABLE fixture (id INTEGER PRIMARY KEY, label TEXT)")
                db.execute("INSERT INTO fixture VALUES (?, ?)", (42, "retained"))
                db.commit()
                CenterFixture(root, "sqlite", "seed").sqlite_backup(source, backup)
                restored = sqlite3.connect(backup)
                try:
                    self.assertEqual(restored.execute("SELECT * FROM fixture").fetchall(), [(42, "retained")])
                finally:
                    restored.close()
            finally:
                db.close()


class RenderDiffTests(unittest.TestCase):
    def test_redacts_tokens_uuids_and_uri_credentials(self):
        token = "tok_secret_1234567890"
        uid = "12345678-1234-1234-1234-123456789abc"
        raw = f"https://center.example.test/sub/{token}\nvless://{uid}@1.2.3.4:443?pbk=REALPUBKEY123&sid=abcd#NodeA\npassword: mySuperSecretPwd"
        red = redact_text(raw, {token: "<TOKEN_#1>"})
        self.assertEqual(assert_no_leaks(red, {token, uid, "REALPUBKEY123", "mySuperSecretPwd"}), [])
        self.assertIn("<TOKEN_#1>", red)
        self.assertIn("NodeA", red)
        secrets = collect_raw_secrets(raw)
        self.assertIn(uid, secrets)
        self.assertIn("mySuperSecretPwd", secrets)

    def test_classifies_expected_clash_changes(self):
        old_yaml = """
proxies:
  - name: US-1
    type: vless
    server: 1.2.3.4
    port: 443
    uuid: 11111111-1111-1111-1111-111111111111
proxy-groups:
  - name: PROXY
    type: select
    proxies: [US-1, DIRECT]
  - name: 自动选择
    type: url-test
    proxies: [US-1]
rules:
  - DOMAIN,panel.example.test,DIRECT
  - DOMAIN-SUFFIX,example.net,DIRECT
rule-providers:
  cn-domains:
    type: http
    behavior: domain
    proxy: DIRECT
dns:
  fake-ip-filter:
    - panel.example.test
    - "*.local"
"""
        new_yaml = """
proxies:
  - name: US-1 · TCP
    type: vless
    server: 1.2.3.4
    port: 443
    uuid: 11111111-1111-1111-1111-111111111111
proxy-groups:
  - name: PROXY
    type: select
    proxies: [US-1 · TCP, DIRECT]
  - name: 自动选择
    type: url-test
    proxies: [US-1 · TCP]
  - name: 中心直达
    type: fallback
    hidden: true
    proxies: [DIRECT, PROXY]
    expected-status: "200"
rules:
  - DOMAIN,panel.example.test,中心直达
  - DOMAIN-SUFFIX,example.net,DIRECT
rule-providers:
  cn-domains:
    type: http
    behavior: domain
    proxy: 中心直达
dns:
  fake-ip-filter:
    - "*.local"
"""
        res = compare_render("clash", old_yaml, new_yaml, {"panel.example.test"})
        self.assertEqual(res["unexpected"], [])
        kinds = {e["kind"] for e in res["expected"]}
        self.assertIn("center_direct_group_added", kinds)
        self.assertIn("center_host_rule_prepended", kinds)
        self.assertIn("center_host_direct_removed", kinds)
        self.assertIn("clash_rule_provider_proxy_center_direct", kinds)
        self.assertIn("node_renamed_stable_id", kinds)
        self.assertEqual(res["renames"], {"US-1": "US-1 · TCP"})

    def test_flags_unexpected_preserved_domain_and_singbox_detour(self):
        import json
        old_sb = json.dumps({
            "http_clients": [{"tag": "rs-client", "detour": "direct"}],
            "outbounds": [{"tag": "direct", "type": "direct"}],
            "route": {"rules": [{"domain_suffix": ["example.net"], "outbound": "direct"}]},
        })
        new_sb = json.dumps({
            "http_clients": [{"tag": "rs-client"}],
            "outbounds": [{"tag": "direct", "type": "direct"}],
            "route": {"rules": [{"domain_suffix": ["example.net"], "outbound": "proxy"}]},
        })
        res = compare_render(
            "singbox", old_sb, new_sb, {"panel.example.test"},
            preserved_domains=("example.net", "quick.example.net"),
        )
        self.assertIn("singbox_http_client_detour_removed", {e["kind"] for e in res["expected"]})
        self.assertIn("preserved_domain_changed", {u["kind"] for u in res["unexpected"]})
        self.assertIn("route_rules_changed", {u["kind"] for u in res["unexpected"]})

    def test_redact_obj_handles_nested_weir_payload(self):
        obj = {"url": "https://a.test/sub/secret_tok_999", "nodes": [{"uri": "ss://YWVzOjEyMw==@1.2.3.4:8388#N1"}]}
        out = redact_obj(obj, {"secret_tok_999": "<TOK>"})
        self.assertNotIn("secret_tok_999", str(out))
        self.assertNotIn("YWVzOjEyMw==", str(out))
        self.assertIn("#N1", str(out))

    def test_redacts_escaped_inline_uris_and_ini_positional_creds(self):
        escaped = '  "uri": "hysteria2://supersecretpass123@1.2.3.4:443?sni=a.test\\u0026pbk=PUBKEY9999\\u0026sid=abcd1234#Hy"'
        ini = "MyHy = Hysteria2, 203.0.113.10, 443, supersecretpass123, sni=a.test\nMySS = shadowsocks, 203.0.113.11, 8388, aes-256-gcm, ssSecretPwd999"
        red_escaped = redact_text(escaped)
        red_ini = redact_text(ini)
        self.assertEqual(assert_no_leaks(red_escaped, {"supersecretpass123", "PUBKEY9999", "abcd1234"}), [])
        self.assertEqual(assert_no_leaks(red_ini, {"supersecretpass123", "ssSecretPwd999"}), [])
        self.assertIn("#Hy", red_escaped)
        self.assertIn("aes-256-gcm", red_ini)


class RenderDiffFixTests(unittest.TestCase):
    def test_matches_center_host_requires_exact_ip_prefix(self):
        from render_diff_normalize import _matches_center_host

        # IPv4: /24 must not match even when network address equals protected host.
        self.assertFalse(_matches_center_host("IP-CIDR,203.0.113.0/24,DIRECT", {"203.0.113.0"}))
        self.assertFalse(_matches_center_host("IP-CIDR,203.0.113.1/24,DIRECT", {"203.0.113.1"}))
        self.assertFalse(_matches_center_host("203.0.113.0/24", {"203.0.113.0"}))
        self.assertTrue(_matches_center_host("IP-CIDR,203.0.113.1/32,DIRECT", {"203.0.113.1"}))
        self.assertTrue(_matches_center_host("203.0.113.1/32", {"203.0.113.1"}))
        self.assertTrue(_matches_center_host("203.0.113.1", {"203.0.113.1"}))

        # IPv6: /128 matches (compressed or expanded or bracketed), /64 must not match.
        self.assertTrue(_matches_center_host("IP-CIDR6,2001:db8::1/128,DIRECT", {"2001:db8::1"}))
        self.assertTrue(_matches_center_host("IP-CIDR6,2001:0DB8::1/128,DIRECT", {"[2001:db8::1]"}))
        self.assertFalse(_matches_center_host("IP-CIDR6,2001:db8::/64,DIRECT", {"2001:db8::"}))
        self.assertFalse(_matches_center_host("2001:db8::1/64", {"2001:db8::1"}))
        self.assertFalse(_matches_center_host("IP-CIDR6,2001:db8::1%eth0/128,DIRECT", {"2001:db8::1"}))

        # IPv4-mapped IPv6 /128 unmaps to IPv4; /96 does not.
        self.assertTrue(_matches_center_host("IP-CIDR6,::ffff:203.0.113.1/128,DIRECT", {"203.0.113.1"}))
        self.assertFalse(_matches_center_host("IP-CIDR6,::ffff:203.0.113.1/96,DIRECT", {"203.0.113.1"}))

        # Protected host entry that is itself a CIDR prefix must not match as an IP.
        self.assertFalse(_matches_center_host("IP-CIDR,203.0.113.0/24,DIRECT", {"203.0.113.0/24"}))

    def test_parse_csv_rule_validates_field_counts_and_kinds(self):
        from render_diff_normalize import _parse_csv_rule

        match = _parse_csv_rule("MATCH,PROXY")
        self.assertEqual((match.kind, match.value, match.policy, match.options), ("MATCH", "", "PROXY", ()))
        final = _parse_csv_rule("FINAL,PROXY,dns-failed")
        self.assertEqual((final.kind, final.value, final.policy, final.options), ("FINAL", "", "PROXY", ("dns-failed",)))
        cidr = _parse_csv_rule("IP-CIDR,203.0.113.1/32,DIRECT,no-resolve")
        self.assertEqual((cidr.kind, cidr.value, cidr.policy, cidr.options), ("IP-CIDR", "203.0.113.1/32", "DIRECT", ("no-resolve",)))
        compound = _parse_csv_rule("AND,((DOMAIN,a.example.test),(DST-PORT,443)),DIRECT")
        self.assertEqual((compound.kind, compound.value, compound.policy), ("AND", "((DOMAIN,a.example.test),(DST-PORT,443))", "DIRECT"))
        self.assertIsNone(_parse_csv_rule("# comment line"))
        self.assertIsNone(_parse_csv_rule("   "))

        for bad in ("DOMAIN,panel.example.test", "MATCH", "DOMAIN,,DIRECT", "DOMAIN,panel.example.test,", "AND,((DOMAIN,a.test),DIRECT"):
            with self.assertRaises(ValueError, msg=bad):
                _parse_csv_rule(bad)

    def test_compare_render_rejects_unknown_target(self):
        with self.assertRaisesRegex(ValueError, "unknown_fmt"):
            compare_render("unknown_fmt", "[Rule]\nFINAL,DIRECT\n", "[Rule]\nFINAL,PROXY\n", set())
        with self.assertRaisesRegex(ValueError, "unknown_fmt"):
            compare_render("unknown_fmt", "same", "same", set())

    def test_preserved_domains_default_empty(self):
        import json
        old_sb = json.dumps({"route": {"rules": [{"domain_suffix": ["example.net"], "outbound": "direct"}]}})
        new_sb = json.dumps({"route": {"rules": [{"domain_suffix": ["example.net"], "outbound": "proxy"}]}})
        res_default = compare_render("singbox", old_sb, new_sb, set())
        self.assertNotIn("preserved_domain_changed", {u["kind"] for u in res_default["unexpected"]})
        res_explicit = compare_render("singbox", old_sb, new_sb, set(), preserved_domains=("example.net",))
        self.assertIn("preserved_domain_changed", {u["kind"] for u in res_explicit["unexpected"]})

    def test_weir_empty_values_rule_not_treated_as_prepended(self):
        import json
        old_weir = json.dumps({"nodes": [], "groups": [], "rules": [{"policy": "DIRECT", "values": ["example.com"]}]})
        for empty_vals in ([], None, "omit"):
            rule = {"policy": "中心直达"}
            if empty_vals != "omit":
                rule["values"] = empty_vals
            new_weir = json.dumps({"nodes": [], "groups": [], "rules": [rule, {"policy": "DIRECT", "values": ["example.com"]}]})
            res = compare_render("weir", old_weir, new_weir, {"panel.example.test"})
            self.assertNotIn("center_host_rule_prepended", {e["kind"] for e in res["expected"]}, f"values={empty_vals!r}")
            self.assertIn("rules_changed", {u["kind"] for u in res["unexpected"]}, f"values={empty_vals!r}")
        # Valid non-empty center-host rule is still treated as expected prepend.
        valid_new = json.dumps({
            "nodes": [], "groups": [],
            "rules": [{"policy": "中心直达", "values": ["panel.example.test"]}, {"policy": "DIRECT", "values": ["example.com"]}],
        })
        res_ok = compare_render("weir", old_weir, valid_new, {"panel.example.test"})
        self.assertIn("center_host_rule_prepended", {e["kind"] for e in res_ok["expected"]})
        self.assertEqual(res_ok["unexpected"], [])

    def test_render_diff_cmd_rejects_empty_targets(self):
        from render_diff_cmd import _render_diff_main
        base = [
            "--dump", "d.dump", "--archive", "a.tar.gz", "--checksums", "c.txt",
            "--candidate", "bin", "--workdir", "w", "--out-json", "o.json", "--out-md", "o.md",
        ]
        for bad in ("", ",", " , , "):
            with self.assertRaisesRegex(ValueError, "target", msg=f"targets={bad!r}"):
                _render_diff_main([*base, "--targets", bad])

    def test_render_diff_fixture_rejects_empty_targets(self):
        from render_diff_fixture import render_fixture_main
        for bad in ("", ",", " , , "):
            with self.assertRaisesRegex(ValueError, "target", msg=f"targets={bad!r}"):
                render_fixture_main(["--links-json", "links.json", "--targets", bad])

    def test_render_diff_cmd_rejects_invalid_settings_json(self):
        from render_diff_cmd import _parse_settings_rows
        with self.assertRaisesRegex(ValueError, "center-origin"):
            _parse_settings_rows(["center-origin\t{not-json"])
        parsed = _parse_settings_rows(['center-origin\t"https://panel.example.test"'])
        self.assertEqual(parsed, {"center-origin": "https://panel.example.test"})

    def test_render_diff_cmd_version_label(self):
        from render_diff_cmd import _extract_version_label
        self.assertEqual(_extract_version_label("Weir control 0.1.68 (commit: abc1234)"), "v0.1.68")
        self.assertEqual(_extract_version_label("Weir control development (commit: deadbeef)"), "development (deadbeef)")
        self.assertEqual(_extract_version_label("", "weir-v0.1.68-linux-amd64.tar.gz"), "v0.1.68")
        self.assertEqual(_extract_version_label("", "weir-0.1.68-linux-amd64.tar.gz"), "v0.1.68")
        cmd_src = (pathlib.Path(__file__).resolve().parent / "render_diff_cmd.py").read_text(encoding="utf-8")
        self.assertNotIn("v0.1.68 → main", cmd_src)
