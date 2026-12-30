"""Run bounded commands and retain correlated, independently reviewable results."""
import argparse
import datetime
import hashlib
import json
import pathlib
import re
import subprocess
import threading
import time
import uuid


def is_go_test_json_command(command):
    if command[:2] == ["go", "test"] and "-json" in command and "-list" not in command:
        return True
    for idx in range(len(command) - 1):
        if command[idx] == "go" and command[idx + 1] == "test":
            rest = command[idx + 2:]
            if "-json" in rest and "-list" not in rest and "-test.list" not in rest:
                return True
    return False


def match_expected_skip(test_name, expected_skips, exact_test_name=None):
    if not expected_skips:
        return None
    if exact_test_name is not None:
        return expected_skips.get(exact_test_name)
    for name, reason in expected_skips.items():
        if test_name == name:
            return reason
    return None


def go_test_result_entries(output):
    states = {}
    for line in output.splitlines():
        native = re.match(r"\s*(?:=== (RUN)\s+|--- (PASS|FAIL|SKIP): )([^\s]+)", line)
        if native:
            states[("", native[3])] = (native[1] or native[2]).lower()
            continue
        try:
            event = json.loads(line)
        except (ValueError, TypeError):
            continue
        if not isinstance(event, dict) or not event.get("Test"):
            continue
        action = event.get("Action")
        if action in ("run", "pass", "fail", "skip"):
            states[(event.get("Package", ""), event["Test"])] = action
    return states


def go_test_results(output):
    states = go_test_result_entries(output)
    return {status: [f"{package}/{test}" for (package, test), action in states.items() if action == value]
            for status, value in (("passed", "pass"), ("failed", "fail"), ("skipped", "skip"), ("unfinished", "run"))}


def matched_subtest(name, selection, passed):
    """A parent PASS alone never proves a selected descendant ran."""
    patterns = selection.split('/')
    for test in passed:
        # Native results start with '/', JSON results start with a package.
        parts = test[test.rfind('/' + name) + 1:].split('/')
        if len(parts) > len(patterns) and parts[0] == name and all(
                re.search(pattern, part) for pattern, part in zip(patterns, parts[1:])):
            return True
    return False


def skipped_test_details(output, skipped):
    """Keep test output near a skip so its missing prerequisite is actionable."""
    messages = {}
    native = []
    for line in output.splitlines():
        try:
            event = json.loads(line)
        except (ValueError, TypeError):
            native.append(line)
            match = re.search(r'--- SKIP: (\S+)', line)
            if match:
                messages['/' + match[1]] = '\n'.join(native[-8:])[-2000:]
            continue
        if isinstance(event, dict) and event.get("Test") and event.get("Action") == "output":
            key = event.get("Package", "") + "/" + event["Test"]
            messages[key] = (messages.get(key, "") + event.get("Output", ""))[-2000:]
    return {name: messages.get(name, "See the step log for the missing prerequisite") for name in skipped}


