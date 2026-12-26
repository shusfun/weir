import base64
import json
import pathlib
import tempfile
import unittest
from unittest import mock

import check_clients_docker as mod


VALID_CLASH = """rule-providers:
  weir-cn-domains:
    type: http
    behavior: domain
    format: text
    proxy: DIRECT
    url: https://center.example.com/sub/test-token/ruleset/weir-cn-domains?format=clash
    path: ./ruleset/weir-cn-domains.txt
    interval: 86400
dns:
  enable: true
  respect-rules: true
  nameserver:
    - https://223.5.5.5/dns-query
  fallback:
    - https://1.1.1.1/dns-query
  fallback-filter:
    geoip: true
    geoip-code: CN
  nameserver-policy:
    rule-set:weir-cn-domains:
      - https://223.5.5.5/dns-query
rules:
  - RULE-SET,weir-cn-domains,DIRECT
"""

VALID_SHADOWROCKET = """[General]
dns-server = 223.5.5.5, 119.29.29.29
fallback-dns-server = system

[Proxy Group]
AI-Main = url-test, policy-path=https://center.example.com/sub/test-token/group/group-1

[Rule]
DOMAIN, center.example.com, DIRECT
DOMAIN-SET, https://center.example.com/sub/test-token/ruleset/weir-cn-domains?format=shadowrocket, DIRECT, update-interval=86400
GEOIP, CN, DIRECT
FINAL, PROXY
"""


def valid_singbox() -> dict:
    return {
        "http_clients": [{"tag": "http-direct", "detour": "direct"}],
        "dns": {
            "servers": [{"type": "https", "tag": "dns-cn", "server": "223.5.5.5"}],
            "rules": [{"rule_set": ["weir-cn-domains"], "server": "dns-cn"}],
            "final": "dns-cn",
        },
        "route": {
            "default_domain_resolver": {"server": "dns-cn"},
            "rule_set": [
                {"type": "inline", "tag": "geoip-cn", "rules": [{"ip_cidr": ["192.0.2.0/24"]}]},
                {
                    "type": "remote",
                    "tag": "weir-cn-domains",
                    "format": "source",
                    "url": "https://center.example.com/sub/test-token/ruleset/weir-cn-domains?format=singbox",
                    "http_client": "http-direct",
                    "update_interval": "1d",
                },
            ],
        },
        "experimental": {"cache_file": {"enabled": True}},
    }


