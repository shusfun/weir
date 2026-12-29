import gzip
import hashlib
import io
import json
import pathlib
import subprocess
import tarfile
import tempfile
import unittest
from unittest.mock import patch

import e2e
from scenario_run import ScenarioRun


class E2ERunnerTests(unittest.TestCase):
    def test_browser_receipt_requirements_are_scoped(self):
        with patch.dict(e2e.os.environ, {}, clear=True):
            self.assertIn("webtransport", e2e.browser_requirements())
            e2e.os.environ["WEIR_E2E_BROWSER_SCENARIO"] = "exits"
            self.assertEqual(e2e.browser_requirements(), ["exit-admin", "exit-user", "exit-probe", "exit-errors", "exit-permissions", "exit-layout", "exit-cleanup"])
            e2e.os.environ["WEIR_E2E_BROWSER_SCENARIO"] = "unknown"
            with self.assertRaises(ValueError):
                e2e.browser_requirements()

    def test_browser_tls_exposes_only_leaf_key_and_public_chain(self):
        with tempfile.TemporaryDirectory() as directory:
            root = pathlib.Path(directory)
            for name in ('ca.pem', 'server.pem', 'server.key', 'ca.key'):
                (root / name).write_text('fixture')
            with patch.dict(e2e.os.environ, {'WEIR_E2E_BROWSER_TLS_DIR': directory}, clear=True):
                mounts = e2e.browser_tls_mount()
                self.assertEqual(mounts[-2:], ['-e', 'WEIR_E2E_BROWSER_TLS_DIR=/browser-tls'])
                self.assertEqual([mounts[i + 1] for i, arg in enumerate(mounts) if arg == '-v'],
                                 [f'{root / name}:/browser-tls/{name}:ro' for name in ('ca.pem', 'server.pem', 'server.key')])
                (root / 'server.key').unlink()
                with self.assertRaisesRegex(ValueError, 'server.key'):
                    e2e.browser_tls_mount()

    def test_browser_network_is_owned_and_cleaned_after_failure(self):
        commands = []
        def execute(command, **kwargs):
            commands.append(command)
            return subprocess.CompletedProcess(command, 0, b"network-id\n", b"")
        with tempfile.TemporaryDirectory() as directory:
            with patch.dict(e2e.os.environ, {'WEIR_E2E_NODE_BROWSER': '1'}, clear=True), patch.object(e2e, 'run_scenarios', side_effect=RuntimeError('fixture failed')) as scenarios:
                with ScenarioRun(directory, pathlib.Path(directory) / 'runs', execute, snapshot=lambda: {}) as run:
                    with self.assertRaisesRegex(RuntimeError, 'fixture failed'):
                        e2e.main([], run)
                network = 'weir-browser-' + run.id
                scenarios.assert_called_once_with([], run, network)
                self.assertEqual(commands[0][-1], network)
                self.assertIn('192.0.2.0/24', commands[0])
                self.assertEqual(commands[-1], ['docker', 'network', 'rm', network])

    def test_explicit_network_is_reused_without_cleanup(self):
        with patch.dict(e2e.os.environ, {'WEIR_E2E_NODE_BROWSER': '1', 'WEIR_E2E_NETWORK': 'explicit-fixture'}, clear=True), patch.object(e2e, 'run_scenarios', return_value=0) as scenarios:
            self.assertEqual(e2e.main([], None), 0)
            scenarios.assert_called_once_with([], None, 'explicit-fixture')

    def test_automatic_network_rejects_real_public_or_private_subnet(self):
        for subnet in ('10.0.0.0/24', '8.8.8.0/24', '::/64', '192.0.2.0/30'):
            with self.subTest(subnet=subnet), patch.dict(e2e.os.environ, {'WEIR_E2E_NODE_BROWSER': '1', 'WEIR_E2E_BROWSER_SUBNET': subnet}, clear=True):
                with self.assertRaises(ValueError):
                    e2e.main([], None)

    def test_browser_timeout_includes_setup_and_cleanup(self):
        with patch.dict(e2e.os.environ, {'WEIR_E2E_NODE_BROWSER': '1', 'WEIR_E2E_BROWSER_SECONDS': '3600'}, clear=True):
            self.assertEqual(e2e.test_timeout('TestNodeTestBrowserFixture'), '3900s')
            self.assertEqual(e2e.test_timeout('TestNative'), '15m')
            e2e.os.environ['WEIR_E2E_BROWSER_SECONDS'] = '0'
            with self.assertRaises(ValueError):
                e2e.test_timeout('TestNodeTestBrowserFixture')

    def test_runs_keep_separate_read_only_binaries(self):
        commands = []

        def execute(command, **kwargs):
            commands.append(command)
            output = b"fixture version 1\n"
            if command[0] == "go":
                pathlib.Path(command[command.index("-o") + 1]).write_bytes(b"binary")
            elif "-test.list" in command:
                output = b"TestNative\n"
            elif "-test.run" in command:
                output = b"=== RUN   TestNative\n--- PASS: TestNative (0.01s)\nPASS\n"
            if kwargs.get("text"):
                return subprocess.CompletedProcess(command, 0, output.decode(), "")
            return subprocess.CompletedProcess(command, 0, output, b"")

        with tempfile.TemporaryDirectory() as directory:
            root = pathlib.Path(directory)
            core = root / "kernel"
            core.write_bytes(b"fixed-kernel")
            with patch.multiple(e2e, ROOT=root, OUT=root / "e2e", XRAY=core, SINGBOX=core, MIHOMO=core), patch.dict(e2e.os.environ, {}, clear=True):
                runs = []
                for _ in range(2):
                    with ScenarioRun(root, root / "runs", execute, snapshot=lambda: {"commit": "a", "worktree_sha256": "b"}) as run:
                        self.assertEqual(e2e.main(["-run", "TestNative"], run), 0)
                    self.assertEqual(run.exit_code, 0)
                    runs.append(run)
                mounts = [arg for command in commands for arg in command if isinstance(arg, str) and arg.endswith(":/t:ro")]
                self.assertEqual(set(mounts), {f"{run.path / 'bin'}:/t:ro" for run in runs})
                self.assertTrue(all((run.path / "bin/e2e.test").is_file() for run in runs))
                self.assertTrue(all((run.path / "bin/weir").is_file() for run in runs))

    def test_isolated_run_passes_single_test_run_flag(self):
        cases = [
            (["-run", "TestNative"], "^TestNative$"),
            (["-run", "TestNative/sub"], "^TestNative$/sub"),
            (["-test.run=TestNative/sub"], "^TestNative$/sub"),
        ]
        for argv, want_selected in cases:
            with self.subTest(argv=argv):
                commands = []

                def execute(command, **kwargs):
                    commands.append(command)
                    output = b"fixture version 1\n"
                    if command[0] == "go":
                        pathlib.Path(command[command.index("-o") + 1]).write_bytes(b"binary")
                    elif "-test.list" in command:
                        output = b"TestNative\n"
                    elif any(a == "-test.run" or str(a).startswith("-test.run=") for a in command):
                        output = b"=== RUN   TestNative\n=== RUN   TestNative/sub\n--- PASS: TestNative/sub (0.01s)\n--- PASS: TestNative (0.01s)\nPASS\n"
                    if kwargs.get("text"):
                        return subprocess.CompletedProcess(command, 0, output.decode(), "")
                    return subprocess.CompletedProcess(command, 0, output, b"")

                with tempfile.TemporaryDirectory() as directory:
                    root = pathlib.Path(directory)
                    core = root / "kernel"
                    core.write_bytes(b"fixed-kernel")
                    with patch.multiple(e2e, ROOT=root, OUT=root / "e2e", XRAY=core, SINGBOX=core, MIHOMO=core), patch.dict(e2e.os.environ, {}, clear=True):
                        with ScenarioRun(root, root / "runs", execute, snapshot=lambda: {"commit": "a", "worktree_sha256": "b"}) as run:
                            self.assertEqual(e2e.main(argv, run), 0)
                        self.assertEqual(run.exit_code, 0)
                test_cmds = [cmd for cmd in commands if "/t/e2e.test" in cmd and "-test.list" not in cmd]
                self.assertEqual(len(test_cmds), 1)
                cmd = test_cmds[0]
                run_flags = [i for i, a in enumerate(cmd) if a == "-test.run" or str(a).startswith("-test.run=")]
                self.assertEqual(len(run_flags), 1, f"expected exactly one -test.run in {cmd}")
                idx = run_flags[0]
                got_selected = cmd[idx].split("=", 1)[1] if "=" in cmd[idx] else cmd[idx + 1]
                self.assertEqual(got_selected, want_selected)

    def make_singbox_tar(self, member_name, content=b"sing-box-bin", kind=tarfile.REGTYPE):
        buf = io.BytesIO()
        with tarfile.open(fileobj=buf, mode="w:gz") as archive:
            info = tarfile.TarInfo(member_name)
            info.type = kind
            if kind == tarfile.REGTYPE:
                info.size = len(content)
                archive.addfile(info, io.BytesIO(content))
            else:
                info.linkname = "/tmp/escape"
                archive.addfile(info)
        return buf.getvalue()

    def test_prepare_singbox_verifies_weir_checksums_and_extracts(self):
        archive = self.make_singbox_tar("sing-box-1.14.4-linux-amd64/sing-box", b"sb-1144")
        digest = hashlib.sha256(archive).hexdigest()
        checksums = f"{digest}  ./sing-box-1.14.4-linux-amd64.tar.gz\n".encode("utf-8")
        release = {
            "tag_name": "sing-box-v1.14.4",
            "assets": [
                {"name": "sing-box-1.14.4-linux-amd64.tar.gz", "browser_download_url": "https://github.com/shusfun/weir/releases/download/sing-box-v1.14.4/sing-box-1.14.4-linux-amd64.tar.gz"},
                {"name": "checksums.txt", "browser_download_url": "https://github.com/shusfun/weir/releases/download/sing-box-v1.14.4/checksums.txt"},
            ],
        }

        def fetch(url):
            if "api.github.com" in url:
                return json.dumps(release).encode("utf-8")
            if url.endswith("checksums.txt"):
                return checksums
            return archive

        with tempfile.TemporaryDirectory() as directory:
            out = pathlib.Path(directory)
            e2e.prepare_singbox("1.14.4", out, arch="amd64", download=fetch)
            self.assertEqual((out / "sing-box").read_bytes(), b"sb-1144")
            meta = json.loads((out / "sources.json").read_text(encoding="utf-8"))
            self.assertEqual(meta["version"], "1.14.4")
            self.assertEqual(meta["repo"], "shusfun/weir")
            self.assertEqual(meta["archive_sha256"], digest)
            self.assertTrue(meta["with_v2ray_api"])

        bad = self.make_singbox_tar("sing-box-1.14.4-linux-amd64/sing-box", b"tampered")
        with tempfile.TemporaryDirectory() as directory:
            with self.assertRaisesRegex(ValueError, "checksum"):
                e2e.prepare_singbox("1.14.4", pathlib.Path(directory), arch="amd64",
                                    download=lambda u: json.dumps(release).encode() if "api.github.com" in u else (checksums if u.endswith("checksums.txt") else bad))

    def test_prepare_singbox_supports_upstream_1_12_with_digest_and_rejects_unsafe(self):
        archive = self.make_singbox_tar("sing-box-1.12.4-linux-amd64/sing-box", b"sb-1124")
        digest = hashlib.sha256(archive).hexdigest()
        release = {
            "tag_name": "v1.12.4",
            "assets": [
                {"name": "sing-box-1.12.4-linux-amd64.tar.gz", "digest": "sha256:" + digest,
                 "browser_download_url": "https://github.com/SagerNet/sing-box/releases/download/v1.12.4/sing-box-1.12.4-linux-amd64.tar.gz"},
            ],
        }

        def fetch(url):
            if "shusfun/weir" in url:
                raise e2e.ReleaseNotFoundError(url)
            if "api.github.com" in url:
                return json.dumps(release).encode("utf-8")
            return archive

        with tempfile.TemporaryDirectory() as directory:
            out = pathlib.Path(directory)
            e2e.prepare_singbox("1.12.4", out, arch="amd64", download=fetch)
            self.assertEqual((out / "sing-box").read_bytes(), b"sb-1124")
            meta = json.loads((out / "sources.json").read_text(encoding="utf-8"))
            self.assertEqual(meta["repo"], "SagerNet/sing-box")
            self.assertFalse(meta["with_v2ray_api"])

        no_digest = {"tag_name": "v1.12.4", "assets": [{"name": "sing-box-1.12.4-linux-amd64.tar.gz", "browser_download_url": "https://github.com/SagerNet/sing-box/releases/download/v1.12.4/sing-box-1.12.4-linux-amd64.tar.gz"}]}
        with tempfile.TemporaryDirectory() as directory:
            with self.assertRaisesRegex(ValueError, "checksum|digest"):
                e2e.prepare_singbox("1.12.4", pathlib.Path(directory), arch="amd64",
                                    download=lambda u: json.dumps(no_digest).encode() if "SagerNet" in u else (_ for _ in ()).throw(e2e.ReleaseNotFoundError(u)))

        symlink = self.make_singbox_tar("sing-box-1.14.4-linux-amd64/sing-box", kind=tarfile.SYMTYPE)
        sym_release = {"tag_name": "sing-box-v1.14.4", "assets": [{"name": "sing-box-1.14.4-linux-amd64.tar.gz", "digest": "sha256:" + hashlib.sha256(symlink).hexdigest(), "browser_download_url": "https://github.com/shusfun/weir/releases/download/sing-box-v1.14.4/sing-box-1.14.4-linux-amd64.tar.gz"}]}
        with tempfile.TemporaryDirectory() as directory:
            with self.assertRaisesRegex(ValueError, "Unsafe|missing|regular"):
                e2e.prepare_singbox("1.14.4", pathlib.Path(directory), arch="amd64",
                                    download=lambda u: json.dumps(sym_release).encode() if "api.github.com" in u else symlink)

    def test_prepare_mihomo_verifies_digest_and_extracts(self):
        binary = b"\x7fELF-mihomo-11933"
        archive = gzip.compress(binary)
        digest = hashlib.sha256(archive).hexdigest()
        release = {
            "tag_name": "v1.19.33",
            "assets": [
                {
                    "name": "mihomo-linux-amd64-v1.19.33.gz",
                    "digest": "sha256:" + digest,
                    "browser_download_url": "https://github.com/MetaCubeX/mihomo/releases/download/v1.19.33/mihomo-linux-amd64-v1.19.33.gz",
                },
            ],
        }

        def fetch(url):
            if "api.github.com" in url:
                return json.dumps(release).encode("utf-8")
            return archive

        with tempfile.TemporaryDirectory() as directory:
            out = pathlib.Path(directory)
            e2e.prepare_mihomo("1.19.33", out, arch="amd64", download=fetch)
            self.assertEqual((out / "mihomo").read_bytes(), binary)
            meta = json.loads((out / "sources.json").read_text(encoding="utf-8"))
            self.assertEqual(meta["name"], "mihomo")
            self.assertEqual(meta["version"], "1.19.33")
            self.assertEqual(meta["repo"], "MetaCubeX/mihomo")
            self.assertEqual(meta["tag"], "v1.19.33")
            self.assertEqual(meta["asset"], "mihomo-linux-amd64-v1.19.33.gz")
            self.assertEqual(meta["archive_sha256"], digest)
            self.assertEqual(meta["binary_sha256"], hashlib.sha256(binary).hexdigest())

        bad = gzip.compress(b"tampered")
        with tempfile.TemporaryDirectory() as directory:
            with self.assertRaisesRegex(ValueError, "checksum"):
                e2e.prepare_mihomo("1.19.33", pathlib.Path(directory), arch="amd64",
                                   download=lambda u: json.dumps(release).encode("utf-8") if "api.github.com" in u else bad)
            self.assertFalse((pathlib.Path(directory) / "mihomo").exists())

        no_digest = {
            "tag_name": "v1.19.33",
            "assets": [
                {
                    "name": "mihomo-linux-amd64-v1.19.33.gz",
                    "browser_download_url": "https://github.com/MetaCubeX/mihomo/releases/download/v1.19.33/mihomo-linux-amd64-v1.19.33.gz",
                },
            ],
        }
        with tempfile.TemporaryDirectory() as directory:
            with self.assertRaisesRegex(ValueError, "checksum|digest"):
                e2e.prepare_mihomo("1.19.33", pathlib.Path(directory), arch="amd64",
                                   download=lambda u: json.dumps(no_digest).encode("utf-8"))

        empty = gzip.compress(b"")
        empty_release = {
            "tag_name": "v1.19.33",
            "assets": [
                {
                    "name": "mihomo-linux-amd64-v1.19.33.gz",
                    "digest": "sha256:" + hashlib.sha256(empty).hexdigest(),
                    "browser_download_url": "https://github.com/MetaCubeX/mihomo/releases/download/v1.19.33/mihomo-linux-amd64-v1.19.33.gz",
                },
            ],
        }
        with tempfile.TemporaryDirectory() as directory:
            with self.assertRaisesRegex(ValueError, "empty"):
                e2e.prepare_mihomo("1.19.33", pathlib.Path(directory), arch="amd64",
                                   download=lambda u: json.dumps(empty_release).encode("utf-8") if "api.github.com" in u else empty)

    def test_prepare_mihomo_cli_rejects_unknown_flag(self):
        with self.assertRaises(SystemExit) as ctx:
            e2e.cli_main(["prepare-mihomo", "--unknown-flag"])
        self.assertEqual(ctx.exception.code, 2)

    def test_prepare_mihomo_rejects_oversized_binary(self):
        payload = gzip.compress(b"x" * 17)
        with self.assertRaisesRegex(ValueError, "size limit"):
            e2e.extract_mihomo_binary(payload, max_bytes=16)


if __name__ == "__main__":
    unittest.main()
