import argparse
import io
import pathlib
import subprocess
import tempfile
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


if __name__ == '__main__':
    unittest.main()
