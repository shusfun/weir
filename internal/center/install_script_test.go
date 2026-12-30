package center

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestGateInstallPairingFailureHandling(t *testing.T) {
	parallelTest(t)
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("shell script execution requires sh")
	}
	for _, outcome := range []string{"success", "rejected", "local-failure"} {
		t.Run(outcome, func(t *testing.T) {
			root := t.TempDir()
			write := func(name, body string) string {
				path := filepath.Join(root, name)
				if err := os.WriteFile(path, []byte(body), 0700); err != nil {
					t.Fatal(err)
				}
				return path
			}
			log := filepath.Join(root, "calls")
			config := write("agent.json", "old identity")
			write("systemctl", "#!/bin/sh\necho \"$*\" >> \"$CALLS\"\n")
			write("install.sh", "#!/bin/sh\n[ \"$WEIR_GATE_PAIRING\" = 1 ] || exit 9\necho install >> \"$CALLS\"\n")
			pair := write("weir", `#!/bin/sh
echo "$*" >> "$CALLS"
case "$OUTCOME" in
 success) rm -f "$CONFIG.pairing"; exit 0;;
 rejected) echo 'pair rejected: center HTTP 403 code=pair_token_invalid request=abc123'; exit 1;;
 local-failure) touch "$CONFIG.pairing"; echo 'state cleanup failed'; exit 1;;
esac
`)
			start := strings.Index(gateScript, "WEIR_GATE_PAIRING=1 sh")
			if start < 0 {
				t.Fatal("installer does not suppress the old agent during re-pair")
			}
			script := strings.NewReplacer("/opt/weir/current/weir", `"$PAIR"`, "/etc/weir/gate/agent.json", `"$CONFIG"`, "%[1]s", "https://center.example.test").Replace(gateScript[start:])
			path := write("run.sh", "#!/bin/sh\nset -eu\n"+script)
			cmd := exec.Command(sh, path)
			cmd.Env = append(os.Environ(), "PATH="+root+string(os.PathListSeparator)+os.Getenv("PATH"), "work="+root, "token=test-invite", "CALLS="+log, "CONFIG="+config, "PAIR="+pair, "OUTCOME="+outcome)
			out, err := cmd.CombinedOutput()
			calls, readErr := os.ReadFile(log)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if (err == nil) != (outcome == "success") || strings.Contains(string(out), "Gate paired;") != (outcome == "success") {
				t.Fatalf("outcome=%s err=%v output=%s", outcome, err, out)
			}
			lines := strings.Split(strings.TrimSpace(string(calls)), "\n")
			if len(lines) < 3 || lines[0] != "install" || lines[1] != "stop weir-gate.service" || !strings.Contains(lines[2], "gate pair --replace") {
				t.Fatalf("wrong re-pair ordering: %s", calls)
			}
			if strings.Contains(string(calls), "restart weir-gate.service") != (outcome != "local-failure") {
				t.Fatalf("unsafe service restart: %s", calls)
			}
			if outcome == "rejected" && !strings.Contains(string(out), "request=abc123") {
				t.Fatalf("installer lost the pairing cause: %s", out)
			}
		})
	}
}

