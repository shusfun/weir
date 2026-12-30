"""Zero-residual guard against unreviewed sleep polling in workflows and deploy scripts."""
import ast
import dataclasses
import pathlib
import re
import tempfile
import unittest


REPO_ROOT = pathlib.Path(__file__).resolve().parent.parent
SELF_PATH = pathlib.Path(__file__).resolve()
SCAN_DIRS = (".github/workflows", "deploy")
SCRIPT_EXTENSIONS = frozenset({".yml", ".yaml", ".sh", ".py", ".mjs", ".js", ".ps1"})

# Match actual sleep/wait calls while avoiding prose words and indentation assumptions.
SLEEP_PATTERNS = (
    ("shell-sleep", re.compile(r"(?<![A-Za-z0-9_.-])sleep\s+(?:\d+(?:\.\d+)?[smhd]?|\$\{?[A-Za-z_][A-Za-z0-9_]*\}?)")),
    ("popen-sleep", re.compile(r'\[\s*["\']sleep["\']\s*,\s*["\']\d+')),
    ("call-sleep", re.compile(r"(?<![A-Za-z0-9_])(?:time\.|asyncio\.|Thread\.)?sleep\s*\(")),
    ("ps-start-sleep", re.compile(r"\bStart-Sleep\b", re.IGNORECASE)),
    ("js-set-timeout", re.compile(r"\bsetTimeout\s*\(")),
)


@dataclasses.dataclass(frozen=True)
class AllowEntry:
    path: str
    scope: str
    snippet: str
    reason: str


