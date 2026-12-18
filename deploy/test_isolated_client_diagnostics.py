import json
import pathlib
import tempfile
import unittest
from unittest.mock import Mock, patch

import isolated_client_diagnostics as diag


class IsolatedDiagnosticsTest(unittest.TestCase):
    def test_measure_failure_stops_owned_process_and_removes_credentials(self):
        process = Mock(pid=123)
        process.poll.side_effect = lambda: 0 if process.terminate.called else None
        node = {"name": "test", "type": "http", "server": "example.com", "port": 80,
                "password": "must-not-survive"}
        with tempfile.TemporaryDirectory() as directory:
            with patch.object(diag, "free_ports", return_value=[32123]), \
                 patch.object(diag.subprocess, "run", return_value=Mock(returncode=0)), \
                 patch.object(diag.subprocess, "Popen", return_value=process), \
                 patch.object(diag.socket, "create_connection"), \
                 self.assertRaisesRegex(RuntimeError, "sample failed"):
                diag.compare("client", [node], "WLAN", ["https://example.com"], 1, directory,
                             measure=Mock(side_effect=RuntimeError("sample failed")))
            process.terminate.assert_called_once()
            files = list(pathlib.Path(directory).rglob("*"))
            self.assertEqual([p.name for p in files], ["comparison.json"])
            text = files[0].read_text(encoding="utf-8")
            report = json.loads(text)
            self.assertFalse(report["complete"])
            self.assertTrue(report["process_stopped"])
            self.assertNotIn(node["password"], text)

    def test_provider_rejects_unresolved_dependencies(self):
        with tempfile.TemporaryDirectory() as directory:
            path = pathlib.Path(directory) / "provider.json"
            path.write_text(json.dumps({"proxies": [{"name": "node", "dialer-proxy": "missing"}]}))
            with self.assertRaisesRegex(ValueError, "complete upstream"):
                diag.load_nodes([path], ["node"])

    def test_dns_interface_binding_direct_egress_check_and_summary(self):
        process = Mock(pid=456)
        process.poll.side_effect = lambda: 0 if process.terminate.called else None
        node = {"name": "cf-node", "type": "vless", "server": "1.2.3.4", "port": 443}
        written_configs = []

        def fake_run(cmd, **kwargs):
            if "-t" in cmd:
                cfg_path = pathlib.Path(cmd[cmd.index("-f") + 1])
                written_configs.append(json.loads(cfg_path.read_text(encoding="utf-8")))
            return Mock(returncode=0)

        def fake_measure(port, url, timeout):
            if "generate_204" in url:
                return {"exit_code": 0, "http_code": 204, "time_starttransfer": 0.12, "time_total": 0.15, "size_download": 0, "speed_download": 0}
            return {"exit_code": 0, "http_code": 200, "time_starttransfer": 0.25, "time_total": 1.25, "size_download": 2097152, "speed_download": 2000000}

        with tempfile.TemporaryDirectory() as directory:
            with patch.object(diag, "free_ports", return_value=[32101, 32102]), \
                 patch.object(diag.subprocess, "run", side_effect=fake_run), \
                 patch.object(diag.subprocess, "Popen", return_value=process), \
                 patch.object(diag.socket, "create_connection"):
                report = diag.compare(
                    "client",
                    [node],
                    "WLAN",
                    ["https://www.gstatic.com/generate_204", "https://speed.cloudflare.com/__down?bytes=2097152"],
                    1,
                    directory,
                    measure=fake_measure,
                    dns_servers=["223.5.5.5", "119.29.29.29"],
                    direct_check_url="https://www.cloudflare.com/cdn-cgi/trace",
                    expect_direct_loc="CN",
                    direct_check_fn=lambda p, u: {"exit_code": 0, "http_code": 200, "loc": "CN", "colo": "SIN"},
                )

        self.assertTrue(report["complete"])
        self.assertTrue(report["process_stopped"])
        self.assertEqual(report["dns_servers"], ["223.5.5.5#WLAN", "119.29.29.29#WLAN"])
        self.assertEqual(report["direct_check"]["loc"], "CN")
        summary = report["nodes"][0]["summary"]
        self.assertEqual(summary["ok"], 2)
        self.assertEqual(summary["fail"], 0)
        self.assertAlmostEqual(summary["speed_mbps_median"], 16.0, places=3)
        cfg = written_configs[0]
        self.assertEqual(cfg["dns"]["nameserver"], ["223.5.5.5#WLAN", "119.29.29.29#WLAN"])
        self.assertEqual(cfg["listeners"][-1]["proxy"], "DIRECT")

    def test_direct_egress_loc_mismatch_aborts_before_proxy_sampling(self):
        process = Mock(pid=789)
        process.poll.side_effect = lambda: 0 if process.terminate.called else None
        node = {"name": "cf-node", "type": "vless", "server": "1.2.3.4", "port": 443}
        measure = Mock()
        with tempfile.TemporaryDirectory() as directory:
            with patch.object(diag, "free_ports", return_value=[32101, 32102]), \
                 patch.object(diag.subprocess, "run", return_value=Mock(returncode=0)), \
                 patch.object(diag.subprocess, "Popen", return_value=process), \
                 patch.object(diag.socket, "create_connection"), \
                 self.assertRaisesRegex(RuntimeError, "did not match expected 'CN'"):
                diag.compare(
                    "client",
                    [node],
                    "WLAN",
                    ["https://example.com"],
                    1,
                    directory,
                    measure=measure,
                    direct_check_url="https://www.cloudflare.com/cdn-cgi/trace",
                    expect_direct_loc="CN",
                    direct_check_fn=lambda p, u: {"exit_code": 0, "http_code": 200, "loc": "JP"},
                )
        measure.assert_not_called()
        process.terminate.assert_called_once()

    def test_scenario_run_and_sample_importable(self):
        self.assertTrue(callable(diag.ScenarioRun))
        self.assertTrue(callable(diag._sample))


if __name__ == "__main__":
    unittest.main()
