package gate

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/shusfun/weir/packages/contracts"
)

type recordedCmd struct {
	name string
	args []string
}

func (c recordedCmd) String() string {
	return c.name + " " + strings.Join(c.args, " ")
}

func setupOptimizeTestEnv(t *testing.T, iface string, mtu string, runner netCmdFunc) (*Helper, string, string) {
	t.Helper()
	h, sysRoot, dropIn := newTestRepairHelper(t)
	root := filepath.Dir(sysRoot)
	routePath := filepath.Join(root, "route")
	sysNetRoot := filepath.Join(root, "sys-class-net")
	routeContent := "Iface\tDestination\tGateway\tFlags\tRefCnt\tUse\tMetric\tMask\tMTU\tWindow\tIRTT\n"
	if iface != "" {
		routeContent += iface + "\t00000000\t010011AC\t0003\t0\t0\t100\t00000000\t0\t0\t0\n"
		if mtu != "" {
			if err := os.MkdirAll(filepath.Join(sysNetRoot, iface), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(sysNetRoot, iface, "mtu"), []byte(mtu+"\n"), 0644); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := os.WriteFile(routePath, []byte(routeContent), 0644); err != nil {
		t.Fatal(err)
	}

	origRunner := netCmdRunner
	origRoute := hostNetRoutePath
	origSysNet := hostSysNetRoot
	origHealth := readHostHealth
	t.Cleanup(func() {
		netCmdRunner = origRunner
		hostNetRoutePath = origRoute
		hostSysNetRoot = origSysNet
		readHostHealth = origHealth
	})

	netCmdRunner = runner
	hostNetRoutePath = routePath
	hostSysNetRoot = sysNetRoot
	readHostHealth = func() *contracts.HealthCheck {
		q := "fq"
		return &contracts.HealthCheck{ActualQdisc: &q}
	}
	return h, sysRoot, dropIn
}

func TestHostOptimizeAllSuccess(t *testing.T) {
	var cmds []recordedCmd
	currentQdisc := "qdisc fq_codel 0: root refcnt 2 limit 10240p\n"
	h, sysRoot, dropIn := setupOptimizeTestEnv(t, "ens17", "1500", func(_ context.Context, name string, args ...string) (string, error) {
		cmds = append(cmds, recordedCmd{name: name, args: append([]string(nil), args...)})
		line := name + " " + strings.Join(args, " ")
		switch line {
		case "tc qdisc show dev ens17":
			return currentQdisc, nil
		case "tc qdisc replace dev ens17 root fq":
			currentQdisc = "qdisc fq 0: root refcnt 2 limit 10000p\n"
			return "", nil
		default:
			return "", errors.New("unexpected command: " + line)
		}
	})

	seedSysctl(t, sysRoot, "net.ipv4.tcp_available_congestion_control", "reno cubic bbr")
	seedSysctl(t, sysRoot, "net.ipv4.tcp_congestion_control", "cubic")
	seedSysctl(t, sysRoot, "net.core.default_qdisc", "fq_codel")
	seedSysctl(t, sysRoot, "net.core.rmem_max", "212992")
	seedSysctl(t, sysRoot, "net.core.wmem_max", "212992")
	seedSysctl(t, sysRoot, "net.ipv4.tcp_rmem", "4096\t131072\t6291456")

	items := []contracts.HostRepairTask{
		{Key: "net.ipv4.tcp_congestion_control", Value: "bbr"},
		{Key: "net.core.default_qdisc", Value: "fq"},
		{Key: "tc.qdisc", Value: "fq"},
		{Key: "net.core.rmem_max", Value: "16777216"},
		{Key: "net.core.wmem_max", Value: "16777216"},
		{Key: "net.ipv4.tcp_rmem", Value: "4096 262144 16777216"},
	}
	res := h.optimizeHost(context.Background(), contracts.HostOptimizeTask{Items: items})
	if !res.OK || len(res.Errors) != 0 || len(res.RolledBack) != 0 {
		t.Fatalf("expected OK=true, got %+v", res)
	}
	if len(res.Applied) != len(items) {
		t.Fatalf("len(Applied) = %d, want %d", len(res.Applied), len(items))
	}
	wantBefore := map[string]string{
		"net.ipv4.tcp_congestion_control": "cubic",
		"net.core.default_qdisc":          "fq_codel",
		"tc.qdisc":                        "fq_codel",
		"net.core.rmem_max":               "212992",
		"net.core.wmem_max":               "212992",
		"net.ipv4.tcp_rmem":               "4096\t131072\t6291456",
	}
	for _, step := range res.Applied {
		if !step.Live {
			t.Fatalf("step %s should be Live=true", step.Key)
		}
		if step.Before != wantBefore[step.Key] {
			t.Fatalf("step %s Before = %q, want %q", step.Key, step.Before, wantBefore[step.Key])
		}
	}
	sawReplace := false
	for _, c := range cmds {
		if strings.Contains(c.String(), "qdisc replace dev ens17 root fq") {
			sawReplace = true
			break
		}
	}
	if !sawReplace {
		t.Fatalf("expected tc qdisc replace dev ens17 root fq, got %v", cmds)
	}
	if res.Health == nil || res.Health.ActualQdisc == nil || *res.Health.ActualQdisc != "fq" {
		t.Fatalf("expected attached health, got %+v", res.Health)
	}
	if _, err := os.Stat(dropIn); err != nil {
		t.Fatalf("expected drop-in persisted: %v", err)
	}
}

func TestHostOptimizeMQReplacesChildrenOnly(t *testing.T) {
	var cmds []recordedCmd
	promoted := false
	replaced := map[string]bool{}
	h, _, _ := setupOptimizeTestEnv(t, "ens17", "1500", func(_ context.Context, name string, args ...string) (string, error) {
		cmds = append(cmds, recordedCmd{name: name, args: append([]string(nil), args...)})
		line := name + " " + strings.Join(args, " ")
		if line == "tc qdisc show dev ens17" {
			if !promoted {
				return strings.Join([]string{
					"qdisc mq 0: root",
					"qdisc fq_codel 0: parent :2 limit 10240p",
					"qdisc fq_codel 0: parent :1 limit 10240p",
				}, "\n"), nil
			}
			kind1, kind2 := "fq_codel", "fq_codel"
			if replaced["1:1"] {
				kind1 = "fq"
			}
			if replaced["1:2"] {
				kind2 = "fq"
			}
			return strings.Join([]string{
				"qdisc mq 1: root",
				"qdisc " + kind2 + " 8002: parent 1:2 limit 10000p",
				"qdisc " + kind1 + " 8001: parent 1:1 limit 10000p",
			}, "\n"), nil
		}
		if line == "tc qdisc replace dev ens17 root handle 1: mq" {
			promoted = true
			return "", nil
		}
		if name == "tc" && len(args) == 7 && args[0] == "qdisc" && args[1] == "replace" && args[4] == "parent" && args[6] == "fq" {
			// 真实 Linux 内核拒绝匿名句柄 0:*。
			if strings.HasPrefix(args[5], "0:") {
				return "", errors.New("Error: Failed to find specified qdisc.")
			}
			replaced[args[5]] = true
			return "", nil
		}
		return "", errors.New("unexpected command: " + line)
	})

	res := h.optimizeHost(context.Background(), contracts.HostOptimizeTask{
		Items: []contracts.HostRepairTask{{Key: "tc.qdisc", Value: "fq"}},
	})
	if !res.OK {
		t.Fatalf("expected OK=true on mq, got %+v", res)
	}
	if res.Applied[0].Before != "mq+fq_codel" || res.Applied[0].After != "fq" {
		t.Fatalf("unexpected step: %+v", res.Applied[0])
	}
	for _, c := range cmds {
		s := c.String()
		if strings.Contains(s, "replace dev ens17 root fq") {
			t.Fatalf("must not downgrade mq root to single-queue fq: %s", s)
		}
	}
	if !promoted || !replaced["1:1"] || !replaced["1:2"] {
		t.Fatalf("expected mq promoted to 1: and children 1:1/1:2 replaced, promoted=%v replaced=%v cmds=%v", promoted, replaced, cmds)
	}
}

func TestHostOptimizeRollbackOnSixthVerifyFailure(t *testing.T) {
	showCalls := 0
	h, sysRoot, dropIn := setupOptimizeTestEnv(t, "ens17", "1500", func(_ context.Context, name string, args ...string) (string, error) {
		line := name + " " + strings.Join(args, " ")
		if line == "tc qdisc show dev ens17" {
			showCalls++
			// 应用前后复读仍返回 fq_codel，触发第 6 项 verify 失败。
			return "qdisc fq_codel 0: root refcnt 2 limit 10240p\n", nil
		}
		if line == "tc qdisc replace dev ens17 root fq" || line == "tc qdisc replace dev ens17 root fq_codel" {
			return "", nil
		}
		return "", errors.New("unexpected command: " + line)
	})

	originals := []struct{ key, val, target string }{
		{"net.ipv4.tcp_congestion_control", "cubic", "bbr"},
		{"net.core.default_qdisc", "fq_codel", "fq"},
		{"net.core.rmem_max", "212992", "16777216"},
		{"net.core.wmem_max", "212992", "16777216"},
		{"net.ipv4.tcp_slow_start_after_idle", "1", "0"},
	}
	seedSysctl(t, sysRoot, "net.ipv4.tcp_available_congestion_control", "reno cubic bbr")
	files := make(map[string]string, len(originals))
	items := make([]contracts.HostRepairTask, 0, len(originals)+1)
	for _, o := range originals {
		files[o.key] = seedSysctl(t, sysRoot, o.key, o.val)
		items = append(items, contracts.HostRepairTask{Key: o.key, Value: o.target})
	}
	items = append(items, contracts.HostRepairTask{Key: "tc.qdisc", Value: "fq"})

	res := h.optimizeHost(context.Background(), contracts.HostOptimizeTask{Items: items})
	if res.OK {
		t.Fatalf("expected OK=false, got %+v", res)
	}
	if showCalls < 2 {
		t.Fatalf("expected tc show called for read and verify, got %d", showCalls)
	}
	wantRolled := make([]string, len(originals))
	for i := range originals {
		wantRolled[len(originals)-1-i] = originals[i].key
	}
	if !slices.Equal(res.RolledBack, wantRolled) {
		t.Fatalf("RolledBack = %v, want %v", res.RolledBack, wantRolled)
	}
	for _, o := range originals {
		raw, err := os.ReadFile(files[o.key])
		if err != nil {
			t.Fatal(err)
		}
		if strings.TrimSpace(string(raw)) != o.val {
			t.Fatalf("sysctl %s = %q after rollback, want %q", o.key, strings.TrimSpace(string(raw)), o.val)
		}
	}
	if _, err := os.Stat(dropIn); !os.IsNotExist(err) {
		t.Fatalf("drop-in must not be written when rolled back")
	}
	if len(res.Errors) == 0 || res.Errors[0].Key != "tc.qdisc" || res.Errors[0].Stage != "verify" {
		t.Fatalf("expected verify error on tc.qdisc, got %+v", res.Errors)
	}
}

func TestHostOptimizeRejectsUnlistedKeyWithoutSideEffects(t *testing.T) {
	called := false
	h, sysRoot, _ := setupOptimizeTestEnv(t, "ens17", "1500", func(_ context.Context, name string, args ...string) (string, error) {
		called = true
		return "", nil
	})
	seedSysctl(t, sysRoot, "net.ipv4.tcp_available_congestion_control", "reno cubic bbr")
	ccFile := seedSysctl(t, sysRoot, "net.ipv4.tcp_congestion_control", "cubic")

	res := h.optimizeHost(context.Background(), contracts.HostOptimizeTask{
		Items: []contracts.HostRepairTask{
			{Key: "net.ipv4.tcp_congestion_control", Value: "bbr"},
			{Key: "kernel.panic", Value: "10"},
		},
	})
	if res.OK {
		t.Fatal("expected rejection for unlisted key kernel.panic")
	}
	if called {
		t.Fatal("runner must not be invoked when any key is outside whitelist")
	}
	raw, _ := os.ReadFile(ccFile)
	if strings.TrimSpace(string(raw)) != "cubic" {
		t.Fatalf("sysctl mutated despite whitelist rejection: %q", string(raw))
	}
}

func TestTCPMSSClampSkipsWhenMTU1500(t *testing.T) {
	called := false
	h, _, _ := setupOptimizeTestEnv(t, "ens17", "1500", func(_ context.Context, name string, args ...string) (string, error) {
		called = true
		return "", nil
	})
	_, err := h.repairHost(context.Background(), "net.tcpmss", "clamp")
	if err == nil {
		t.Fatal("expected structured error when MTU is 1500")
	}
	var notNeeded *tcpmssNotNeededError
	if !errors.As(err, &notNeeded) {
		t.Fatalf("expected tcpmssNotNeededError, got %T: %v", err, err)
	}
	if called {
		t.Fatal("iptables must not be called when MTU >= 1500")
	}
}

func TestTCPMSSClampIdempotentAndOff(t *testing.T) {
	rules := map[string]bool{}
	var cmds []recordedCmd
	h, _, _ := setupOptimizeTestEnv(t, "ens17", "1450", func(_ context.Context, name string, args ...string) (string, error) {
		cmds = append(cmds, recordedCmd{name: name, args: append([]string(nil), args...)})
		if name != "iptables" || len(args) < 4 || args[0] != "-t" || args[1] != "mangle" {
			return "", errors.New("unexpected command")
		}
		op, chain := args[2], args[3]
		switch op {
		case "-C":
			if rules[chain] {
				return "", nil
			}
			return "", errors.New("rule missing")
		case "-A":
			rules[chain] = true
			return "", nil
		case "-D":
			if !rules[chain] {
				return "", errors.New("rule missing")
			}
			delete(rules, chain)
			return "", nil
		default:
			return "", errors.New("unexpected op: " + op)
		}
	})

	prev, err := h.repairHost(context.Background(), "net.tcpmss", "clamp")
	if err != nil || prev != "off" {
		t.Fatalf("first clamp = (%q, %v), want (off, nil)", prev, err)
	}
	if !rules["FORWARD"] || !rules["OUTPUT"] {
		t.Fatalf("expected FORWARD and OUTPUT clamped, got %v", rules)
	}
	cmds = nil
	prev, err = h.repairHost(context.Background(), "net.tcpmss", "clamp")
	if err != nil || prev != "clamp" {
		t.Fatalf("second clamp = (%q, %v), want (clamp, nil)", prev, err)
	}
	for _, c := range cmds {
		if slices.Contains(c.args, "-A") {
			t.Fatalf("idempotent clamp must not append existing rule: %s", c.String())
		}
	}
	prev, err = h.repairHost(context.Background(), "net.tcpmss", "off")
	if err != nil || prev != "clamp" {
		t.Fatalf("off = (%q, %v), want (clamp, nil)", prev, err)
	}
	if len(rules) != 0 {
		t.Fatalf("expected all weir-tcpmss rules removed, got %v", rules)
	}
}