# Every entry is validated against live code so stale allowlist items fail the guard.
ALLOWLIST = (
    AllowEntry(
        path=".github/workflows/sing-box.yml",
        scope="wait_ready",
        snippet="sleep 0.2",
        reason="有界条件等待（seq 1 50 且监控 pid 存活），等待本地 sing-box API 就绪",
    ),
    AllowEntry(
        path="deploy/check_browser.mjs",
        scope="abort.abort()",
        snippet="setTimeout(() => abort.abort(), 15000)",
        reason="AbortController 请求超时控制，finally 中 clearTimeout，非 sleep 轮询",
    ),
    AllowEntry(
        path="deploy/check_browser.py",
        scope="run_browser",
        snippet="time.sleep(0.1)",
        reason="带 20s deadline 的条件等待（监控进程存活与 listener.json 就绪）",
    ),
    AllowEntry(
        path="deploy/check_clients_docker.py",
        scope="wait_api",
        snippet="time.sleep(0.3)",
        reason="带 deadline 的条件等待，等待 controller /version 就绪",
    ),
    AllowEntry(
        path="deploy/check_runner_test.py",
        scope="execute",
        snippet="time.sleep(0.03)",
        reason="测试桩模拟并发批次重叠，以验证并行调度器行为",
    ),
    AllowEntry(
        path="deploy/check_upgrade.py",
        scope="launch",
        snippet="time.sleep(.25)",
        reason="有界条件等待（range(120) 且监控 process.poll()），等待 /healthz 达预期",
    ),
    AllowEntry(
        path="deploy/check_upgrade.py",
        scope="launch_gate",
        snippet="time.sleep(.25)",
        reason="有界条件等待（range(80) 且监控 helper.poll()），等待 Unix socket 就绪",
    ),
    AllowEntry(
        path="deploy/check_upgrade.py",
        scope="wait_for_gate",
        snippet="time.sleep(.5)",
        reason="有界条件等待（range(100)），等待 Gate 上线并应用目标配置版本",
    ),
    AllowEntry(
        path="deploy/check_upgrade.py",
        scope="check_client",
        snippet="time.sleep(.25)",
        reason="有界条件等待（range(30) 且监控 client.poll()），等待探针经 Gate 连通",
    ),
    AllowEntry(
        path="deploy/check_upgrade.py",
        scope="exercise",
        snippet="sleep 1",
        reason="有界条件等待（seq 1 150），等待隔离测试容器 PostgreSQL pg_isready",
    ),
    AllowEntry(
        path="deploy/install.sh",
        scope="--health-check",
        snippet="sleep 1",
        reason="有界条件等待（默认上限 60 次），等待 center 健康检查通过",
    ),
    AllowEntry(
        path="deploy/install.sh",
        scope="helper-health",
        snippet="sleep 1",
        reason="有界条件等待（最多 5 次），等待 gate helper-health 就绪",
    ),
    AllowEntry(
        path="deploy/install_cleanup_test.py",
        scope="test_in_use_release_is_preserved_until_next_install",
        snippet='subprocess.Popen(["sleep", "60"]',
        reason="测试桩模拟占用旧 release 工作目录的存活进程",
    ),
    AllowEntry(
        path="deploy/install_cleanup_test.py",
        scope="test_killed_installer_recovers_durable_host_snapshot",
        snippet="sleep 60",
        reason="测试桩 mock systemctl restart 挂起，用于注入崩溃并测试恢复",
    ),
    AllowEntry(
        path="deploy/install_cleanup_test.py",
        scope="test_killed_installer_recovers_durable_host_snapshot",
        snippet="time.sleep(0.02)",
        reason="测试内带 15s deadline 的条件等待（监控 proc.poll() 与标记文件）",
    ),
    AllowEntry(
        path="deploy/install_online_test.py",
        scope="setUp",
        snippet="exec sleep 30",
        reason="测试桩 mock curl 下载挂起，用于验证中断清理",
    ),
    AllowEntry(
        path="deploy/install_online_test.py",
        scope="test_terminate_during_download_removes_workdir",
        snippet="sleep 0.1",
        reason="测试内有界条件等待（seq 1 100），等待 mock 挂起标记写入",
    ),
    AllowEntry(
        path="deploy/isolated_client_diagnostics.py",
        scope="compare",
        snippet="time.sleep(.05)",
        reason="带 10s deadline 的条件等待（监控 process.poll()），等待隔离客户端端口监听",
    ),
    AllowEntry(
        path="deploy/render_diff_cmd.py",
        scope="_render_diff_main",
        snippet="sleep 0.5",
        reason="有界条件等待（seq 1 60），等待隔离测试容器 PostgreSQL pg_isready",
    ),
    AllowEntry(
        path="deploy/render_diff_fixture.py",
        scope="wait_health",
        snippet="time.sleep(0.2)",
        reason="带 deadline 的条件等待（监控 proc.poll()），等待 center /healthz 就绪",
    ),
    AllowEntry(
        path="deploy/sync_public.py",
        scope="wait_for_release",
        snippet="time.sleep(min(interval, max(0, deadline - time.monotonic())))",
        reason="带 deadline 等待外部公开仓库 release.yml 完成",
    ),
)


def _python_function_scopes(source):
    tree = ast.parse(source)
    spans = []
    for node in ast.walk(tree):
        if isinstance(node, (ast.FunctionDef, ast.AsyncFunctionDef)):
            end = getattr(node, "end_lineno", node.lineno)
            spans.append((node.lineno, end, node.name))
    spans.sort(key=lambda item: (item[1] - item[0], item[0]))
    return spans


def _scope_for_python_line(spans, line_no):
    for start, end, name in spans:
        if start <= line_no <= end:
            return name
    return "<module>"


def _is_comment_line(text, suffix):
    stripped = text.strip()
    if not stripped:
        return True
    if suffix in {".py", ".sh", ".yml", ".yaml", ".ps1"} and stripped.startswith("#"):
        return True
    if suffix in {".mjs", ".js"} and (stripped.startswith("//") or stripped.startswith("/*") or stripped.startswith("*")):
        return True
    return False


def _iter_target_files(root):
    root = pathlib.Path(root)
    files = []
    for rel_dir in SCAN_DIRS:
        base = root / rel_dir
        if not base.is_dir():
            continue
        for path in sorted(base.rglob("*")):
            if path.is_file() and path.suffix.lower() in SCRIPT_EXTENSIONS and path.resolve() != SELF_PATH:
                files.append(path)
    return files


