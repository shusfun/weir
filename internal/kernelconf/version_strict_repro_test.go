package kernelconf

import "testing"

func TestVersionStrictRejectsInvalidVersions(t *testing.T) {
	invalid := []string{
		"",
		"   ",
		"v",
		"unknown",
		"latest",
		"26.x.1",
		"1..2",
		".1.2",
		"1.2.",
		"1.-2.3",
		"-beta.1",
		"vv1.2.3",
		"1.2a.3",
	}
	for _, v := range invalid {
		if got, err := ParseVersion(v); err == nil {
			t.Errorf("ParseVersion(%q) = %v, want error", v, got)
		}
		if got, err := CompareVersionsStrict(v, "1.0.0"); err == nil {
			t.Errorf("CompareVersionsStrict(%q, \"1.0.0\") = %d, want error", v, got)
		}
		if got, err := CompareVersionsStrict("1.0.0", v); err == nil {
			t.Errorf("CompareVersionsStrict(\"1.0.0\", %q) = %d, want error", v, got)
		}
	}

	validCmp := []struct {
		a, b string
		sign int
	}{
		{"v1.14.3", "1.14.3", 0},
		{"1.14.3-beta.1", "1.14.3", 0},
		{"1.14.3+build.42", "1.14.3", 0},
		{"1.12", "1.12.0", 0},
		{"25.8.28", "25.8.28.1", -1},
		{"25.8.28.1", "25.8.29", -1},
		{"26.3.27", "26.10.17", -1},
		{"1.12.0", "1.9.9", 1},
		{"0", "0.0.0", 0},
	}
	for _, tc := range validCmp {
		got, err := CompareVersionsStrict(tc.a, tc.b)
		if err != nil {
			t.Errorf("CompareVersionsStrict(%q, %q) unexpected error: %v", tc.a, tc.b, err)
			continue
		}
		if (tc.sign < 0 && got >= 0) || (tc.sign > 0 && got <= 0) || (tc.sign == 0 && got != 0) {
			t.Errorf("CompareVersionsStrict(%q, %q) = %d, want sign %d", tc.a, tc.b, got, tc.sign)
		}
	}

	// Driver validation must reject non-numeric min_version / max_version.
	badMin := `kernel: xray
name: xray-bad-min
min_version: 26.x.1
protocols: [vless]
run: [run, -config, "{config}"]
check: [run, -test, -config, "{config}"]
templates:
  root: {}
`
	if _, err := ParseDriver(badMin); err == nil {
		t.Error("ParseDriver accepted invalid min_version \"26.x.1\"")
	}
	badMax := `kernel: xray
name: xray-bad-max
min_version: 1.0.0
max_version: latest
protocols: [vless]
run: [run, -config, "{config}"]
check: [run, -test, -config, "{config}"]
templates:
  root: {}
`
	if _, err := ParseDriver(badMax); err == nil {
		t.Error("ParseDriver accepted invalid max_version \"latest\"")
	}

	// Covers must return false for invalid version strings even when min_version is 0.0.0.
	d := Driver{MinVersion: "0.0.0"}
	for _, v := range []string{"unknown", "latest", "26.x.1", ""} {
		if d.Covers(v) {
			t.Errorf("Driver{MinVersion: 0.0.0}.Covers(%q) = true, want false", v)
		}
	}
}
