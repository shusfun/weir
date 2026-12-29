package center

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/shusfun/weir/internal/accountsecurity"
	"github.com/shusfun/weir/internal/policydata"
)

func parseTightenNumericDirections(t *testing.T, path string) (lowerIsStricter, higherIsStricter map[string]bool) {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, nil, 0)
	if err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	lowerIsStricter = map[string]bool{}
	higherIsStricter = map[string]bool{}

	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "Tighten" || fn.Body == nil {
			continue
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			sw, ok := n.(*ast.SwitchStmt)
			if !ok {
				return true
			}
			for _, stmt := range sw.Body.List {
				cc, ok := stmt.(*ast.CaseClause)
				if !ok || len(cc.List) == 0 {
					continue
				}
				var keys []string
				for _, expr := range cc.List {
					lit, ok := expr.(*ast.BasicLit)
					if !ok || lit.Kind != token.STRING {
						continue
					}
					v, err := strconv.Unquote(lit.Value)
					if err != nil {
						t.Fatalf("unquote case literal %s: %v", lit.Value, err)
					}
					keys = append(keys, v)
				}
				hasGT, hasLT := false, false
				for _, bodyStmt := range cc.Body {
					ast.Inspect(bodyStmt, func(bn ast.Node) bool {
						be, ok := bn.(*ast.BinaryExpr)
						if !ok {
							return true
						}
						l, lok := be.X.(*ast.Ident)
						r, rok := be.Y.(*ast.Ident)
						if lok && rok && l.Name == "value" && r.Name == "old" {
							if be.Op == token.GTR {
								hasGT = true
							} else if be.Op == token.LSS {
								hasLT = true
							}
						}
						return true
					})
				}
				if hasGT && !hasLT {
					for _, k := range keys {
						lowerIsStricter[k] = true
					}
				} else if hasLT && !hasGT {
					for _, k := range keys {
						higherIsStricter[k] = true
					}
				}
			}
			return false
		})
	}
	return lowerIsStricter, higherIsStricter
}

func TestAccountPolicyNumericDirectionsContract(t *testing.T) {
	numericKeys := accountsecurity.NumericPolicyKeys()
	tightenLower, tightenHigher := parseTightenNumericDirections(t, filepath.Join("..", "protection", "policy.go"))

	if len(tightenLower) == 0 || len(tightenHigher) == 0 {
		t.Fatalf("failed to parse Tighten numeric directions: lower=%v higher=%v", tightenLower, tightenHigher)
	}

	// 以下 7 个数值键不在 protection.Tighten 的自动收紧白名单内（人工策略修改时由 accountPolicyLowerLoosensKeys 判断方向）。
	// 新增数值键必须显式归入 Tighten 或在此登记，否则失败并列出键名。
	manualOnlyNumericKeys := map[string]bool{
		"access_code_attempts":           true,
		"access_code_window_seconds":     true,
		"code_attempts":                  true,
		"code_lifetime_seconds":          true,
		"human_challenge_ip_ten_minutes": true,
		"human_challenge_site_minute":    true,
		"human_lifetime_seconds":         true,
	}

	// 只能人工设置、且数值越小越松的键（主人已拍板）。
	manualOnlyLowerLoosensKeys := map[string]bool{
		"access_code_window_seconds": true,
	}

	expectedLowerLoosens := maps.Clone(tightenHigher)
	for k := range manualOnlyLowerLoosensKeys {
		if !manualOnlyNumericKeys[k] {
			t.Errorf("manualOnlyLowerLoosensKeys key %q not in manualOnlyNumericKeys", k)
		}
		expectedLowerLoosens[k] = true
	}
	if !maps.Equal(expectedLowerLoosens, accountPolicyLowerLoosensKeys) {
		t.Fatalf("expected lowerLoosens keys (Tighten higher-is-stricter ∪ manualOnlyLowerLoosensKeys) %v != accountPolicyLowerLoosensKeys %v", sortedMapKeys(expectedLowerLoosens), sortedMapKeys(accountPolicyLowerLoosensKeys))
	}

	for k := range tightenLower {
		if tightenHigher[k] {
			t.Errorf("policy key %q declared in both Tighten directions", k)
		}
		if !numericKeys[k] {
			t.Errorf("Tighten lower-is-stricter key %q not in NumericPolicyKeys()", k)
		}
	}
	for k := range tightenHigher {
		if !numericKeys[k] {
			t.Errorf("Tighten higher-is-stricter key %q not in NumericPolicyKeys()", k)
		}
	}

	var undeclared []string
	for k := range numericKeys {
		if !tightenLower[k] && !tightenHigher[k] && !manualOnlyNumericKeys[k] {
			undeclared = append(undeclared, k)
		}
	}
	sort.Strings(undeclared)
	if len(undeclared) > 0 {
		t.Fatalf("numeric policy keys missing explicit direction declaration: %v", undeclared)
	}

	var stale []string
	for k := range manualOnlyNumericKeys {
		if !numericKeys[k] || tightenLower[k] || tightenHigher[k] {
			stale = append(stale, k)
		}
	}
	sort.Strings(stale)
	if len(stale) > 0 {
		t.Fatalf("stale manualOnlyNumericKeys entries (moved to Tighten or removed): %v", stale)
	}
}

func TestAccountPolicyNumericWarningsUsesInt64(t *testing.T) {
	before := policydata.Values{"mail_ip_hour": json.RawMessage("30")}
	after := policydata.Values{"mail_ip_hour": json.RawMessage("30.5")}
	warnings := accountPolicyNumericWarnings(before, after)
	if len(warnings) != 1 || !strings.Contains(warnings[0], "新策略数值解码失败") {
		t.Fatalf("expected int64 decode failure warning for float value, got %v", warnings)
	}
}

func TestAccountPolicyAccessCodeWindowLowerLoosens(t *testing.T) {
	before := policydata.Values{"access_code_window_seconds": json.RawMessage("600")}
	afterShorter := policydata.Values{"access_code_window_seconds": json.RawMessage("300")}
	if warnings := accountPolicyNumericWarnings(before, afterShorter); len(warnings) != 1 || !strings.Contains(warnings[0], "放宽警告") {
		t.Fatalf("expected loosening warning when shortening access_code_window_seconds, got %v", warnings)
	}
	afterLonger := policydata.Values{"access_code_window_seconds": json.RawMessage("900")}
	if warnings := accountPolicyNumericWarnings(before, afterLonger); len(warnings) != 0 {
		t.Fatalf("expected no loosening warning when lengthening access_code_window_seconds, got %v", warnings)
	}
}