def _matches_entry(entry, rel_path, suffix, lines, line_no, py_scope):
    if entry.path != rel_path:
        return False
    line = lines[line_no - 1]
    if entry.snippet not in line:
        return False
    if suffix == ".py":
        return py_scope == entry.scope
    # For shell/YAML/JS/PS1 scripts, verify semantic scope in the nearby preceding block (max 15 lines).
    window_start = max(0, line_no - 15)
    window = "\n".join(lines[window_start:line_no])
    return entry.scope in window


def scan_sleep_calls(root, allowlist=ALLOWLIST):
    violations = []
    matched_entries = set()
    root = pathlib.Path(root)
    for path in _iter_target_files(root):
        rel_path = path.relative_to(root).as_posix()
        suffix = path.suffix.lower()
        text = path.read_text(encoding="utf-8")
        lines = text.splitlines()
        py_spans = _python_function_scopes(text) if suffix == ".py" else None
        for line_no, line in enumerate(lines, 1):
            if _is_comment_line(line, suffix):
                continue
            kind = next((name for name, pat in SLEEP_PATTERNS if pat.search(line)), None)
            if kind is None:
                continue
            py_scope = _scope_for_python_line(py_spans, line_no) if py_spans is not None else None
            hit_entries = [
                idx for idx, entry in enumerate(allowlist)
                if _matches_entry(entry, rel_path, suffix, lines, line_no, py_scope)
            ]
            if hit_entries:
                matched_entries.update(hit_entries)
            else:
                scope_label = py_scope if py_scope is not None else "-"
                violations.append(f"{rel_path}:{line_no} [{kind} scope={scope_label}] {line.strip()}")
    stale = [
        f"{entry.path} (scope={entry.scope}, snippet={entry.snippet})"
        for idx, entry in enumerate(allowlist)
        if idx not in matched_entries
    ]
    return violations, stale


