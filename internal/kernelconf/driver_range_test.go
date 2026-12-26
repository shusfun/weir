package kernelconf

import (
	"fmt"
	"testing"
)

func TestDriverHalfOpenCoversAndValidate(t *testing.T) {
	d := Driver{
		Kernel:     "xray",
		Name:       "xray-range-test",
		MinVersion: "25.8.29",
		MaxVersion: "26.3.27",
		Protocols:  []string{"vless"},
		Run:        []string{"run", "-config", "{config}"},
		Check:      []string{"run", "-test", "-config", "{config}"},
		Templates:  map[string]any{"root": map[string]any{}},
	}

	// 四段版本与预发布后缀在 CompareVersionsStrict 下的语义：
	// 四段号按数字逐段补零比较（25.8.28 < 25.8.28.1 < 25.8.29）；
	// "-" 与 "+" 后缀被剥离（26.3.27-beta 与 26.3.27 相等）。
	c1, err1 := CompareVersionsStrict("25.8.28", "25.8.28.1")
	c2, err2 := CompareVersionsStrict("25.8.28.1", "25.8.29")
	if err1 != nil || err2 != nil || !(c1 < 0 && c2 < 0) {
		t.Fatalf("unexpected 4-segment ordering: cmp(25.8.28,25.8.28.1)=(%d,%v) cmp(25.8.28.1,25.8.29)=(%d,%v)",
			c1, err1, c2, err2)
	}
	if got, err := CompareVersionsStrict("26.3.27-beta", "26.3.27"); err != nil || got != 0 {
		t.Fatalf("CompareVersionsStrict(26.3.27-beta, 26.3.27) = (%d, %v), want (0, nil)", got, err)
	}

	cases := []struct {
		version string
		want    bool
	}{
		{"25.8.28", false},
		{"25.8.28.1", false},
		{"25.8.29", true},
		{"26.3.26", true},
		{"26.3.26.1", true},
		{"26.3.27", false},      // 半开区间不含 max_version
		{"26.3.27-beta", false}, // 剥离 -beta 后等于 max_version，不含
		{"26.3.28", false},
	}
	for _, tc := range cases {
		if got := d.Covers(tc.version); got != tc.want {
			t.Errorf("Covers(%q) for [%s, %s) = %v, want %v", tc.version, d.MinVersion, d.MaxVersion, got, tc.want)
		}
	}

	// 无上界（max_version 为空）时覆盖 >= min_version 的全部版本。
	openEnd := d
	openEnd.MaxVersion = ""
	if !openEnd.Covers("26.3.27") || !openEnd.Covers("99.0.0") || openEnd.Covers("25.8.28.9") {
		t.Fatalf("open-ended driver coverage mismatch for [%s, +inf)", openEnd.MinVersion)
	}

	// Validate：半开区间下 max_version 必须严格大于 min_version（equal 与 less 都必须拒绝）。
	for _, maxVer := range []string{"25.8.29", "25.8.28.1", "25.8.28"} {
		raw := fmt.Sprintf(`kernel: xray
name: xray-bad-range
min_version: 25.8.29
max_version: %s
protocols: [vless]
run: [run, -config, "{config}"]
check: [run, -test, -config, "{config}"]
templates:
  root: {}
`, maxVer)
		if _, err := ParseDriver(raw); err == nil {
			t.Errorf("ParseDriver accepted invalid range [%s, %s)", "25.8.29", maxVer)
		}
	}
}
