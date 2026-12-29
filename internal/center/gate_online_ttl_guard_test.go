package center

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"
)

// gateOnlineTTLExceptions 仅收录非「Gate 在线心跳窗口」语义的 90*time.Second 字面量，
// 以及本单不触碰的波次管家负责文件。例外表只准缩小。
var gateOnlineTTLExceptions = map[string]struct {
	count  int
	reason string
}{
	// 非 Gate 在线判定语义：
	"browser_tests.go":     {count: 2, reason: "浏览器测试观测 freshObservation 与 Transient TTL"},
	"worker_resources.go":  {count: 2, reason: "worker 资源观测 Transient TTL 与 freshObservation"},
	"cloudflare.go":        {count: 1, reason: "DNS-01 TXT 传播等待超时"},
	"gate_traffic.go":      {count: 1, reason: "网卡流量观测 usage.ObservedAt 新鲜度窗口"},
	"gate_heartbeat.go":    {count: 1, reason: "HostSample.ObservedAt 采样时间戳有效期窗口"},
	"laya_gate_hosting.go": {count: 2, reason: "Laya 组件观测 observed.ObservedAt 新鲜度窗口"},
	"node_probe.go":        {count: 1, reason: "probeGrant 内部探测令牌内存有效期"},
	"public_pages.go":      {count: 1, reason: "公共状态页流量观测 usage.ObservedAt 新鲜度窗口"},

	// 波次管家负责，本单不碰：
	"samples.go": {count: 2, reason: "波次管家负责（样本 ObservedAt 新鲜度窗口）"},
}

// TestNoHardcodedGateOnlineTTLInCenter 防止 internal/center 非测试代码在 gate_online.go 和
// 显式例外表之外重新出现 90 * time.Second 字面量。
func TestNoHardcodedGateOnlineTTLInCenter(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no go files found in internal/center")
	}

	fset := token.NewFileSet()
	seen := map[string]int{}
	checked := 0
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") || name == "gate_online.go" {
			continue
		}
		file, parseErr := parser.ParseFile(fset, name, nil, parser.SkipObjectResolution)
		if parseErr != nil {
			t.Fatalf("parse %s: %v", name, parseErr)
		}
		if ast.IsGenerated(file) {
			continue
		}
		checked++

		ast.Inspect(file, func(n ast.Node) bool {
			bin, ok := n.(*ast.BinaryExpr)
			if !ok || bin.Op != token.MUL {
				return true
			}
			if !is90TimesTimeSecond(bin) {
				return true
			}
			seen[name]++
			ex, allowed := gateOnlineTTLExceptions[name]
			if !allowed || seen[name] > ex.count {
				t.Errorf("%s: hardcoded 90 * time.Second; use gateOnlineTTL (or justify in gateOnlineTTLExceptions)", fset.Position(bin.Pos()))
			}
			return true
		})
	}
	if checked == 0 {
		t.Fatal("no production files scanned")
	}
	for name, ex := range gateOnlineTTLExceptions {
		if got := seen[name]; got < ex.count {
			t.Errorf("gateOnlineTTLExceptions[%q] allows %d occurrences, but found only %d; shrink exception entry (%s)", name, ex.count, got, ex.reason)
		}
	}
}

func is90TimesTimeSecond(bin *ast.BinaryExpr) bool {
	return (isIntLit(bin.X, "90") && isTimeSecond(bin.Y)) ||
		(isIntLit(bin.Y, "90") && isTimeSecond(bin.X))
}

func isIntLit(expr ast.Expr, want string) bool {
	lit, ok := unwrapParens(expr).(*ast.BasicLit)
	return ok && lit.Kind == token.INT && lit.Value == want
}

func isTimeSecond(expr ast.Expr) bool {
	sel, ok := unwrapParens(expr).(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Second" {
		return false
	}
	pkg, ok := unwrapParens(sel.X).(*ast.Ident)
	return ok && pkg.Name == "time"
}
