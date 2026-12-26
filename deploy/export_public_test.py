import contextlib
import io
import json
import pathlib
import subprocess
import sys
import unittest

from export_public import check_content, load_deny_list, manifest, policy, public_path, snapshot, stage, strip_private, write_tree
from public_test_support import GitFixture, commit, init, write


def _fake_ipv4(a, b, c, d):
    return ".".join(str(x) for x in (a, b, c, d))


def _fake_dev_email(user):
    return user + "@" + "dev" + ".test"


def _fake_pem_header(kind="RSA"):
    return "-----BEGIN " + kind + " PRIVATE " + "KEY-----"


def _write_deny(path, data):
    path = pathlib.Path(path)
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(data, indent=2), encoding="utf-8")
    return path


class ExportTests(GitFixture):
    def test_committed_snapshot_filters_private_and_keeps_runtime_skills(self):
        write(self.source, "apps/untracked.go", "must not escape")
        write(self.source, "apps/main.go", "dirty worktree")
        commit_id, files = snapshot(self.source)
        self.assertEqual(commit_id, self.source_commit)
        self.assertEqual(files["apps/main.go"][1], b"package main\n")
        self.assertNotIn("apps/untracked.go", files)
        for name in files:
            self.assertNotIn("AGENTS.md", name)
            self.assertNotIn(".agents/", name)
            self.assertNotIn("design.html", name)
            self.assertNotIn("decisions.html", name)
            self.assertFalse(name.startswith("private/"), name)
        self.assertNotIn("docs/decisions.html", files)
        self.assertNotIn("private/edge-feeds.json", files)
        self.assertIn("internal/center/dshskills/product/SKILL.md", files)
        self.assertIn("third_party/product/LICENSE", files)
        self.assertNotIn(b"private", files["README.md"][1])
        exported = self.root / "export"
        write_tree(files, exported)
        self.assertFalse((exported / ".git").exists())
        self.assertEqual(manifest(files), manifest(dict(reversed(list(files.items())))))

    def test_html_private_links_are_stripped_before_link_check(self):
        write(self.source, "docs/guide.html",
              "<p>public</p>\n<!-- private-only:start -->\n<a href=\"design.html\">private</a>\n<!-- private-only:end -->\n<a href=\"images/demo.png\">image</a>\n")
        commit(self.source)
        _, files = snapshot(self.source)
        text = files["docs/guide.html"][1]
        self.assertNotIn(b"design.html", text)
        self.assertIn(b"images/demo.png", text)

    def test_decisions_doc_and_private_dir_excluded(self):
        rules = policy()
        for path in (
            "docs/decisions.html",
            "docs/Decisions.html",
            "DOCS/DECISIONS.HTML",
            "docs/Evidence/report.txt",
            "private/edge-feeds.json",
            "apps/private/secret.json",
            "Private/feeds.json",
            ".github/release-notes/v0.1.48.md",
            ".github/release-notes/V0.1.48.MD",
        ):
            self.assertFalse(public_path(path, rules), path)
        for idx, (path, data) in enumerate((
            ("docs/decisions.html", "private decisions"),
            ("docs/Decisions.html", "mixed case private decisions"),
            ("docs/Evidence/report.txt", "mixed case evidence"),
            ("private/edge-feeds.json", "{\"feeds\":[]}\n"),
            (".github/release-notes/V0.1.48.MD", "abandoned v0.1.48 notes"),
            ("examples/.ENV", "SECRET=1\n"),
        )):
            repo = self.root / f"strict_{idx}"
            init(repo)
            write(repo, "README.md", "Public\n")
            write(repo, path, data)
            commit(repo)
            with self.subTest(path=path), self.assertRaisesRegex(ValueError, "private file"):
                snapshot(repo, strict=True)

    def test_unknown_top_level_requires_review(self):
        write(self.source, "unreviewed/file.txt", "new data")
        commit(self.source)
        with self.assertRaisesRegex(ValueError, "explicit export rule"):
            snapshot(self.source)

    def test_no_private_files_allowed_in_strict_public_source(self):
        with self.assertRaisesRegex(ValueError, "private file"):
            snapshot(self.source, strict=True)

    def test_broken_relative_link_rejected(self):
        write(self.source, "README.md", "[private](docs/design.html)\n")
        commit(self.source)
        with self.assertRaisesRegex(ValueError, "broken public document link"):
            snapshot(self.source)

    def test_malformed_private_blocks_rejected(self):
        for text in ("<!-- private-only:end -->", "<!-- private-only:start -->", "<!-- private-only:start -->\n<!-- private-only:start -->", "prefix <!-- private-only:start -->"):
            with self.subTest(text=text), self.assertRaises(ValueError):
                strip_private(text.encode())

    def test_private_names_case_and_credential_paths(self):
        rules = policy()
        for path in ("apps/a/agents.MD", "packages/a/CLAUDE.md", "apps/a/.claude/skills/SKILL.md", "examples/.env", "examples/.ENV", "examples/server.key"):
            self.assertFalse(public_path(path, rules), path)
        self.assertTrue(public_path("examples/.env.example", rules))
        self.assertTrue(public_path("examples/.ENV.EXAMPLE", rules))
        with self.assertRaises(ValueError):
            public_path("../outside", rules)

    def test_success_and_failure_logs_share_operation(self):
        stream = io.StringIO()
        with contextlib.redirect_stderr(stream):
            with stage("success"):
                pass
            with self.assertRaises(ValueError), stage("rejected"):
                raise ValueError("fixture rejection")
        records = [json.loads(line) for line in stream.getvalue().splitlines()]
        self.assertEqual(len({r["operation_id"] for r in records}), 1)
        self.assertEqual(records[-1]["status"], "failed")
        self.assertIn("elapsed_ms", records[-1])

    def test_content_gate_rejects_public_ipv4_and_omits_value(self):
        deny = _write_deny(self.root / "deny.json", {"literals": [], "patterns": [], "ipv4_allow": {}, "exempt_paths": []})
        ip = _fake_ipv4(192, 0, 3, 42)
        write(self.source, "apps/net.go", f"package main\nvar endpoint = \"{ip}\"\n")
        commit(self.source)
        with self.assertRaises(ValueError) as ctx:
            snapshot(self.source, deny_path=deny, require_deny=True)
        msg = str(ctx.exception)
        self.assertIn("apps/net.go:2:public-ipv4", msg)
        self.assertNotIn(ip, msg)

    def test_content_gate_allows_safe_ipv4_ranges_and_version_strings(self):
        deny = _write_deny(self.root / "deny.json", {"literals": [], "patterns": [], "ipv4_allow": {}, "exempt_paths": []})
        safe_values = [
            _fake_ipv4(10, 0, 0, 1),
            _fake_ipv4(172, 16, 5, 4),
            _fake_ipv4(192, 168, 1, 1),
            _fake_ipv4(127, 0, 0, 1),
            _fake_ipv4(169, 254, 1, 1),
            _fake_ipv4(0, 0, 0, 0),
            _fake_ipv4(100, 64, 0, 1),
            _fake_ipv4(192, 0, 2, 1),
            _fake_ipv4(198, 51, 100, 2),
            _fake_ipv4(203, 0, 113, 3),
            _fake_ipv4(198, 18, 0, 1),
            _fake_ipv4(224, 0, 0, 1),
            _fake_ipv4(255, 255, 255, 255),
            _fake_ipv4(1, 1, 1, 1),
            _fake_ipv4(1, 1, 1, 2),
            _fake_ipv4(1, 0, 0, 1),
            _fake_ipv4(1, 0, 0, 2),
            _fake_ipv4(8, 8, 8, 8),
            _fake_ipv4(8, 8, 8, 1),
            _fake_ipv4(8, 8, 4, 4),
            _fake_ipv4(8, 8, 4, 1),
            _fake_ipv4(9, 9, 9, 9),
            _fake_ipv4(9, 9, 9, 10),
            _fake_ipv4(223, 5, 5, 5),
            _fake_ipv4(223, 5, 5, 6),
            _fake_ipv4(223, 6, 6, 6),
            _fake_ipv4(223, 6, 6, 1),
            _fake_ipv4(119, 29, 29, 29),
            _fake_ipv4(119, 29, 29, 1),
            _fake_ipv4(114, 114, 114, 114),
            _fake_ipv4(114, 114, 114, 115),
            _fake_ipv4(192, 0, 0, 1),
            _fake_ipv4(192, 88, 99, 1),
            _fake_ipv4(1, 2, 3, 4),
            _fake_ipv4(2, 2, 2, 2),
            _fake_ipv4(103, 21, 244, 1),
            _fake_ipv4(104, 16, 1, 1),
            _fake_ipv4(131, 0, 72, 1),
            _fake_ipv4(173, 245, 48, 1),
            _fake_ipv4(198, 41, 128, 1),
            "v" + _fake_ipv4(25, 8, 28, 1),
            'version: "' + _fake_ipv4(25, 8, 28, 1) + '"',
            "Chrome/" + _fake_ipv4(120, 0, 6099, 109),
            _fake_ipv4(25, 8, 28, 1) + "-rc1",
            _fake_ipv4(999, 1, 2, 3),
            _fake_ipv4(192, 0, 3, 4) + ".5",
            "01.02.03.04",
        ]
        write(self.source, "apps/safe.txt", "\n".join(safe_values) + "\n")
        commit(self.source)
        snapshot(self.source, deny_path=deny, require_deny=True)

    def test_content_gate_rejects_private_key_block_without_echo(self):
        deny = _write_deny(self.root / "deny.json", {"literals": [], "patterns": [], "ipv4_allow": {}, "exempt_paths": []})
        header = _fake_pem_header("EC")
        write(self.source, "apps/cert.go", f"package main\nconst h = `{header}`\n")
        commit(self.source)
        with self.assertRaises(ValueError) as ctx:
            snapshot(self.source, deny_path=deny, require_deny=True)
        msg = str(ctx.exception)
        self.assertIn("apps/cert.go:2:private-key", msg)
        self.assertNotIn(header, msg)

    def test_content_gate_rejects_local_user_paths_and_allows_placeholders(self):
        deny = _write_deny(self.root / "deny.json", {"literals": [], "patterns": [], "ipv4_allow": {}, "exempt_paths": []})
        bad_paths = [
            "C:\\" + "Users\\" + "devperson" + "\\repo",
            "C:/" + "Users/" + "devperson" + "/repo",
            "C:\\\\" + "Users\\\\" + "devperson" + "\\\\repo",
            "/Users/" + "devperson" + "/repo",
            "/home/" + "devperson" + "/repo",
        ]
        for idx, value in enumerate(bad_paths):
            with self.subTest(idx=idx):
                files = {"apps/p.txt": ("100644", (value + "\n").encode("utf-8"))}
                with self.assertRaises(ValueError) as ctx:
                    check_content(files, load_deny_list(self.source, deny_path=deny, require=True))
                msg = str(ctx.exception)
                self.assertIn("apps/p.txt:1:local-user-path", msg)
                self.assertNotIn("devperson", msg)
        good_paths = [
            "/home/" + "runner/work/weir",
            "/home/" + "ollaya/.ollaya/models",
            "/home/" + "user/app",
            "C:\\" + "Users\\example\\file",
            "C:/" + "Users/runner/file",
            "C:/" + "Users/user/file",
            "/api/users/profile/view",
        ]
        files = {"apps/ok.txt": ("100644", ("\n".join(good_paths) + "\n").encode("utf-8"))}
        check_content(files, load_deny_list(self.source, deny_path=deny, require=True))

    def test_content_gate_rejects_dev_email_domain_including_static_bundle(self):
        deny = _write_deny(self.root / "deny.json", {"literals": [], "patterns": [], "ipv4_allow": {}, "exempt_paths": []})
        email = _fake_dev_email("tester")
        write(self.source, "apps/weir/static/assets/index.js", f'console.log("{email}");\n')
        commit(self.source)
        with self.assertRaises(ValueError) as ctx:
            snapshot(self.source, deny_path=deny, require_deny=True)
        msg = str(ctx.exception)
        self.assertIn("apps/weir/static/assets/index.js:1:dev-email-domain", msg)
        self.assertNotIn(email, msg)

    def test_content_gate_skips_binary_and_oversized_files(self):
        email = _fake_dev_email("ignored")
        ip = _fake_ipv4(192, 0, 3, 99)
        binary_data = b"\x89PNG\r\n\x00\x00" + f"{ip} {email}".encode("utf-8")
        oversized_data = b"a" * (20 * 1024 * 1024 + 1) + email.encode("utf-8")
        check_content({
            "docs/images/a.png": ("100644", binary_data),
            "docs/huge.txt": ("100644", oversized_data),
        })

    def test_content_gate_private_deny_list_rules(self):
        secret_lit = "FORBIDDEN_" + "MARKER_TOKEN"
        secret_pat = "acct-" + r"[0-9]{4}"
        allowed_ip = _fake_ipv4(192, 0, 3, 10)
        glob_ip = _fake_ipv4(192, 0, 3, 20)
        deny = _write_deny(self.root / "deny.json", {
            "literals": [secret_lit],
            "patterns": [secret_pat],
            "ipv4_allow": {
                "internal/geo/": [f"{allowed_ip}/32"],
                "internal/net/*_test.go": [f"{glob_ip}/32"],
            },
            "exempt_paths": ["internal/subout/data/"],
        })
        loaded = load_deny_list(self.source, deny_path=deny, require=True)
        check_content({
            "internal/geo/sample.go": ("100644", f"// {allowed_ip}\n".encode("utf-8")),
            "internal/net/bucket_test.go": ("100644", f"// {glob_ip}\n".encode("utf-8")),
            "internal/subout/data/rules.txt": ("100644", f"{secret_lit} {_fake_ipv4(192, 0, 3, 77)} {_fake_dev_email('x')}\n".encode("utf-8")),
        }, loaded)
        with self.assertRaises(ValueError) as ctx:
            check_content({
                "apps/a.go": ("100644", f"{secret_lit.lower()}\nacct-1234\n{allowed_ip}\n".encode("utf-8")),
            }, loaded)
        msg = str(ctx.exception)
        self.assertIn("apps/a.go:1:deny-literal[0]", msg)
        self.assertIn("apps/a.go:2:deny-pattern[0]", msg)
        self.assertIn("apps/a.go:3:public-ipv4", msg)
        self.assertNotIn(secret_lit.lower(), msg)
        self.assertNotIn("acct-1234", msg)
        self.assertNotIn(allowed_ip, msg)

    def test_content_gate_missing_deny_list_behavior(self):
        repo = self.root / "clean_public"
        init(repo)
        write(repo, "README.md", "Public\n")
        write(repo, "VERSION", "1.0.0\n")
        commit(repo)
        script = pathlib.Path(__file__).with_name("export_public.py")
        check_proc = subprocess.run([sys.executable, "-I", str(script), "--repo", str(repo), "--check"], capture_output=True, text=True)
        self.assertNotEqual(check_proc.returncode, 0)
        self.assertIn("deny list", (check_proc.stderr + check_proc.stdout).lower())
        export_proc = subprocess.run([sys.executable, "-I", str(script), "--repo", str(repo)], capture_output=True, text=True)
        self.assertNotEqual(export_proc.returncode, 0)
        self.assertIn("deny list", (export_proc.stderr + export_proc.stdout).lower())
        skip_ok = subprocess.run([sys.executable, "-I", str(script), "--repo", str(repo), "--skip-deny-list"], capture_output=True, text=True)
        self.assertEqual(skip_ok.returncode, 0, skip_ok.stderr)
        write(repo, "apps/leak.txt", _fake_dev_email("leak") + "\n")
        commit(repo)
        skip_leak = subprocess.run([sys.executable, "-I", str(script), "--repo", str(repo), "--skip-deny-list"], capture_output=True, text=True)
        self.assertNotEqual(skip_leak.returncode, 0)
        self.assertIn("apps/leak.txt:1:dev-email-domain", skip_leak.stderr)

    def test_content_gate_rejects_invalid_deny_list(self):
        bad_cases = [
            {"unknown": []},
            {"literals": [""]},
            {"patterns": ["[unclosed"]},
            {"ipv4_allow": {"apps/": ["not-a-cidr"]}},
            {"exempt_paths": ["../escape"]},
        ]
        for idx, payload in enumerate(bad_cases):
            deny = _write_deny(self.root / f"bad_{idx}.json", payload)
            with self.subTest(idx=idx), self.assertRaises(ValueError) as ctx:
                load_deny_list(self.source, deny_path=deny, require=True)
            self.assertNotIn("[unclosed", str(ctx.exception))


if __name__ == "__main__":
    unittest.main()
