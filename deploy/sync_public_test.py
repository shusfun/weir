import unittest
from unittest import mock

import sync_public
from export_public import git, snapshot, tree
from public_test_support import GitFixture, NOTES, commit, write
from sync_public import advance_version, synchronize, wait_for_release


class SyncTests(GitFixture):
    def test_first_export_preserves_public_history_and_is_idempotent(self):
        self.make_public()
        report = synchronize(self.source, self.public, "v1.0.0")
        public_commit = report["public_commit"]
        self.assertEqual(tree(self.public, public_commit)[1], snapshot(self.source)[1])
        self.assertEqual(git(self.public, "rev-parse", public_commit + "^").decode().strip(), self.seed_commit)
        self.assertTrue(self.command_fails(self.public, "cat-file", "-e", self.source_commit))
        self.assertFalse((self.public / "apps/obsolete.go").exists())
        self.assertFalse((self.public / "AGENTS.md").exists())
        self.assertEqual(synchronize(self.source, self.public, "v1.0.0")["public_commit"], public_commit)

    def test_later_release_deletes_files(self):
        self.make_public()
        synchronize(self.source, self.public, "v1.0.0")
        (self.source / "apps/main.go").unlink()
        write(self.source, "apps/new.go", "new")
        write(self.source, "VERSION", "1.0.1\n")
        write(self.source, ".github/release-notes/v1.0.1.md", NOTES)
        latest = commit(self.source)
        git(self.source, "update-ref", "refs/remotes/origin/main", latest)
        git(self.source, "tag", "v1.0.1")
        report = synchronize(self.source, self.public, "v1.0.1")
        self.assertNotIn("apps/main.go", tree(self.public, report["public_commit"])[1])

    def test_preview_does_not_push_or_change_public_worktree(self):
        self.make_public()
        before = git(self.public, "rev-parse", "HEAD")
        report = synchronize(self.source, self.public, "v1.0.0", dry_run=True)
        self.assertIsNone(report["public_commit"])
        self.assertEqual(git(self.public, "rev-parse", "HEAD"), before)
        self.assertEqual(git(self.public, "status", "--porcelain"), b"")
        self.assertTrue(self.command_fails(self.remote, "rev-parse", "--verify", "refs/tags/v1.0.0"))

    def test_main_preview_works_before_a_release_tag_exists(self):
        self.make_public()
        git(self.source, "tag", "--delete", "v1.0.0")
        (self.source / ".github/release-notes/v1.0.0.md").unlink()
        latest = commit(self.source)
        git(self.source, "update-ref", "refs/remotes/origin/main", latest)
        report = synchronize(self.source, self.public, "main", dry_run=True)
        self.assertEqual(report["tag"], "v1.0.0")
        self.assertIsNone(report["public_commit"])

    def test_release_notes_and_main_ancestry_are_required_to_publish(self):
        self.make_public()
        write(self.source, "VERSION", "1.0.1\n")
        latest = commit(self.source)
        git(self.source, "tag", "v1.0.1")
        with self.assertRaises(ValueError):
            synchronize(self.source, self.public, "v1.0.1")
        git(self.source, "update-ref", "refs/remotes/origin/main", latest)
        with self.assertRaises(ValueError):
            synchronize(self.source, self.public, "v1.0.1")

    def test_conflicting_existing_tag_refused(self):
        self.make_public()
        git(self.public, "tag", "v1.0.0")
        git(self.public, "push", "origin", "v1.0.0")
        with self.assertRaisesRegex(ValueError, "does not match"):
            synchronize(self.source, self.public, "v1.0.0")

    def test_atomic_push_rejects_concurrent_main_without_creating_tag(self):
        self.make_public()
        other = self.root / "other"
        git(self.root, "clone", str(self.remote), str(other))
        git(other, "config", "user.name", "Concurrent")
        git(other, "config", "user.email", "concurrent@example.invalid")
        real_git = sync_public.git

        def concurrent(repo, *args, **kwargs):
            if args[:2] == ("push", "--atomic"):
                write(other, "README.md", "concurrent change\n")
                commit(other)
                git(other, "push", "origin", "main")
            return real_git(repo, *args, **kwargs)

        with mock.patch("sync_public.git", side_effect=concurrent), self.assertRaises(ValueError):
            synchronize(self.source, self.public, "v1.0.0")
        self.assertTrue(self.command_fails(self.remote, "rev-parse", "--verify", "refs/tags/v1.0.0"))

    def test_failed_and_timed_out_public_build_never_confirms_release(self):
        run = {"id": 7, "head_sha": "abc", "head_branch": "v1.0.0", "status": "completed", "conclusion": "failure", "html_url": "https://example.invalid/run/7"}
        with mock.patch("sync_public.gh", return_value={"workflow_runs": [run]}), mock.patch("sync_public.verify_remote") as verify:
            with self.assertRaisesRegex(ValueError, "workflow failed"):
                wait_for_release("fixture/public", "v1.0.0", "abc", timeout=1)
            verify.assert_not_called()
        with self.assertRaisesRegex(ValueError, "timed out"):
            wait_for_release("fixture/public", "v1.0.0", "abc", timeout=0)

    def test_success_matches_sha_and_tag_not_latest_unrelated_run(self):
        good = {"id": 1, "head_sha": "abc", "head_branch": "v1.0.0", "status": "completed", "conclusion": "success"}
        unrelated = {**good, "id": 99, "head_branch": "v2.0.0", "conclusion": "failure"}
        with mock.patch("sync_public.gh", return_value={"workflow_runs": [good, unrelated]}), mock.patch("sync_public.verify_remote") as verify:
            wait_for_release("fixture/public", "v1.0.0", "abc", timeout=1)
            verify.assert_called_once_with("fixture/public", "v1.0.0", "abc")

    def test_advance_private_only_and_retry(self):
        remote = self.root / "private.git"
        git(self.root, "init", "--bare", "--initial-branch=main", str(remote))
        git(self.source, "remote", "add", "origin", str(remote))
        git(self.source, "push", "origin", "main")
        advance_version(self.source, "1.0.0", self.source_commit)
        self.assertEqual(git(remote, "show", "main:VERSION"), b"1.0.1\n")
        advance_version(self.source, "1.0.0", self.source_commit)
        self.assertEqual(git(remote, "rev-list", "--count", "main").strip(), b"2")

    def test_empty_public_remote_first_export_creates_orphan_commit(self):
        self.remote = self.root / "empty-public.git"
        git(self.root, "init", "--bare", "--initial-branch=main", str(self.remote))
        self.public = self.root / "empty-public"
        git(self.root, "clone", str(self.remote), str(self.public))

        preview = synchronize(self.source, self.public, "v1.0.0", dry_run=True)
        self.assertIsNone(preview["public_commit"])
        self.assertTrue(preview["changed_files"])
        self.assertEqual(git(self.remote, "for-each-ref"), b"")

        report = synchronize(self.source, self.public, "v1.0.0")
        public_commit = report["public_commit"]
        self.assertIsNotNone(public_commit)
        self.assertEqual(tree(self.public, public_commit)[1], snapshot(self.source)[1])
        parents = git(self.public, "rev-list", "--parents", "-n", "1", public_commit).decode().strip().split()
        self.assertEqual(parents, [public_commit])
        self.assertEqual(git(self.public, "log", "-1", "--format=%s", public_commit).decode().strip(), "chore: release v1.0.0")
        self.assertEqual(git(self.public, "log", "-1", "--format=%an", public_commit).decode().strip(), "github-actions[bot]")
        self.assertEqual(git(self.remote, "rev-parse", "refs/heads/main").decode().strip(), public_commit)
        self.assertEqual(git(self.remote, "rev-parse", "refs/tags/v1.0.0").decode().strip(), public_commit)
        self.assertEqual(synchronize(self.source, self.public, "v1.0.0")["public_commit"], public_commit)

    def test_git_init_public_dir_works_for_empty_and_existing_remote(self):
        # Empty remote with a freshly git-init'd public directory (no commits yet).
        empty_remote = self.root / "init-empty.git"
        git(self.root, "init", "--bare", "--initial-branch=main", str(empty_remote))
        empty_public = self.root / "init-empty-public"
        git(self.root, "init", "-b", "main", str(empty_public))
        git(empty_public, "remote", "add", "origin", str(empty_remote))

        preview = synchronize(self.source, empty_public, "v1.0.0", dry_run=True)
        self.assertIsNone(preview["public_commit"])
        self.assertTrue(preview["changed_files"])
        self.assertEqual(git(empty_remote, "for-each-ref"), b"")

        first = synchronize(self.source, empty_public, "v1.0.0")
        first_commit = first["public_commit"]
        self.assertEqual(tree(empty_public, first_commit)[1], snapshot(self.source)[1])
        self.assertEqual(git(empty_remote, "rev-parse", "refs/heads/main").decode().strip(), first_commit)
        self.assertEqual(git(empty_remote, "rev-parse", "refs/tags/v1.0.0").decode().strip(), first_commit)

        # Existing remote main with a freshly git-init'd public directory (no commits yet).
        existing_public = self.root / "init-existing-public"
        git(self.root, "init", "-b", "main", str(existing_public))
        git(existing_public, "remote", "add", "origin", str(empty_remote))
        self.assertEqual(synchronize(self.source, existing_public, "v1.0.0")["public_commit"], first_commit)

        write(self.source, "apps/added.go", "package main\n")
        write(self.source, "VERSION", "1.0.1\n")
        write(self.source, ".github/release-notes/v1.0.1.md", NOTES)
        latest = commit(self.source)
        git(self.source, "update-ref", "refs/remotes/origin/main", latest)
        git(self.source, "tag", "v1.0.1")
        second = synchronize(self.source, existing_public, "v1.0.1")
        second_commit = second["public_commit"]
        self.assertEqual(git(existing_public, "rev-parse", second_commit + "^").decode().strip(), first_commit)
        self.assertEqual(git(empty_remote, "rev-parse", "refs/heads/main").decode().strip(), second_commit)
        self.assertEqual(git(empty_remote, "rev-parse", "refs/tags/v1.0.1").decode().strip(), second_commit)

    def test_sync_requires_deny_list_and_blocks_content_violation(self):
        self.make_public()
        deny_file = self.source / "private" / "public-export-deny.json"
        original_deny = deny_file.read_text(encoding="utf-8") if deny_file.exists() else None
        if deny_file.exists():
            deny_file.unlink()
        with self.assertRaisesRegex(ValueError, "deny list"):
            synchronize(self.source, self.public, "v1.0.0")
        if original_deny is not None:
            deny_file.write_text(original_deny, encoding="utf-8")
        else:
            write(self.source, "private/public-export-deny.json", '{"literals":[],"patterns":[],"ipv4_allow":{},"exempt_paths":[]}\n')
        leak = "leak" + "@" + "dev" + ".test"
        write(self.source, "apps/leak.go", f'package main\n// {leak}\n')
        write(self.source, "VERSION", "1.0.1\n")
        write(self.source, ".github/release-notes/v1.0.1.md", NOTES)
        latest = commit(self.source)
        git(self.source, "update-ref", "refs/remotes/origin/main", latest)
        git(self.source, "tag", "v1.0.1")
        with self.assertRaises(ValueError) as ctx:
            synchronize(self.source, self.public, "v1.0.1")
        self.assertIn("apps/leak.go:2:dev-email-domain", str(ctx.exception))
        self.assertNotIn(leak, str(ctx.exception))


if __name__ == "__main__":
    unittest.main()
