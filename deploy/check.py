"""Run backend regression checks with a source fingerprint and retained logs."""
import argparse
import concurrent.futures
import os
import pathlib
import re

from scenario_run import ScenarioRun

RACE_PACKAGES = ["./internal/store/", "./internal/taskqueue/", "./internal/gate/"]
RACE_GOMOD_VOLUME = "weir-race-gomod"
RACE_GOCACHE_VOLUME = "weir-race-gocache"
SERIAL_STEPS = frozenset({
    "trace-smoke", "browser-protocol-smoke", "center-list",
    "center-build", "backend", "build", "vet", "node-version",
})
SERIAL_TESTS = frozenset({
    "TestStorageQueryPlans", "TestStorageScaleMeasurements",
})

# Tests whose prerequisites are only enabled by explicit check.py flags.
# When the flag is off, skipping them is expected; when the flag is on, they stay mandatory.
CONDITIONAL_TESTS = {
    "TestMeterDeadlockConcurrentOppositeOrder": ("postgres", "requires --postgres"),
    "TestPGTemplateIntegration": ("postgres", "requires --postgres"),
    "TestWorkerNotificationCrossInstance": ("postgres", "requires --postgres"),
    "TestStorageQueryPlans": ("storage_scale", "requires --storage-scale"),
    "TestStorageScaleMeasurements": ("storage_scale", "requires --storage-scale"),
}


def partition_required_tests(selected, args):
    required = []
    expected_skips = {}
    for name in selected:
        condition = CONDITIONAL_TESTS.get(name)
        if condition is not None:
            attr, reason = condition
            if not getattr(args, attr, False):
                expected_skips[name] = reason
                continue
        required.append(name)
    return required, expected_skips


def go_mod_version(root):
    path = pathlib.Path(root) / "go.mod"
    for line in path.read_text(encoding="utf-8").splitlines():
        match = re.fullmatch(r"go\s+(\d+\.\d+(?:\.\d+)?)", line.strip())
        if match:
            return match.group(1)
    raise ValueError(f"Missing go version directive in {path}")