func TestGateInstallCommandFailureAndCleanup(t *testing.T) {
	parallelTest(t)
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("shell script execution requires sh")
	}

	writeStub := func(dir, name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0700); err != nil {
			t.Fatal(err)
		}
	}

	cases := []struct {
		name          string
		mode          string
		sshWrap       bool
		wantExit      int
		wantScriptRan bool
		wantScriptLog string
	}{
		{name: "http_404_503_aborts_before_sh", mode: "http_fail", wantExit: 22, wantScriptRan: false},
		{name: "empty_body_aborts_before_sh", mode: "empty", wantExit: 1, wantScriptRan: false},
		{name: "downloaded_script_nonzero_preserves_exit", mode: "script_fail", wantExit: 17, wantScriptRan: true},
		{
			name:          "invite_command_executes_and_cleans_up",
			mode:          "ok",
			wantExit:      0,
			wantScriptRan: true,
			wantScriptLog: "m.example|||--token tok-123\n",
		},
		{
			name:          "ssh_trace_command_executes_and_cleans_up",
			mode:          "ok",
			sshWrap:       true,
			wantExit:      0,
			wantScriptRan: true,
			wantScriptLog: "m.example|1|00-trace123-span1234-01|--token tok-123\n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			binDir := filepath.Join(t.TempDir(), "bin")
			tmpDir := filepath.Join(t.TempDir(), "tmp")
			if err := os.MkdirAll(binDir, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(tmpDir, 0700); err != nil {
				t.Fatal(err)
			}
			curlCalls := filepath.Join(t.TempDir(), "curl-calls")
			scriptRan := filepath.Join(t.TempDir(), "script-ran")

			writeStub(binDir, "mktemp", "#!/bin/sh\np=\"$STUB_TMP/gate-install.tmp\"\n: > \"$p\"\nprintf '%s\\n' \"$p\"\n")
			writeStub(binDir, "curl", `#!/bin/sh
hdr=""
out=""
url=""
while [ $# -gt 0 ]; do
 case "$1" in
  -H) hdr="$2"; shift 2;;
  -o) out="$2"; shift 2;;
  -*) shift;;
  *) url="$1"; shift;;
 esac
done
printf '%s|%s\n' "$hdr" "$url" > "$CURL_CALLS"
case "$CURL_MODE" in
 http_fail) exit 22;;
 empty) : > "$out"; exit 0;;
 script_fail)
  cat <<'EOF' > "$out"
#!/bin/sh
echo "ran" > "$SCRIPT_RAN"
exit 17
EOF
  exit 0;;
 ok)
  cat <<'EOF' > "$out"
#!/bin/sh
printf '%s|%s|%s|%s\n' "${WEIR_GITHUB_MIRRORS:-}" "${WEIR_NONINTERACTIVE:-}" "${WEIR_TRACEPARENT:-}" "$*" > "$SCRIPT_RAN"
EOF
  exit 0;;
 *) exit 99;;
esac
`)

			var command string
			if tc.sshWrap {
				command = "export WEIR_TRACEPARENT=" + shellQuote("00-trace123-span1234-01") + "\n" +
					gateInstallCommand("https://center.example.test/install/gate.sh", "tok-123", "WEIR_GITHUB_MIRRORS="+shellQuote("m.example")+" WEIR_NONINTERACTIVE=1 ", "--token "+shellQuote("tok-123"))
			} else {
				command = gateInstallCommand("https://center.example.test/install/gate.sh", "tok-123", "WEIR_GITHUB_MIRRORS="+shellQuote("m.example")+" ", "--token "+shellQuote("tok-123"))
			}

			cmd := exec.Command(sh, "-c", "stub=$(cd \"$STUB_BIN\" && pwd)\nPATH=\"$stub:$PATH\"\nexport PATH\n"+command)
			cmd.Env = append(os.Environ(),
				"STUB_BIN="+filepath.ToSlash(binDir),
				"STUB_TMP="+filepath.ToSlash(tmpDir),
				"CURL_CALLS="+filepath.ToSlash(curlCalls),
				"SCRIPT_RAN="+filepath.ToSlash(scriptRan),
				"CURL_MODE="+tc.mode,
			)
			out, runErr := cmd.CombinedOutput()
			gotExit := 0
			if runErr != nil {
				var exitErr *exec.ExitError
				if !errors.As(runErr, &exitErr) {
					t.Fatalf("unexpected run error: %v", runErr)
				}
				gotExit = exitErr.ExitCode()
			}
			if gotExit != tc.wantExit {
				t.Fatalf("exit code = %d, want %d (output=%s command=%s)", gotExit, tc.wantExit, out, command)
			}

			callBytes, err := os.ReadFile(curlCalls)
			if err != nil {
				t.Fatalf("missing curl call log: %v", err)
			}
			if strings.TrimSpace(string(callBytes)) != "Authorization: Bearer tok-123|https://center.example.test/install/gate.sh" {
				t.Fatalf("curl args mismatch = %q", string(callBytes))
			}

			ranBytes, statErr := os.ReadFile(scriptRan)
			if tc.wantScriptRan && statErr != nil {
				t.Fatalf("expected downloaded script to execute: %v", statErr)
			}
			if !tc.wantScriptRan && !os.IsNotExist(statErr) {
				t.Fatalf("downloaded script must not execute on mode %s, got %q", tc.mode, string(ranBytes))
			}
			if tc.wantScriptLog != "" && string(ranBytes) != tc.wantScriptLog {
				t.Fatalf("script env/args = %q, want %q", string(ranBytes), tc.wantScriptLog)
			}

			leftovers, err := os.ReadDir(tmpDir)
			if err != nil {
				t.Fatal(err)
			}
			if len(leftovers) != 0 {
				t.Fatalf("temporary script files left behind: %d", len(leftovers))
			}
		})
	}
}

func TestGateInstallScriptRejectsMissingAndRemovedFlags(t *testing.T) {
	parallelTest(t)
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("shell script execution requires sh")
	}
	scriptPath := filepath.Join(t.TempDir(), "gate.sh")
	if err := os.WriteFile(scriptPath, []byte(gateScript), 0700); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name    string
		args    []string
		wantErr string
	}{
		{name: "no_args_prints_usage", args: nil, wantErr: "usage"},
		{name: "empty_token_prints_usage", args: []string{"--token", ""}, wantErr: "usage"},
		{name: "removed_gate_id_rejected", args: []string{"--gate-id", "7"}, wantErr: "invalid_argument"},
		{name: "removed_install_token_rejected", args: []string{"--install-token", "x"}, wantErr: "invalid_argument"},
		{name: "removed_public_key_rejected", args: []string{"--public-key", "abc"}, wantErr: "invalid_argument"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{scriptPath}, tc.args...)
			cmd := exec.Command(sh, args...)
			out, runErr := cmd.CombinedOutput()
			var exitErr *exec.ExitError
			if !errors.As(runErr, &exitErr) || exitErr.ExitCode() != 2 {
				t.Fatalf("args=%v err=%v exit=%v output=%s, want exit 2", tc.args, runErr, exitErr, out)
			}
			if !strings.Contains(string(out), tc.wantErr) {
				t.Fatalf("args=%v output=%q, want substring %q", tc.args, out, tc.wantErr)
			}
		})
	}
}
