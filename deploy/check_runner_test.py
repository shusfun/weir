import argparse
import io
import pathlib
import subprocess
import tempfile
import threading
import time
import unittest
from contextlib import redirect_stderr
from unittest.mock import patch

import check
from scenario_run import ScenarioRun


class CheckRunnerTests(unittest.TestCase):
    def execute_checks(self, go_mod="module github.com/shusfun/weir\n\ngo 1.27.5\n", **options):
        commands = []
        def execute(command, **kwargs):
            commands.append((command, kwargs))
            output = b''
            if '-c' in command:
                pathlib.Path(command[command.index('-o') + 1]).write_bytes(b'binary')
            elif '-list' in command or '-test.list' in command:
                output = b'TestStorage\n'
            elif '-json' in command or '-test.run' in command:
                pattern = command[command.index('-run') + 1] if '-run' in command else command[command.index('-test.run') + 1]
                name = 'TestADRTraceSmoke' if 'TestADRTraceSmoke' in pattern else 'TestStorage'
                output = ('{"Package":"pkg","Test":"' + name + '","Action":"pass"}\n').encode()
            return subprocess.CompletedProcess(command, 0, output, b'')
        args = argparse.Namespace(postgres=False, run='.', smoke_only=False, center_only=False,
                                  batch_size=30, linux=False, race=False, image='debian:bookworm-slim',
                                  upstream=False, storage_scale=False, resume=None)
        vars(args).update(options)
        with tempfile.TemporaryDirectory() as directory:
            root = pathlib.Path(directory)
            (root / 'go.mod').write_text(go_mod, encoding='utf-8')
            with ScenarioRun(root, root / 'runs', execute, snapshot=lambda: {'commit': 'a', 'worktree_sha256': 'b'}) as run:
                check.execute_checks(run, args, root)
            self.assertEqual(run.exit_code, 0)
        return commands

    def test_postgres_also_executes_store_integration_after_center(self):
        commands = self.execute_checks(postgres=True)
        backend = next((cmd, kwargs) for cmd, kwargs in commands if './internal/store' in cmd)
        self.assertEqual(backend[1]['env']['WEIR_INTEGRATION'], '1')
        self.assertEqual(backend[1]['env']['WEIR_CENTER_STORE'], 'postgres')
        self.assertFalse(any('./internal/gate' in cmd for cmd, _ in commands))
        center = next(i for i, (cmd, _) in enumerate(commands) if '-run' in cmd and 'TestStorage' in cmd[cmd.index('-run') + 1])
        self.assertLess(center, commands.index(backend))

    def test_linux_cross_compiles_and_executes_real_test_binary(self):
        commands = self.execute_checks(linux=True, postgres=True)
        compile_cmd, compile_opts = next((cmd, opts) for cmd, opts in commands if '-c' in cmd)
        self.assertEqual(compile_opts['env']['GOOS'], 'linux')
        self.assertEqual(compile_opts['env']['CGO_ENABLED'], '0')
        test = next(cmd for cmd, _ in commands if '-test.run' in cmd)
        self.assertIn('test2json', test)
        self.assertIn('WEIR_TEST_HOST=host.docker.internal', test)
        self.assertIn('/t/center.test', test)
        self.assertTrue(any(value.endswith(':/t/center.test:ro') for value in test))
        self.assertFalse(any('./internal/store' in cmd for cmd, _ in commands))

    def test_default_backend_includes_original_subscription_package(self):
        commands = self.execute_checks()
        self.assertTrue(any('./internal/sub' in cmd for cmd, _ in commands))
        self.assertTrue(any('./internal/browsertest/...' in cmd for cmd, _ in commands))

    def test_linux_and_race_are_mutually_exclusive(self):
        err = io.StringIO()
        with redirect_stderr(err):
            with self.assertRaises(SystemExit) as ctx:
                check.parse_args(['--linux', '--race'])
        self.assertEqual(ctx.exception.code, 2)
        self.assertIn('--linux and --race', err.getvalue())

    def test_race_and_upstream_are_mutually_exclusive(self):
        err = io.StringIO()
        with redirect_stderr(err):
            with self.assertRaises(SystemExit) as ctx:
                check.parse_args(['--race', '--upstream'])
        self.assertEqual(ctx.exception.code, 2)
        self.assertIn('--race', err.getvalue())

    def test_race_builds_docker_command_with_cache_volumes_and_go_mod_version(self):
        commands = self.execute_checks(go_mod='module github.com/shusfun/weir\n\ngo 1.99.3\n', race=True)
        center = next(cmd for cmd, _ in commands if './internal/center/' in cmd and '-run' in cmd and 'TestStorage' in cmd[cmd.index('-run') + 1])
        self.assertEqual(center[:3], ['docker', 'run', '--rm'])
        self.assertIn('CGO_ENABLED=1', center)
        self.assertIn('-race', center)
        self.assertIn('-timeout=60m', center)
        self.assertIn('golang:1.99.3-bookworm', center)
        self.assertTrue(any(v.startswith('weir-race-') for v in center))
        self.assertTrue(any(v.startswith('weir.scenario=') for v in center))
        self.assertIn('weir-race-gomod:/go/pkg/mod', center)
        self.assertIn('weir-race-gocache:/root/.cache/go-build', center)
        self.assertTrue(any(v.endswith(':/workspace:ro') for v in center))
        self.assertNotIn('--add-host', center)
        backend = next(cmd for cmd, _ in commands if './internal/store/' in cmd)
        self.assertIn('./internal/taskqueue/', backend)
        self.assertIn('./internal/gate/', backend)
        self.assertIn('-race', backend)
        self.assertIn('-timeout=60m', backend)
        self.assertFalse(any(cmd[:2] == ['go', 'build'] or cmd[:2] == ['go', 'vet'] for cmd, _ in commands))

    def test_race_with_postgres_adds_host_gateway_and_test_host(self):
        commands = self.execute_checks(race=True, postgres=True, center_only=True)
        center = next(cmd for cmd, _ in commands if './internal/center/' in cmd and '-run' in cmd and 'TestStorage' in cmd[cmd.index('-run') + 1])
        self.assertIn('--add-host', center)
        self.assertIn('host.docker.internal:host-gateway', center)
        self.assertIn('WEIR_TEST_HOST=host.docker.internal', center)
        self.assertIn('WEIR_CENTER_STORE=postgres', center)
        self.assertIn('WEIR_INTEGRATION=1', center)
        self.assertFalse(any('./internal/store/' in cmd for cmd, _ in commands))

    def test_default_timeouts_remain_unchanged(self):
        commands = self.execute_checks()
        center = next(cmd for cmd, _ in commands if './internal/center' in cmd and '-run' in cmd and 'TestStorage' in cmd[cmd.index('-run') + 1])
        backend = next(cmd for cmd, _ in commands if './internal/store' in cmd)
        self.assertIn('-timeout=10m', center)
        self.assertIn('-timeout=30m', backend)

    def _run_conditional_case(self, test_names, skipped_names, **options):
        def execute(command, **kwargs):
            if '-list' in command or '-test.list' in command:
                return subprocess.CompletedProcess(command, 0, ('\n'.join(test_names) + '\n').encode(), b'')
            if '-json' in command:
                pattern = command[command.index('-run') + 1]
                lines = []
                for name in test_names:
                    if name in pattern and name != 'TestADRTraceSmoke':
                        action = 'skip' if name in skipped_names else 'pass'
                        if action == 'skip':
                            lines.append(f'{{"Package":"pkg","Test":"{name}","Action":"output","Output":"prerequisite missing\\n"}}')
                        lines.append(f'{{"Package":"pkg","Test":"{name}","Action":"{action}"}}')
                if 'TestADRTraceSmoke' in pattern:
                    lines.append('{"Package":"pkg","Test":"TestADRTraceSmoke","Action":"pass"}')
                return subprocess.CompletedProcess(command, 0, ('\n'.join(lines) + '\n').encode(), b'')
            return subprocess.CompletedProcess(command, 0, b'', b'')

        args = argparse.Namespace(postgres=False, run='.', smoke_only=False, center_only=True,
                                  batch_size=30, linux=False, race=True, image='debian:bookworm-slim',
                                  upstream=False, storage_scale=False, resume=None)
        vars(args).update(options)
        with tempfile.TemporaryDirectory() as directory:
            root = pathlib.Path(directory)
            (root / 'go.mod').write_text('module github.com/shusfun/weir\n\ngo 1.27.5\n', encoding='utf-8')
            with ScenarioRun(root, root / 'runs', execute, snapshot=lambda: {'commit': 'a', 'worktree_sha256': 'b'}) as run:
                check.execute_checks(run, args, root)
            return run, (run.path / 'report.md').read_text(encoding='utf-8')

    def test_race_allows_expected_postgres_and_storage_scale_skips(self):
        conditional = [
            'TestMeterDeadlockConcurrentOppositeOrder',
            'TestStorageQueryPlans',
            'TestStorageScaleMeasurements',
            'TestWorkerNotificationCrossInstance',
        ]
        run, report_md = self._run_conditional_case(['TestRegular', *conditional], set(conditional))
        self.assertEqual(run.report['status'], 'passed')
        self.assertEqual(run.exit_code, 0)
        self.assertIn('skipped (requires --postgres)', report_md)
        self.assertIn('skipped (requires --storage-scale)', report_md)

    def test_race_with_postgres_still_requires_postgres_tests(self):
        pg_tests = ['TestMeterDeadlockConcurrentOppositeOrder', 'TestWorkerNotificationCrossInstance']
        run, _ = self._run_conditional_case(['TestRegular', *pg_tests], set(pg_tests), postgres=True)
        self.assertNotEqual(run.report['status'], 'passed')
        self.assertNotEqual(run.exit_code, 0)
        missing = [t for s in run.report['steps'] for t in s.get('missing_tests', [])]
        for name in pg_tests:
            self.assertIn(name, missing)

    def test_race_with_storage_scale_still_requires_storage_tests(self):
        scale_tests = ['TestStorageQueryPlans', 'TestStorageScaleMeasurements']
        run, _ = self._run_conditional_case(['TestRegular', *scale_tests], set(scale_tests), storage_scale=True)
        self.assertNotEqual(run.report['status'], 'passed')
        self.assertNotEqual(run.exit_code, 0)
        missing = [t for s in run.report['steps'] for t in s.get('missing_tests', [])]
        for name in scale_tests:
            self.assertIn(name, missing)

    def test_expected_skips_rejects_overlap_zero_pass_and_subtest_suffix(self):
        def exec_json(lines):
            def execute(command, **kwargs):
                return subprocess.CompletedProcess(command, 0, ('\n'.join(lines) + '\n').encode(), b'')
            return execute

        with tempfile.TemporaryDirectory() as directory:
            root = pathlib.Path(directory)
            # 1) required_tests 与 expected_skips 互斥
            with ScenarioRun(root, root / 'r1', exec_json([]), snapshot=lambda: {'commit': 'a'}) as run:
                with self.assertRaises(ValueError):
                    run.run('overlap', ['go', 'test', '-json', './...'],
                            required_tests=['TestA'], expected_skips={'TestA': 'reason'})

            # 2) 全部被跳过且零通过不能判 passed
            lines = ['{"Package":"github.com/shusfun/weir/internal/center","Test":"TestSkipOnly","Action":"skip"}']
            with ScenarioRun(root, root / 'r2', exec_json(lines), snapshot=lambda: {'commit': 'a'}) as run:
                run.run('zero-pass', ['go', 'test', '-json', './...'],
                        expected_skips={'TestSkipOnly': 'env missing'})
            self.assertEqual(run.report['status'], 'incomplete')

            # 3) 子测试后缀不能误命中顶层 expected_skips
            lines = [
                '{"Package":"github.com/shusfun/weir/internal/center","Test":"TestParent/TestSkipOnly","Action":"skip"}',
                '{"Package":"github.com/shusfun/weir/internal/center","Test":"TestPass","Action":"pass"}',
            ]
            with ScenarioRun(root, root / 'r3', exec_json(lines), snapshot=lambda: {'commit': 'a'}) as run:
                run.run('subtest-suffix', ['go', 'test', '-json', './...'],
                        expected_skips={'TestSkipOnly': 'env missing'})
            self.assertEqual(run.report['status'], 'incomplete')
            self.assertNotIn('github.com/shusfun/weir/internal/center/TestParent/TestSkipOnly',
                             run.report['steps'][0].get('expected_skips', {}))

    def test_jobs_validation_rejects_non_positive(self):
        for bad in ('0', '-1'):
            err = io.StringIO()
            with redirect_stderr(err):
                with self.assertRaises(SystemExit) as ctx:
                    check.parse_args(['--jobs', bad])
            self.assertEqual(ctx.exception.code, 2)
            self.assertIn('--jobs must be positive', err.getvalue())

    def test_parallel_budget_helpers_boundary_values(self):
        sqlite_args = argparse.Namespace(postgres=False)
        pg_args = argparse.Namespace(postgres=True)

        self.assertEqual(check.default_jobs(sqlite_args, cpu_count=0), 1)
        self.assertEqual(check.default_jobs(sqlite_args, cpu_count=1), 1)
        self.assertEqual(check.default_jobs(sqlite_args, cpu_count=4), 1)
        self.assertEqual(check.default_jobs(sqlite_args, cpu_count=8), 2)
        self.assertEqual(check.default_jobs(sqlite_args, cpu_count=24), 6)
        self.assertEqual(check.default_jobs(sqlite_args, cpu_count=64), 6)
        self.assertEqual(check.default_jobs(pg_args, cpu_count=24), 4)
        self.assertEqual(check.default_jobs(pg_args, cpu_count=64), 4)

        self.assertIsNone(check.batch_parallel(sqlite_args, 1, cpu_count=24))
        self.assertIsNone(check.batch_parallel(pg_args, 1, cpu_count=24))
        self.assertIsNone(check.batch_parallel(sqlite_args, 0, cpu_count=24))
        self.assertEqual(check.batch_parallel(pg_args, 6, cpu_count=24), 2)
        self.assertEqual(check.batch_parallel(pg_args, 4, cpu_count=24), 4)
        self.assertEqual(check.batch_parallel(pg_args, 3, cpu_count=4), 1)
        self.assertEqual(check.batch_parallel(pg_args, 40, cpu_count=24), 1)
        self.assertEqual(check.batch_parallel(sqlite_args, 6, cpu_count=24), 4)
        self.assertEqual(check.batch_parallel(sqlite_args, 3, cpu_count=4), 2)

        self.assertEqual(check.pg_admin_pool_max_open(1), 12)
        self.assertEqual(check.pg_admin_pool_max_open(2), 12)
        self.assertEqual(check.pg_admin_pool_max_open(4), 12)
        self.assertEqual(check.pg_admin_pool_max_open(6), 8)
        self.assertEqual(check.pg_admin_pool_max_open(8), 6)
        self.assertEqual(check.pg_admin_pool_max_open(12), 4)
        self.assertEqual(check.pg_admin_pool_max_open(24), 4)
        for bad in (0, -1):
            with self.assertRaises(ValueError):
                check.pg_admin_pool_max_open(bad)

    def _batch_names(self, count):
        return [f'TestBatch{i}' for i in range(1, count + 1)]

    def _make_batch_json(self, pattern, fail_tests=()):
        tests = pattern.strip('^()$').split('|')
        lines = []
        for test in tests:
            action = 'fail' if test in fail_tests else 'pass'
            lines.append(f'{{"Package":"pkg","Test":"{test}","Action":"{action}"}}')
        return ('\n'.join(lines) + '\n').encode('utf-8')

    def test_parallel_batches_overlap_preserve_names_and_pass_parallel_flag(self):
        test_names = self._batch_names(4)
        lock = threading.Lock()
        barrier = threading.Barrier(2, timeout=5)
        active = 0
        max_active = 0
        commands = []

        def execute(command, **kwargs):
            nonlocal active, max_active
            with lock:
                commands.append((command, kwargs))
            if '-list' in command:
                return subprocess.CompletedProcess(command, 0, ('\n'.join(test_names) + '\n').encode('utf-8'), b'')
            if '-json' in command and './internal/center' in command:
                pattern = command[command.index('-run') + 1]
                if 'TestADRTraceSmoke' in pattern:
                    return subprocess.CompletedProcess(command, 0, self._make_batch_json(pattern), b'')
                with lock:
                    active += 1
                    max_active = max(max_active, active)
                try:
                    if pattern in ('^(TestBatch1)$', '^(TestBatch2)$'):
                        barrier.wait()
                    return subprocess.CompletedProcess(command, 0, self._make_batch_json(pattern), b'')
                finally:
                    with lock:
                        active -= 1
            if '-json' in command:
                return subprocess.CompletedProcess(command, 0, b'{"Package":"pkg","Test":"TestOK","Action":"pass"}\n', b'')
            return subprocess.CompletedProcess(command, 0, b'', b'')

        args = argparse.Namespace(postgres=False, run='.', smoke_only=False, center_only=False,
                                  batch_size=1, jobs=3, linux=False, race=False, image='debian:bookworm-slim',
                                  upstream=False, storage_scale=False, resume=None)
        with tempfile.TemporaryDirectory() as directory:
            root = pathlib.Path(directory)
            (root / 'go.mod').write_text('module github.com/shusfun/weir\n\ngo 1.27.5\n', encoding='utf-8')
            with ScenarioRun(root, root / 'runs', execute, snapshot=lambda: {'commit': 'a', 'worktree_sha256': 'b'}) as run:
                check.execute_checks(run, args, root)
            self.assertEqual(run.exit_code, 0)
            step_names = [s['name'] for s in run.report['steps']]
            for i in range(1, 5):
                self.assertIn(f'center-0{i}', step_names)
            self.assertGreaterEqual(max_active, 2)
            batch_cmds = [cmd for cmd, _ in commands if '-run' in cmd and 'TestBatch' in cmd[cmd.index('-run') + 1]]
            self.assertEqual(len(batch_cmds), 4)
            expected_parallel = check.batch_parallel(args, 3)
            for cmd in batch_cmds:
                self.assertIn(f'-parallel={expected_parallel}', cmd)

    def test_race_and_linux_and_postgres_parallel_containers_and_admin_pool(self):
        test_names = self._batch_names(4)

        def run_mode(**options):
            commands = []
            lock = threading.Lock()
            def execute(command, **kwargs):
                with lock:
                    commands.append((command, kwargs))
                if '-c' in command:
                    pathlib.Path(command[command.index('-o') + 1]).write_bytes(b'binary')
                    return subprocess.CompletedProcess(command, 0, b'', b'')
                if '-list' in command or '-test.list' in command:
                    return subprocess.CompletedProcess(command, 0, ('\n'.join(test_names) + '\n').encode('utf-8'), b'')
                if '-run' in command or '-test.run' in command:
                    pattern = command[command.index('-run') + 1] if '-run' in command else command[command.index('-test.run') + 1]
                    if './internal/store' in command or './internal/store/' in command:
                        return subprocess.CompletedProcess(command, 0, b'{"Package":"pkg","Test":"TestStore","Action":"pass"}\n', b'')
                    return subprocess.CompletedProcess(command, 0, self._make_batch_json(pattern), b'')
                return subprocess.CompletedProcess(command, 0, b'', b'')

            args = argparse.Namespace(postgres=False, run='.', smoke_only=False, center_only=False,
                                      batch_size=1, jobs=3, linux=False, race=False, image='debian:bookworm-slim',
                                      upstream=False, storage_scale=False, resume=None)
            vars(args).update(options)
            with tempfile.TemporaryDirectory() as directory:
                root = pathlib.Path(directory)
                (root / 'go.mod').write_text('module github.com/shusfun/weir\n\ngo 1.27.5\n', encoding='utf-8')
                with ScenarioRun(root, root / 'runs', execute, snapshot=lambda: {'commit': 'a', 'worktree_sha256': 'b'}) as run:
                    check.execute_checks(run, args, root)
                self.assertEqual(run.exit_code, 0)
            return commands, args

        race_cmds, _ = run_mode(race=True, jobs=3)
        race_names = [cmd[cmd.index('--name') + 1] for cmd, _ in race_cmds if '--name' in cmd]
        self.assertEqual(len(race_names), len(set(race_names)))
        self.assertTrue(all(name.startswith('weir-race-') for name in race_names))
        self.assertGreaterEqual(len(race_names), 6)

        pg_cmds, pg_args = run_mode(postgres=True, jobs=4)
        pg_batch = [
            (cmd, kwargs) for cmd, kwargs in pg_cmds
            if '-run' in cmd and 'TestBatch' in cmd[cmd.index('-run') + 1]
        ]
        self.assertEqual(len(pg_batch), 4)
        for cmd, kwargs in pg_batch:
            self.assertEqual(kwargs['env']['WEIR_TEST_PG_ADMIN_MAX_OPEN'], '12')
            self.assertIn(f'-parallel={check.batch_parallel(pg_args, 4)}', cmd)

        race_pg_cmds, _ = run_mode(race=True, postgres=True, jobs=6)
        race_pg_batch = [cmd for cmd, _ in race_pg_cmds if '-run' in cmd and 'TestBatch' in cmd[cmd.index('-run') + 1]]
        self.assertEqual(len(race_pg_batch), 4)
        for cmd in race_pg_batch:
            self.assertIn('WEIR_TEST_PG_ADMIN_MAX_OPEN=8', cmd)

        linux_pg_cmds, linux_pg_args = run_mode(linux=True, postgres=True, jobs=6)
        linux_names = [cmd[cmd.index('--name') + 1] for cmd, _ in linux_pg_cmds if '--name' in cmd]
        self.assertEqual(len(linux_names), len(set(linux_names)))
        self.assertTrue(all(name.startswith('weir-check-') for name in linux_names))
        linux_batch = [cmd for cmd, _ in linux_pg_cmds if '-test.run' in cmd and 'TestBatch' in cmd[cmd.index('-test.run') + 1]]
        self.assertEqual(len(linux_batch), 4)
        for cmd in linux_batch:
            self.assertIn('WEIR_TEST_PG_ADMIN_MAX_OPEN=8', cmd)
            self.assertIn(f'-test.parallel={check.batch_parallel(linux_pg_args, 6)}', cmd)

    def test_serial_allowlist_runs_after_parallel_and_before_backend(self):
        test_names = ['TestAlpha', 'TestBeta', 'TestStorageScaleMeasurements', 'TestGamma']
        lock = threading.Lock()
        active = set()
        events = []

        def execute(command, **kwargs):
            if '-list' in command:
                return subprocess.CompletedProcess(command, 0, ('\n'.join(test_names) + '\n').encode('utf-8'), b'')
            if '-json' in command:
                pattern = command[command.index('-run') + 1] if '-run' in command else ''
                label = 'backend' if './internal/store' in command else pattern
                is_batch = 'TestAlpha' in label or 'TestBeta' in label or 'TestStorageScaleMeasurements' in label or 'TestGamma' in label
                is_tracked = is_batch or label == 'backend'
                if is_tracked:
                    with lock:
                        events.append(('start', label, frozenset(active)))
                        active.add(label)
                try:
                    if label in ('^(TestAlpha)$', '^(TestBeta)$', '^(TestGamma)$'):
                        time.sleep(0.03)
                    if label == 'backend':
                        return subprocess.CompletedProcess(command, 0, b'{"Package":"pkg","Test":"TestStore","Action":"pass"}\n', b'')
                    return subprocess.CompletedProcess(command, 0, self._make_batch_json(pattern), b'')
                finally:
                    if is_tracked:
                        with lock:
                            active.discard(label)
                            events.append(('end', label, frozenset(active)))
            return subprocess.CompletedProcess(command, 0, b'', b'')

        args = argparse.Namespace(postgres=False, run='.', smoke_only=False, center_only=False,
                                  batch_size=1, jobs=3, linux=False, race=False, image='debian:bookworm-slim',
                                  upstream=False, storage_scale=True, resume=None)
        with tempfile.TemporaryDirectory() as directory:
            root = pathlib.Path(directory)
            (root / 'go.mod').write_text('module github.com/shusfun/weir\n\ngo 1.27.5\n', encoding='utf-8')
            with ScenarioRun(root, root / 'runs', execute, snapshot=lambda: {'commit': 'a', 'worktree_sha256': 'b'}) as run:
                check.execute_checks(run, args, root)
            self.assertEqual(run.exit_code, 0)

        scale_label = '^(TestStorageScaleMeasurements)$'
        scale_start = next(e for e in events if e[0] == 'start' and e[1] == scale_label)
        scale_end = next(e for e in events if e[0] == 'end' and e[1] == scale_label)
        self.assertEqual(scale_start[2], frozenset())
        self.assertEqual(scale_end[2], frozenset())
        for kind, label, running in events:
            if label != scale_label:
                self.assertNotIn(scale_label, running)

        backend_start_idx = next(i for i, e in enumerate(events) if e[0] == 'start' and e[1] == 'backend')
        center_end_indices = [i for i, e in enumerate(events) if e[0] == 'end' and e[1] != 'backend']
        self.assertTrue(center_end_indices)
        self.assertGreater(backend_start_idx, max(center_end_indices))

    def test_parallel_batch_failure_and_resume_only_reruns_failed_batch(self):
        test_names = self._batch_names(4)
        fail_set = {'TestBatch2'}
        ran_batches = []
        lock = threading.Lock()

        def execute(command, **kwargs):
            if '-list' in command:
                return subprocess.CompletedProcess(command, 0, ('\n'.join(test_names) + '\n').encode('utf-8'), b'')
            if '-json' in command and './internal/center' in command:
                pattern = command[command.index('-run') + 1]
                if 'TestADRTraceSmoke' in pattern:
                    return subprocess.CompletedProcess(command, 0, self._make_batch_json(pattern), b'')
                with lock:
                    ran_batches.append(pattern)
                tests = pattern.strip('^()$').split('|')
                exit_code = 1 if any(t in fail_set for t in tests) else 0
                return subprocess.CompletedProcess(command, exit_code, self._make_batch_json(pattern, fail_tests=fail_set), b'')
            if '-json' in command:
                return subprocess.CompletedProcess(command, 0, b'{"Package":"pkg","Test":"TestStore","Action":"pass"}\n', b'')
            return subprocess.CompletedProcess(command, 0, b'', b'')

        snapshot = lambda: {'commit': 'a', 'worktree_sha256': 'b'}
        with tempfile.TemporaryDirectory() as directory:
            root = pathlib.Path(directory)
            (root / 'go.mod').write_text('module github.com/shusfun/weir\n\ngo 1.27.5\n', encoding='utf-8')

            args = argparse.Namespace(postgres=False, run='.', smoke_only=False, center_only=False,
                                      batch_size=1, jobs=3, linux=False, race=False, image='debian:bookworm-slim',
                                      upstream=False, storage_scale=False, resume=None)
            with self.assertRaisesRegex(RuntimeError, 'One or more checks failed'):
                with ScenarioRun(root, root / 'runs', execute, snapshot=snapshot) as first_run:
                    check.execute_checks(first_run, args, root)
            self.assertEqual(first_run.exit_code, 1)
            self.assertEqual(len(ran_batches), 4)
            failed = [s for s in first_run.report['steps'] if s['exit_code'] != 0]
            self.assertEqual([(s['name'], s['exit_code']) for s in failed], [('center-02', 1)])

            ran_batches.clear()
            fail_set.clear()
            resume_args = argparse.Namespace(postgres=False, run='.', smoke_only=False, center_only=False,
                                             batch_size=1, jobs=3, linux=False, race=False, image='debian:bookworm-slim',
                                             upstream=False, storage_scale=False, resume=first_run.path / 'report.json')
            with ScenarioRun(root, root / 'runs', execute, snapshot=snapshot) as retry_run:
                check.execute_checks(retry_run, resume_args, root)
            self.assertEqual(retry_run.exit_code, 0)
            self.assertEqual(ran_batches, ['^(TestBatch2)$'])
            self.assertEqual(
                [s['name'] for s in retry_run.report['steps']],
                ['trace-smoke', 'browser-protocol-smoke', 'center-list', 'center-02', 'build', 'vet'],
            )


if __name__ == '__main__':
    unittest.main()
