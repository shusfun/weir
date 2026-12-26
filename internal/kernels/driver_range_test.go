package kernels

import (
	"sort"
	"testing"

	"github.com/shusfun/weir/internal/kernelconf"
)

func TestBuiltinDriverRangesContiguous(t *testing.T) {
	d := NewDrivers(nil)
	byKernel := map[string][]kernelconf.Driver{}
	for name := range Builtin() {
		drv, _, err := d.Resolve(name)
		if err != nil {
			t.Fatalf("resolve builtin driver %s: %v", name, err)
		}
		byKernel[drv.Kernel] = append(byKernel[drv.Kernel], drv)
	}
	if len(byKernel) == 0 {
		t.Fatal("no builtin drivers found")
	}

	kernels := make([]string, 0, len(byKernel))
	for k := range byKernel {
		kernels = append(kernels, k)
	}
	sort.Strings(kernels)

	for _, kernel := range kernels {
		list := byKernel[kernel]
		sort.Slice(list, func(i, j int) bool {
			cmp, err := CompareVersionsStrict(list[i].MinVersion, list[j].MinVersion)
			if err != nil {
				t.Fatalf("compare driver min_version %q vs %q: %v", list[i].MinVersion, list[j].MinVersion, err)
			}
			return cmp < 0
		})
		for i := 0; i < len(list)-1; i++ {
			cur, next := list[i], list[i+1]
			cmp, err := CompareVersionsStrict(cur.MinVersion, next.MinVersion)
			if err != nil {
				t.Fatalf("compare driver min_version %q vs %q: %v", cur.MinVersion, next.MinVersion, err)
			}
			if cmp == 0 {
				t.Errorf("%s: duplicate min_version %q between %s and %s", kernel, cur.MinVersion, cur.Name, next.Name)
			}
			if cur.MaxVersion == "" {
				t.Errorf("%s: non-last driver %s [%s, ) must set max_version=%s", kernel, cur.Name, cur.MinVersion, next.MinVersion)
				continue
			}
			if cur.MaxVersion != next.MinVersion {
				t.Errorf("%s: range gap/overlap between %s [%s, %s) and %s [%s, %s); want %s.max_version == %s",
					kernel, cur.Name, cur.MinVersion, cur.MaxVersion, next.Name, next.MinVersion, next.MaxVersion, cur.Name, next.MinVersion)
			}
		}
		last := list[len(list)-1]
		if last.MaxVersion != "" {
			t.Errorf("%s: last driver %s must have empty max_version, got %q", kernel, last.Name, last.MaxVersion)
		}
	}
}

func TestDriverSelectBoundaryVersions(t *testing.T) {
	d := NewDrivers(nil)
	cases := []struct {
		kernel  string
		version string
		want    string
	}{
		{"xray", "25.8.28", "xray-1.8"},
		{"xray", "25.8.28.1", "xray-1.8"},
		{"xray", "25.8.29", "xray-25.8"},
		{"xray", "26.3.26.9", "xray-25.8"},
		{"xray", "26.3.27", "xray-26.3"},
		{"xray", "26.3.27-beta", "xray-26.3"},
		{"xray", "26.10.16.1", "xray-26.3"},
		{"xray", "26.10.17", "xray-26.10"},
		{"xray", "26.12.21.9", "xray-26.10"},
		{"xray", "26.12.22", "xray-26.12"},
	}
	for _, tc := range cases {
		drv, _, err := d.Select(tc.kernel, tc.version)
		if err != nil {
			t.Errorf("Select(%q, %q) unexpected error: %v (want %s)", tc.kernel, tc.version, err, tc.want)
			continue
		}
		if drv.Name != tc.want {
			t.Errorf("Select(%q, %q) = %s, want %s", tc.kernel, tc.version, drv.Name, tc.want)
		}
	}
	if drv, _, err := d.Select("xray", "1.7.9"); err == nil {
		t.Errorf("Select(xray, 1.7.9) unexpectedly matched %s", drv.Name)
	}
}