class NoSleepPollingGuardTests(unittest.TestCase):
    def test_current_repo_has_no_unreviewed_sleep_and_no_stale_allowlist(self):
        violations, stale = scan_sleep_calls(REPO_ROOT, ALLOWLIST)
        self.assertEqual(violations, [], "Unreviewed sleep calls found:\n" + "\n".join(violations))
        self.assertEqual(stale, [], "Stale sleep allowlist entries found:\n" + "\n".join(stale))

    def test_guard_module_has_no_sleep_call_ast(self):
        tree = ast.parse(SELF_PATH.read_text(encoding="utf-8"))
        calls = []
        for node in ast.walk(tree):
            if isinstance(node, ast.Call):
                func = node.func
                if isinstance(func, ast.Name) and func.id == "sleep":
                    calls.append(node.lineno)
                elif isinstance(func, ast.Attribute) and func.attr == "sleep":
                    calls.append(node.lineno)
        self.assertEqual(calls, [], f"Guard module must not call sleep: lines {calls}")

    def test_rejects_workflow_gh_run_sleep_loop_and_other_sleep_forms(self):
        shell_sleep = "sle" + "ep 10"
        py_sleep = "time." + "sleep(1)"
        ps_sleep = "Start-" + "Sleep -Seconds 2"
        js_timeout = "setTime" + "out(() => {}, 100)"
        with tempfile.TemporaryDirectory(prefix="weir-sleep-guard-") as tmp:
            root = pathlib.Path(tmp)
            wf = root / ".github/workflows/poll.yml"
            wf.parent.mkdir(parents=True)
            wf.write_text(
                "jobs:\n  wait:\n    steps:\n      - run: |\n"
                f"          while true; do gh run view 1; {shell_sleep}; done\n",
                encoding="utf-8",
            )
            sh = root / "deploy/bad.sh"
            sh.parent.mkdir(parents=True)
            sh.write_text(f"#!/bin/sh\nwhile true; do\n  {shell_sleep}\ndone\n", encoding="utf-8")
            py = root / "deploy/bad.py"
            py.write_text(f"import time\ndef wait():\n    {py_sleep}\n", encoding="utf-8")
            ps1 = root / "deploy/bad.ps1"
            ps1.write_text(f"{ps_sleep}\n", encoding="utf-8")
            mjs = root / "deploy/bad.mjs"
            mjs.write_text(f"{js_timeout};\n", encoding="utf-8")

            violations, stale = scan_sleep_calls(root, ())
            self.assertEqual(stale, [])
            joined = "\n".join(violations)
            self.assertIn(".github/workflows/poll.yml:5", joined)
            self.assertIn("deploy/bad.sh:3", joined)
            self.assertIn("deploy/bad.py:3", joined)
            self.assertIn("deploy/bad.ps1:1", joined)
            self.assertIn("deploy/bad.mjs:1", joined)

    def test_allowlist_passes_regardless_of_indentation_and_ignores_comments(self):
        py_sleep = "time." + "sleep(0.5)"
        shell_sleep = "sle" + "ep 2"
        js_timeout = "setTime" + "out(() => {}, 10)"
        with tempfile.TemporaryDirectory(prefix="weir-sleep-guard-") as tmp:
            root = pathlib.Path(tmp)
            py = root / "deploy/helper.py"
            py.parent.mkdir(parents=True)
            py.write_text(
                "import time\n"
                f"# {py_sleep}\n"
                "def poll_ready():\n"
                f"        {py_sleep}\n",
                encoding="utf-8",
            )
            sh = root / "deploy/wait.sh"
            sh.write_text(
                f"# {shell_sleep}\n"
                "wait_ok() {\n"
                f"    {shell_sleep}\n"
                "}\n",
                encoding="utf-8",
            )
            mjs = root / "deploy/note.mjs"
            mjs.write_text(f"// {js_timeout}\n", encoding="utf-8")
            allow = (
                AllowEntry("deploy/helper.py", "poll_ready", py_sleep, "test allow"),
                AllowEntry("deploy/wait.sh", "wait_ok", shell_sleep, "test allow"),
            )
            violations, stale = scan_sleep_calls(root, allow)
            self.assertEqual(violations, [])
            self.assertEqual(stale, [])

    def test_stale_allowlist_entry_fails_guard(self):
        py_sleep = "time." + "sleep(1)"
        with tempfile.TemporaryDirectory(prefix="weir-sleep-guard-") as tmp:
            root = pathlib.Path(tmp)
            py = root / "deploy/clean.py"
            py.parent.mkdir(parents=True)
            py.write_text("def done():\n    return True\n", encoding="utf-8")
            allow = (
                AllowEntry("deploy/clean.py", "done", py_sleep, "removed call"),
                AllowEntry("deploy/missing.sh", "wait", "sle" + "ep 1", "deleted file"),
            )
            violations, stale = scan_sleep_calls(root, allow)
            self.assertEqual(violations, [])
            self.assertEqual(len(stale), 2)
            self.assertIn("deploy/clean.py", stale[0])
            self.assertIn("deploy/missing.sh", stale[1])

    def test_unlisted_sleep_in_same_function_still_fails(self):
        allowed_call = "time." + "sleep(0.1)"
        extra_call = "time." + "sleep(9)"
        with tempfile.TemporaryDirectory(prefix="weir-sleep-guard-") as tmp:
            root = pathlib.Path(tmp)
            py = root / "deploy/mix.py"
            py.parent.mkdir(parents=True)
            py.write_text(
                "import time\n"
                "def poll():\n"
                f"    {allowed_call}\n"
                f"    {extra_call}\n",
                encoding="utf-8",
            )
            allow = (AllowEntry("deploy/mix.py", "poll", allowed_call, "bounded"),)
            violations, stale = scan_sleep_calls(root, allow)
            self.assertEqual(stale, [])
            self.assertEqual(len(violations), 1)
            self.assertIn("deploy/mix.py:4", violations[0])


if __name__ == "__main__":
    unittest.main()