def default_jobs(args, cpu_count=None):
    cpus = max(1, cpu_count if cpu_count is not None else (os.cpu_count() or 1))
    cap = 4 if getattr(args, "postgres", False) else 6
    return min(cap, max(1, cpus // 4))


def batch_parallel(args, jobs, cpu_count=None):
    if jobs <= 1:
        return None
    cpus = max(1, cpu_count if cpu_count is not None else (os.cpu_count() or 1))
    if getattr(args, "postgres", False):
        budget = min(36, max(1, (cpus * 2) // 3))
        return max(1, budget // jobs)
    return max(2, cpus // jobs)


def pg_admin_pool_max_open(jobs):
    if jobs < 1:
        raise ValueError("jobs must be positive")
    return max(4, min(12, 48 // jobs))


def step_container_name(prefix, run_id, step_name=None):
    if not step_name:
        return f"{prefix}-{run_id}"
    return f"{prefix}-{run_id}-{re.sub(r'[^a-zA-Z0-9_.-]', '_', step_name)}"


def build_parser():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--postgres", action="store_true")
    parser.add_argument("--run", default=".")
    parser.add_argument("--smoke-only", action="store_true")
    parser.add_argument("--center-only", action="store_true", help="Rerun center batches without repeating other packages")
    parser.add_argument("--linux", action="store_true", help="Cross-compile and run center tests in an isolated Linux container")
    parser.add_argument("--race", action="store_true", help="Run Go race detector tests in a golang:<go.mod>-bookworm container")
    parser.add_argument("--image", default="debian:bookworm-slim", help="Linux test runtime image")
    parser.add_argument("--upstream", action="store_true", help="Include the subscription reference tests (uses the node on PATH)")
    parser.add_argument("--storage-scale", action="store_true", help="Include bounded storage measurements and query plans")
    parser.add_argument("--resume", type=pathlib.Path, help="Rerun unfinished steps from an unchanged source state")
    parser.add_argument("--batch-size", type=int, default=30)
    parser.add_argument("--jobs", type=int, default=None, help="Number of center test batches to run in parallel (default: auto from CPU count)")
    return parser


def parse_args(argv=None):
    parser = build_parser()
    args = parser.parse_args(argv)
    if args.batch_size < 1:
        parser.error("--batch-size must be positive")
    if args.jobs is not None and args.jobs < 1:
        parser.error("--jobs must be positive")
    if args.linux and args.race:
        parser.error("--linux and --race cannot be used together")
    if args.linux and args.upstream:
        parser.error("Run --upstream on the host with Node on PATH; --linux runs center tests only")
    if args.race and args.upstream:
        parser.error("Run --upstream on the host with Node on PATH; --race runs Go tests in a container")
    return args


def race_container(run, args, root, step_name=None, pg_admin_max_open=None):
    image = f"golang:{go_mod_version(root)}-bookworm"
    command = [
        "docker", "run", "--rm",
        "--name", step_container_name("weir-race", run.id, step_name),
        "--label", "weir.scenario=" + run.id,
        "-v", f"{root}:/workspace:ro",
        "-v", f"{RACE_GOMOD_VOLUME}:/go/pkg/mod",
        "-v", f"{RACE_GOCACHE_VOLUME}:/root/.cache/go-build",
        "-w", "/workspace",
        "-e", "CGO_ENABLED=1",
        "-e", "GOMODCACHE=/go/pkg/mod",
        "-e", "GOCACHE=/root/.cache/go-build",
    ]
    if args.postgres:
        command += [
            "--add-host", "host.docker.internal:host-gateway",
            "-e", "WEIR_CENTER_STORE=postgres",
            "-e", "WEIR_INTEGRATION=1",
            "-e", "WEIR_TEST_HOST=host.docker.internal",
        ]
        if pg_admin_max_open is not None:
            command += ["-e", f"WEIR_TEST_PG_ADMIN_MAX_OPEN={pg_admin_max_open}"]
    if args.storage_scale:
        command += ["-e", "WEIR_STORAGE_SCALE=1"]
    command += [image]
    return command


def main():
    args = parse_args()
    root = pathlib.Path(__file__).resolve().parent.parent
    with ScenarioRun(root, root / "dist" / "checks") as run:
        execute_checks(run, args, root)
    return run.exit_code


def execute_checks(run, args, root):
    flags = "-X github.com/shusfun/weir/internal/buildinfo.Revision=" + run.before["commit"] + "-" + run.before["worktree_sha256"][:12]
    raw_jobs = getattr(args, "jobs", None)
    jobs = raw_jobs if raw_jobs is not None else default_jobs(args)
    if jobs < 1:
        raise ValueError("--jobs must be positive")
    parallel = batch_parallel(args, jobs)
    pg_admin_max_open = pg_admin_pool_max_open(jobs) if (jobs > 1 and args.postgres) else None
    env = dict(os.environ)
    if args.postgres:
        env["WEIR_CENTER_STORE"] = "postgres"
        env["WEIR_INTEGRATION"] = "1"
        if pg_admin_max_open is not None:
            env["WEIR_TEST_PG_ADMIN_MAX_OPEN"] = str(pg_admin_max_open)
    if args.storage_scale:
        env["WEIR_STORAGE_SCALE"] = "1"
    if args.upstream:
        run.run("node-version", ["node", "--version"], env=env, check=True)
        env["WEIR_UPSTREAM_TESTS"] = "1"
    pending = set(run.resume_from(args.resume)) if args.resume else None
    center = CenterTests(run, args, root, env, flags, parallel=parallel, pg_admin_max_open=pg_admin_max_open)
    center.test("trace-smoke", "^TestADRTraceSmoke$", ["TestADRTraceSmoke"], check=True)
    if not args.postgres and not args.linux and not args.race:
        run.run("browser-protocol-smoke", ["go", "test", "./internal/browsertest", "-run", "^TestNetworkProtocolsAndSessionRevocation$", "-count=1", "-json", "-ldflags", flags], env=env, check=True)
    if args.smoke_only:
        return
    listed = center.list(args.run)
    names = [line for line in listed.stdout.decode("utf-8").splitlines() if re.fullmatch(r"Test\w+", line)]
    if not names:
        raise RuntimeError("No center tests matched --run")
    prefix = "race-postgres" if args.race and args.postgres else "race" if args.race else "postgres" if args.postgres else "center"
    parallel_batches = []
    serial_batches = []
    for start in range(0, len(names), args.batch_size):
        selected = names[start:start + args.batch_size]
        pattern = "^(" + "|".join(selected) + ")$"
        name = f"{prefix}-{start // args.batch_size + 1:02d}"
        if pending is not None and name not in pending:
            continue
        required, _ = partition_required_tests(selected, args)
        if any(test in SERIAL_TESTS for test in required):
            serial_batches.append((name, pattern, selected))
        else:
            parallel_batches.append((name, pattern, selected))
    first_error = None
    if jobs <= 1 or len(parallel_batches) <= 1:
        for name, pattern, selected in parallel_batches:
            center.test(name, pattern, selected)
            if pending is not None:
                pending.discard(name)
    else:
        with concurrent.futures.ThreadPoolExecutor(max_workers=min(jobs, len(parallel_batches))) as executor:
            futures = {
                executor.submit(center.test, name, pattern, selected): name
                for name, pattern, selected in parallel_batches
            }
            for future in concurrent.futures.as_completed(futures):
                name = futures[future]
                try:
                    future.result()
                except Exception as exc:
                    if first_error is None:
                        first_error = exc
                else:
                    if pending is not None:
                        pending.discard(name)
    if first_error is not None:
        raise first_error
    for name, pattern, selected in serial_batches:
        center.test(name, pattern, selected)
        if pending is not None:
            pending.discard(name)
    if not args.center_only and not args.linux:
        if args.race:
            backend_cmd = [*race_container(run, args, root, step_name="backend", pg_admin_max_open=pg_admin_max_open),
                           "go", "test", "-race", *RACE_PACKAGES, "-run", args.run, "-count=1", "-timeout=60m", "-json", "-ldflags", flags]
        else:
            packages = (["./internal/store"] if args.postgres else
                        ["./internal/gate", "./internal/browsertest/...", "./internal/nodeprobe", "./internal/hoststats", "./internal/sub", "./internal/subgroup", "./internal/subscription", "./internal/subout", "./internal/kernelconf", "./internal/kernelconf/model", "./internal/kernels", "./internal/store", "./packages/contracts"])
            backend_cmd = ["go", "test", *packages, "-run", args.run, "-count=1", "-timeout=30m", "-json", "-ldflags", flags]
        if pending is None or "backend" in pending:
            # Center and store integration tests share an isolated Redis fixture;
            # finish the center batches before opening store test databases.
            run.run("backend", backend_cmd, env=env)
            if pending is not None:
                pending.discard("backend")
    if not args.postgres and not args.linux and not args.race:
        run.run("build", ["go", "build", "./..."], env=env)
        run.run("vet", ["go", "vet", "./..."], env=env)
    if pending is not None:
        pending.difference_update(SERIAL_STEPS - {"backend"})
        if pending:
            raise ValueError("Resume options do not select previous unfinished steps: " + ", ".join(sorted(pending)))
    if any(step["exit_code"] for step in run.steps):
        raise RuntimeError("One or more checks failed; see individual logs")


class CenterTests:
    def __init__(self, run, args, root, env, flags, parallel=None, pg_admin_max_open=None):
        self.run, self.args, self.root, self.env, self.flags = run, args, root, env, flags
        self.parallel = parallel
        self.pg_admin_max_open = pg_admin_max_open
        self.binary = None
        self.container = None
        self.race = None
        if args.race:
            self.race = race_container(run, args, root, pg_admin_max_open=pg_admin_max_open)
        elif args.linux:
            self.binary = run.path / "center.test"
            compiled = dict(env, GOOS="linux", GOARCH="amd64", CGO_ENABLED="0")
            run.run("center-build", ["go", "test", "-c", "-o", str(self.binary), "-ldflags", flags, "./internal/center"], env=compiled, check=True)
            run.artifact("center.test", self.binary, "center-build")
            self.container = self._linux_container()

    def _race_command(self, step_name):
        return race_container(self.run, self.args, self.root, step_name=step_name, pg_admin_max_open=self.pg_admin_max_open)

    def _linux_container(self, step_name=None):
        command = ["docker", "run", "--rm", "--name", step_container_name("weir-check", self.run.id, step_name),
                   "--label", "weir.scenario=" + self.run.id,
                   "-v", f"{self.binary}:/t/center.test:ro", "-v", f"{self.root}:/workspace:ro",
                   "-w", "/workspace/internal/center"]
        if self.args.postgres:
            command += ["--add-host", "host.docker.internal:host-gateway",
                        "-e", "WEIR_CENTER_STORE=postgres", "-e", "WEIR_TEST_HOST=host.docker.internal"]
            if self.pg_admin_max_open is not None:
                command += ["-e", f"WEIR_TEST_PG_ADMIN_MAX_OPEN={self.pg_admin_max_open}"]
        if self.args.storage_scale:
            command += ["-e", "WEIR_STORAGE_SCALE=1"]
        command += [self.args.image, "/t/center.test"]
        return command

    def list(self, selection):
        if self.race:
            command = [*self._race_command("center-list"), "go", "test", "-race", "./internal/center/", "-list", selection]
        elif self.container:
            command = [*self._linux_container("center-list"), "-test.list", selection]
        else:
            command = ["go", "test", "./internal/center", "-list", selection]
        return self.run.run("center-list", command, env=self.env, check=True)

    def test(self, name, pattern, selected, **kwargs):
        timeout = "60m" if self.args.race else ("30m" if self.args.storage_scale else "10m")
        required, expected_skips = partition_required_tests(selected, self.args)
        if self.race:
            command = [*self._race_command(name), "go", "test", "-race", "./internal/center/", "-run", pattern, "-count=1", "-timeout=" + timeout]
            if self.parallel is not None:
                command.append(f"-parallel={self.parallel}")
            command += ["-json", "-ldflags", self.flags]
        elif self.container:
            command = ["go", "tool", "test2json", "-p", "github.com/shusfun/weir/internal/center",
                       *self._linux_container(name), "-test.v=test2json", "-test.run", pattern, "-test.timeout", timeout]
            if self.parallel is not None:
                command.append(f"-test.parallel={self.parallel}")
        else:
            command = ["go", "test", "./internal/center", "-run", pattern, "-count=1", "-timeout=" + timeout]
            if self.parallel is not None:
                command.append(f"-parallel={self.parallel}")
            command += ["-json", "-ldflags", self.flags]
        return self.run.run(name, command, required_tests=required, expected_skips=expected_skips, env=self.env,
                            recovery="Resolve the reported skip or failure, then rerun deploy/check.py with the same platform, store, selection and batch size", **kwargs)


if __name__ == "__main__":
    raise SystemExit(main())