class ScenarioRun:
    def __init__(self, root, output, execute=subprocess.run, snapshot=None, end_marker="WEIR_SCENARIO_END"):
        self.root = pathlib.Path(root)
        self.execute = execute
        self.snapshot_provider = snapshot
        self.end_marker = end_marker
        self.id = datetime.datetime.now(datetime.timezone.utc).strftime("%Y%m%dT%H%M%SZ-") + uuid.uuid4().hex[:12]
        self.path = pathlib.Path(output) / self.id
        self.path.mkdir(parents=True, exist_ok=False)
        self.steps = []
        self.error = None
        self.requirements = []
        self.artifacts = []
        self.report = None
        self._lock = threading.Lock()
        self._step_seq = 0
        self._step_order = {}
        self.before = self.snapshot()

    @property
    def exit_code(self):
        if self.report is None:
            raise RuntimeError("Scenario has not finished")
        return {"passed": 0, "failed": 1, "incomplete": 2}[self.report["status"]]

    def require(self, name, satisfied, recovery, kind="environment"):
        if type(satisfied) is not bool or not name or not recovery:
            raise ValueError("A requirement needs a name, boolean result and recovery instructions")
        entry = {"name": name, "satisfied": satisfied, "recovery": recovery, "kind": kind}
        with self._lock:
            self.requirements.append(entry)

    def resume_from(self, path):
        previous = json.loads(pathlib.Path(path).read_text(encoding="utf-8"))
        if previous.get("before") != self.before or previous.get("after") != self.before:
            raise ValueError("Cannot resume results from a different source fingerprint")
        # Only select work to rerun. A previous success is never copied into this run.
        return [s["name"] for s in previous["steps"] if s["exit_code"] or s.get("missing_tests") or
                any(s.get("tests", {}).get(k) for k in ("failed", "unfinished")) or
                any(t not in s.get("expected_skips", {}) for t in s.get("tests", {}).get("skipped", []))]

    def artifact(self, name, path, version_step=None):
        path = pathlib.Path(path)
        with path.open("rb") as stream:
            digest = hashlib.file_digest(stream, "sha256").hexdigest()
        entry = {"name": name, "sha256": digest, "bytes": path.stat().st_size,
                 "version_step": version_step}
        with self._lock:
            self.artifacts.append(entry)

    def snapshot(self):
        if self.snapshot_provider is not None:
            return self.snapshot_provider()
        head = self.execute(["git", "rev-parse", "HEAD"], cwd=self.root, capture_output=True, check=True).stdout
        diff = self.execute(["git", "diff", "--binary", "HEAD"], cwd=self.root, capture_output=True, check=True).stdout
        files = self.execute(["git", "ls-files", "--others", "--exclude-standard", "-z"], cwd=self.root, capture_output=True, check=True).stdout
        digest = hashlib.sha256(diff)
        for raw in sorted(files.split(b"\0")):
            if raw:
                digest.update(raw)
                digest.update((self.root / raw.decode("utf-8")).read_bytes())
        return {"commit": head.decode().strip(), "worktree_sha256": digest.hexdigest()}

    def run(self, name, command, *, required_tests=(), expected_skips=None, recovery=None, **kwargs):
        if isinstance(required_tests, str) or any(not isinstance(test, str) or not test for test in required_tests):
            raise ValueError("required_tests must contain explicit test names")
        expected_skips = dict(expected_skips or {})
        overlap = sorted(set(required_tests) & set(expected_skips))
        if overlap:
            raise ValueError(f"required_tests and expected_skips must be disjoint: {', '.join(overlap)}")
        started = time.monotonic()
        kwargs.pop("capture_output", None)
        check = kwargs.pop("check", False)
        with self._lock:
            self._step_seq += 1
            seq = self._step_seq
        filename = f"{seq:02d}-{re.sub(r'[^a-zA-Z0-9_.-]', '_', name)}.log"
        interruption = None
        try:
            result = self.execute(command, cwd=kwargs.pop("cwd", self.root), capture_output=True, **kwargs)
        except (subprocess.TimeoutExpired, OSError, KeyboardInterrupt) as error:
            interruption = error
            result = subprocess.CompletedProcess(command, 124 if isinstance(error, subprocess.TimeoutExpired) else 130 if isinstance(error, KeyboardInterrupt) else 127,
                                                 getattr(error, "stdout", None) or "", getattr(error, "stderr", None) or str(error))
        stdout = result.stdout or ""
        stderr = result.stderr or ""
        if isinstance(stdout, bytes):
            stdout = stdout.decode("utf-8", errors="replace")
        if isinstance(stderr, bytes):
            stderr = stderr.decode("utf-8", errors="replace")
        output = stdout + stderr
        (self.path / filename).write_text(output, encoding="utf-8")
        step = {"name": name, "exit_code": result.returncode, "duration_seconds": round(time.monotonic() - started, 3), "run_id": self.id, "log": filename,
                "trace_ids": sorted(set(re.findall(r'(?:trace|trace_id|traceId)[=\": ]+([a-f0-9]{32})', output)))}
        if result.returncode:
            step["recovery"] = recovery or "Inspect this step's retained log, resolve the reported error and rerun the same scenario"
        new_requirements = []
        if required_tests or expected_skips or is_go_test_json_command(command) or ("/t/e2e.test" in command and "-test.list" not in command):
            entries = go_test_result_entries(output)
            step["tests"] = {status: [f"{package}/{test}" for (package, test), action in entries.items() if action == value]
                             for status, value in (("passed", "pass"), ("failed", "fail"), ("skipped", "skip"), ("unfinished", "run"))}
            exact_names = {f"{package}/{test}": test for (package, test) in entries}
            observed = step["tests"]
            skip_details = skipped_test_details(output, observed["skipped"])
            matched_expected_skips = {}
            unexpected_skips = []
            for test in observed["skipped"]:
                reason = match_expected_skip(test, expected_skips, exact_test_name=exact_names.get(test))
                if reason is not None:
                    matched_expected_skips[test] = reason
                    skip_details[test] = f"skipped ({reason})"
                else:
                    unexpected_skips.append(test)
            step["skip_reasons"] = skip_details
            if matched_expected_skips:
                step["expected_skips"] = matched_expected_skips
            step["required_tests"] = list(required_tests)
            step["missing_tests"] = [test for test in required_tests
                if not any(test_name == test or test_name.endswith("/" + test) for test_name in observed["passed"])]
            if step["missing_tests"]:
                new_requirements.append({
                    "name": name + " mandatory tests",
                    "satisfied": False,
                    "recovery": recovery or "Rerun this step with the declared tests after resolving missing or skipped cases",
                    "kind": "test",
                })
            for test in unexpected_skips:
                new_requirements.append({
                    "name": name + ": " + test,
                    "satisfied": False,
                    "recovery": recovery or "Resolve the prerequisite in skip_reasons and rerun this step; a skipped test is not a pass",
                    "kind": "test",
                })
            if observed["unfinished"] or not any(observed.values()):
                new_requirements.append({
                    "name": name + " completed test execution",
                    "satisfied": False,
                    "recovery": recovery or "Check the test selector and timeout, then rerun until the selected tests finish",
                    "kind": "test",
                })
        with self._lock:
            self.steps.append(step)
            self._step_order[id(step)] = seq
            self.requirements.extend(new_requirements)
            print(f"[{self.id}] {name}: exit={result.returncode}, {step['duration_seconds']}s", flush=True)
        if interruption is not None:
            raise interruption
        if check and result.returncode:
            raise subprocess.CalledProcessError(result.returncode, command)
        return result

    def __enter__(self):
        return self

    def __exit__(self, kind, error, traceback):
        self.error = str(error) if error else None
        try:
            after = self.snapshot()
        except Exception as snapshot_error:
            after = None
            self.error = str(snapshot_error)
        with self._lock:
            self.steps.sort(key=lambda step: (self._step_order.get(id(step)) is None, self._step_order.get(id(step), 0)))
            steps = list(self.steps)
            requirements = list(self.requirements)
            artifacts = list(self.artifacts)
        command_failed = any(step["exit_code"] != 0 for step in steps)
        source_changed = after != self.before
        test_incomplete = any(
            any(t not in s.get("expected_skips", {}) for t in s["tests"]["skipped"])
            or s["tests"]["unfinished"]
            or not s["tests"]["passed"]
            for s in steps if "tests" in s
        )
        test_failed = any(s["tests"]["failed"] for s in steps if "tests" in s)
        requirements_missing = any(not r["satisfied"] for r in requirements)
        interrupted = error is not None
        failed = interrupted or command_failed or test_failed or source_changed
        incomplete = test_incomplete or requirements_missing or not steps
        status = "failed" if failed else "incomplete" if incomplete else "passed"
        recovery = list(dict.fromkeys([s["recovery"] for s in steps if s.get("recovery")] +
                                     [r["recovery"] for r in requirements if not r["satisfied"]]))
        report = {"run_id": self.id, "status": status, "before": self.before, "after": after, "steps": steps, "requirements": requirements, "error": self.error,
                  "artifacts": artifacts, "recovery": recovery}
        self.report = report
        (self.path / "report.json").write_text(json.dumps(report, ensure_ascii=False, indent=2), encoding="utf-8")
        lines = [f"# {self.id}", "", f"Status: {report['status']}", f"Commit: {self.before.get('commit', 'not recorded')}", "", "| Step | Exit | Seconds | Evidence |", "|---|---:|---:|---|"]
        lines += [f"| {s['name']} | {s['exit_code']} | {s['duration_seconds']} | [{s['log']}]({s['log']}) |" for s in steps]
        if self.error:
            lines += ["", self.error]
        for step in steps:
            if step.get("recovery"):
                lines += ["", f"Failed {step['name']}. Recovery: {step['recovery']}"]
        for requirement in requirements:
            if not requirement["satisfied"]:
                lines += ["", f"Missing {requirement['kind']}: {requirement['name']}. Recovery: {requirement['recovery']}"]
        for step in steps:
            for test, reason in step.get("skip_reasons", {}).items():
                lines += ["", f"Skipped {test} ({step['name']}):", "", "```text", reason.rstrip(), "```"]
        if after != self.before:
            lines += ["", "The code changed during this run; results do not describe one code state."]
        (self.path / "report.md").write_text("\n".join(lines) + "\n", encoding="utf-8")
        print(f"{self.end_marker} run_id={self.id} status={report['status']} report={self.path / 'report.json'}", flush=True)
        return False


def main(argv=None, factory=ScenarioRun):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--name", required=True)
    parser.add_argument("--timeout", type=int, default=1800)
    parser.add_argument("command", nargs=argparse.REMAINDER)
    args = parser.parse_args(argv)
    command = args.command[1:] if args.command[:1] == ["--"] else args.command
    if not command or args.timeout <= 0 or not re.fullmatch(r"[a-zA-Z0-9_-]+", args.name):
        parser.error("A safe step name, command and positive timeout are required")
    root = pathlib.Path(__file__).resolve().parent.parent
    with factory(root, root / "dist" / "checks") as run:
        run.run(args.name, command, timeout=args.timeout)
    return run.exit_code


if __name__ == "__main__":
    raise SystemExit(main())