class CheckClientsDockerTests(unittest.TestCase):
    def test_validate_clash_contract(self):
        mod.validate_clash_contract(VALID_CLASH)
        with self.assertRaises(AssertionError):
            mod.validate_clash_contract(VALID_CLASH.replace("proxy: DIRECT\n", ""))
        with self.assertRaises(AssertionError):
            mod.validate_clash_contract(VALID_CLASH.replace("respect-rules: true", "respect-rules: false"))
        with self.assertRaises(AssertionError):
            mod.validate_clash_contract(VALID_CLASH + "proxy-providers: {}\n")

    def test_validate_singbox_contract(self):
        mod.validate_singbox_contract(json.dumps(valid_singbox()))

        legacy = valid_singbox()
        legacy["route"]["rule_set"][1]["download_detour"] = "direct"
        with self.assertRaises(AssertionError):
            mod.validate_singbox_contract(json.dumps(legacy))

        no_client = valid_singbox()
        no_client["http_clients"] = []
        with self.assertRaises(AssertionError):
            mod.validate_singbox_contract(json.dumps(no_client))

        wrong_client = valid_singbox()
        wrong_client["route"]["rule_set"][1]["http_client"] = "missing"
        with self.assertRaises(AssertionError):
            mod.validate_singbox_contract(json.dumps(wrong_client))

        no_cache = valid_singbox()
        no_cache["experimental"]["cache_file"]["enabled"] = False
        with self.assertRaises(AssertionError):
            mod.validate_singbox_contract(json.dumps(no_cache))

        bad_dns = valid_singbox()
        bad_dns["dns"]["final"] = "dns-overseas"
        with self.assertRaises(AssertionError):
            mod.validate_singbox_contract(json.dumps(bad_dns))

    def test_validate_shadowrocket_contract(self):
        mod.validate_shadowrocket_contract(VALID_SHADOWROCKET)
        swapped = VALID_SHADOWROCKET.replace(
            "DOMAIN, center.example.com, DIRECT\nDOMAIN-SET, https://center.example.com/sub/test-token/ruleset/weir-cn-domains?format=shadowrocket, DIRECT, update-interval=86400",
            "DOMAIN-SET, https://center.example.com/sub/test-token/ruleset/weir-cn-domains?format=shadowrocket, DIRECT, update-interval=86400\nDOMAIN, center.example.com, DIRECT",
        )
        with self.assertRaises(AssertionError):
            mod.validate_shadowrocket_contract(swapped)
        with self.assertRaises(AssertionError):
            mod.validate_shadowrocket_contract(VALID_SHADOWROCKET.replace("DOMAIN-SET,", "RULE-SET,"))

    def test_all_docker_run_commands_include_tmp_label(self):
        recorded: list[list[str]] = []

        def fake_run(cmd, env=None, timeout=60):
            if cmd[:2] == ["docker", "run"]:
                recorded.append(list(cmd))
                if cmd[-1] == "version":
                    return mock.Mock(returncode=0, stdout="Xray 26.12.22 (Xray, Penetrates Everything.)\n", stderr="")
            return mock.Mock(returncode=0, stdout="", stderr="")

        def fake_popen(cmd, **kwargs):
            if cmd[:2] == ["docker", "run"]:
                recorded.append(list(cmd))
            proc = mock.Mock()
            proc.poll.return_value = None
            proc.wait.return_value = 0
            return proc

        proxies = {n: {} for n in mod.EXPECTED_NODES | {"PROXY", "自动选择", "AI-Main", "CF-Fallback"}}
        with tempfile.TemporaryDirectory() as tmp:
            root = pathlib.Path(tmp)
            fixture_dir = root / "fixtures"
            workdir = root / "work"
            fixture_dir.mkdir()
            (fixture_dir / "clash.yaml").write_text(VALID_CLASH, encoding="utf-8")
            (fixture_dir / f"{mod.CN_RULESET_TAG}.txt").write_text("example.com\n", encoding="utf-8")
            (fixture_dir / "singbox.json").write_text(json.dumps(valid_singbox()), encoding="utf-8")
            (fixture_dir / f"{mod.CN_RULESET_TAG}.json").write_text("{}", encoding="utf-8")
            (fixture_dir / "shadowrocket.conf").write_text(VALID_SHADOWROCKET, encoding="utf-8")
            uris = [
                f"vless://123e4567-e89b-12d3-a456-426614174000@node-{i}.example:443?security=tls&type=tcp#n{i}"
                for i in range(len(mod.EXPECTED_NODES))
            ]
            (fixture_dir / "base64.txt").write_text(
                base64.b64encode("\n".join(uris).encode("utf-8")).decode("ascii"),
                encoding="utf-8",
            )
            with (
                mock.patch.object(mod, "run", side_effect=fake_run),
                mock.patch.object(mod.subprocess, "Popen", side_effect=fake_popen),
                mock.patch.object(mod, "wait_api"),
                mock.patch.object(mod, "api_get", return_value={"proxies": proxies}),
                mock.patch.object(mod.time, "sleep"),
            ):
                mod.check_mihomo_offline(fixture_dir, workdir)
                mod.check_singbox_offline(fixture_dir, workdir)
                mod.check_xray_and_shadowrocket(fixture_dir, workdir)

        self.assertEqual(len(recorded), 7)
        for cmd in recorded:
            with self.subTest(cmd=cmd):
                self.assertIn("--rm", cmd)
                self.assertIn("--restart=no", cmd)
                pairs = list(zip(cmd, cmd[1:]))
                self.assertIn(("--label", mod.TMP_CONTAINER_LABEL), pairs)


if __name__ == "__main__":
    unittest.main()
