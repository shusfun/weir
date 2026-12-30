"""Repository-level guard running export_public content checks against HEAD."""
import io
import json
import pathlib
import sys
import unittest

from export_public import DENY_LIST_RELATIVE, snapshot
from public_test_support import GitFixture, commit, init, write


REPO_ROOT = pathlib.Path(__file__).resolve().parent.parent


def _fake_dev_email(user):
    return user + "@" + "dev" + ".test"


def check_repo_head(repo, ref="HEAD", stream=None):
    """Run the export snapshot content gate against repo@ref.

    When private/public-export-deny.json is absent (e.g. in clean worktrees or
    the public repository), generic rules still run and the absence is printed
    explicitly so the check is never silently skipped.
    """
    out = sys.stderr if stream is None else stream
    deny_file = pathlib.Path(repo) / DENY_LIST_RELATIVE
    deny_present = deny_file.is_file()
    if not deny_present:
        print(
            f"export_public_repo_test: {DENY_LIST_RELATIVE.as_posix()} not found; "
            "running generic content rules only (private deny list unavailable)",
            file=out,
            flush=True,
        )
    commit_id, files = snapshot(
        repo,
        ref=ref,
        strict=False,
        skip_deny_list=False,
        require_deny=False,
    )
    return commit_id, len(files), deny_present


class ExportPublicRepoGuardTests(GitFixture):
    def test_current_repo_head_passes_export_content_gate(self):
        notice = io.StringIO()
        commit_id, file_count, deny_present = check_repo_head(REPO_ROOT, ref="HEAD", stream=notice)
        self.assertTrue(commit_id)
        self.assertGreater(file_count, 0)
        if not deny_present:
            self.assertIn(DENY_LIST_RELATIVE.as_posix(), notice.getvalue())
            self.assertIn("generic content rules only", notice.getvalue())
            print(notice.getvalue(), end="", file=sys.stderr, flush=True)

    def test_fixture_without_deny_list_passes_when_clean_and_reports_absence(self):
        repo = self.root / "clean_no_deny"
        init(repo)
        write(repo, "README.md", "Public\n")
        write(repo, "VERSION", "1.0.0\n")
        commit(repo)
        notice = io.StringIO()
        _, file_count, deny_present = check_repo_head(repo, ref="HEAD", stream=notice)
        self.assertEqual(file_count, 2)
        self.assertFalse(deny_present)
        self.assertIn(DENY_LIST_RELATIVE.as_posix(), notice.getvalue())
        self.assertIn("generic content rules only", notice.getvalue())

    def test_fixture_without_deny_list_rejects_dev_email_domain(self):
        repo = self.root / "leak_no_deny"
        init(repo)
        write(repo, "README.md", "Public\n")
        bad_email = _fake_dev_email("user")
        write(repo, "apps/console/test/sample.test.mjs", f'const email = "{bad_email}";\n')
        commit(repo)
        notice = io.StringIO()
        with self.assertRaises(ValueError) as ctx:
            check_repo_head(repo, ref="HEAD", stream=notice)
        msg = str(ctx.exception)
        self.assertIn("apps/console/test/sample.test.mjs:1:dev-email-domain", msg)
        self.assertNotIn(bad_email, msg)
        self.assertIn(DENY_LIST_RELATIVE.as_posix(), notice.getvalue())

    def test_fixture_with_deny_list_passes_when_clean_and_rejects_dev_email(self):
        notice = io.StringIO()
        _, _, deny_present = check_repo_head(self.source, ref="HEAD", stream=notice)
        self.assertTrue(deny_present)
        self.assertEqual(notice.getvalue(), "")

        bad_email = _fake_dev_email("user")
        write(self.source, "apps/console/test/bad.test.mjs", f'const email = "{bad_email}";\n')
        commit(self.source)
        with self.assertRaises(ValueError) as ctx:
            check_repo_head(self.source, ref="HEAD", stream=notice)
        msg = str(ctx.exception)
        self.assertIn("apps/console/test/bad.test.mjs:1:dev-email-domain", msg)
        self.assertNotIn(bad_email, msg)

    def test_fixture_with_deny_list_enforces_private_literals(self):
        marker = "PRIVATE_" + "TEST_DENY_MARKER"
        deny_path = self.source / DENY_LIST_RELATIVE
        deny_path.write_text(
            json.dumps({"literals": [marker], "patterns": [], "ipv4_allow": {}, "exempt_paths": []}),
            encoding="utf-8",
        )
        write(self.source, "apps/secret.txt", marker + "\n")
        commit(self.source)
        with self.assertRaises(ValueError) as ctx:
            check_repo_head(self.source, ref="HEAD", stream=io.StringIO())
        msg = str(ctx.exception)
        self.assertIn("apps/secret.txt:1:deny-literal[0]", msg)
        self.assertNotIn(marker, msg)


if __name__ == "__main__":
    unittest.main()
