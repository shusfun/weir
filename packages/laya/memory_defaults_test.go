package laya

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDefaultMemoryAndCPUConstants(t *testing.T) {
	if DefaultMemoryBytes != 2560<<20 {
		t.Fatalf("DefaultMemoryBytes = %d, want %d (2560 MiB)", DefaultMemoryBytes, 2560<<20)
	}
	if DefaultMaxMemoryBytes != 3<<30 {
		t.Fatalf("DefaultMaxMemoryBytes = %d, want %d (3 GiB)", DefaultMaxMemoryBytes, 3<<30)
	}
	if DefaultMemorySwapExtraBytes != 512<<20 {
		t.Fatalf("DefaultMemorySwapExtraBytes = %d, want %d (512 MiB)", DefaultMemorySwapExtraBytes, 512<<20)
	}
	if DefaultMemorySwapBytes != DefaultMemoryBytes+DefaultMemorySwapExtraBytes {
		t.Fatalf("DefaultMemorySwapBytes = %d, want %d", DefaultMemorySwapBytes, DefaultMemoryBytes+DefaultMemorySwapExtraBytes)
	}
	if DefaultCPUMillis != 1000 || DefaultMaxCPUMillis != 2000 {
		t.Fatalf("CPU defaults = (%d, %d), want (1000, 2000)", DefaultCPUMillis, DefaultMaxCPUMillis)
	}
}

func TestDockerSpecMemorySwapValidationAndArgs(t *testing.T) {
	digest := "sha256:" + strings.Repeat("a", 64)
	base := DockerSpec{
		Name:            "example-laya",
		Repository:      "ghcr.io/ollaya-dev/ollaya",
		Digest:          digest,
		ModelVolume:     "example-laya-models",
		UID:             1000,
		GID:             1000,
		HostPort:        11435,
		MemoryBytes:     DefaultMemoryBytes,
		MemorySwapBytes: DefaultMemorySwapBytes,
		CPUMillis:       DefaultCPUMillis,
	}
	policy := DockerPolicy{
		Repositories:   []string{base.Repository},
		Digests:        []string{digest},
		MaxMemoryBytes: DefaultMaxMemoryBytes,
		MaxCPUMillis:   DefaultMaxCPUMillis,
	}

	args, err := DockerArguments("create", base, policy)
	if err != nil {
		t.Fatalf("default spec rejected: %v", err)
	}
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "--memory 2684354560 --memory-swap 3221225472 --cpus 1.000") {
		t.Fatalf("unexpected resource args: %s", joined)
	}

	// Swap equal to memory (no swap headroom) is permitted.
	equal := base
	equal.MemorySwapBytes = equal.MemoryBytes
	if err := equal.Validate(policy); err != nil {
		t.Fatalf("MemorySwapBytes == MemoryBytes rejected: %v", err)
	}

	// Swap at MaxMemoryBytes + 1 GiB upper bound is permitted.
	atMax := base
	atMax.MemorySwapBytes = policy.MaxMemoryBytes + MaxMemorySwapExtraBytes
	if err := atMax.Validate(policy); err != nil {
		t.Fatalf("MemorySwapBytes at upper bound rejected: %v", err)
	}

	// Legacy runtime.json without memory_swap_bytes unmarshals to 0 and must be rejected.
	var legacy DockerSpec
	raw := `{"name":"example-laya","repository":"ghcr.io/ollaya-dev/ollaya","digest":"` + digest + `","model_volume":"example-laya-models","uid":1000,"gid":1000,"host_port":11435,"memory_bytes":2147483648,"cpu_millis":2000}`
	if err := json.Unmarshal([]byte(raw), &legacy); err != nil {
		t.Fatalf("unmarshal legacy spec: %v", err)
	}
	if err := legacy.Validate(policy); err == nil {
		t.Fatal("legacy spec without memory_swap_bytes was accepted")
	}

	for name, swap := range map[string]uint64{
		"zero":              0,
		"below_memory":      base.MemoryBytes - 1,
		"above_max_plus_1g": policy.MaxMemoryBytes + MaxMemorySwapExtraBytes + 1,
	} {
		t.Run(name, func(t *testing.T) {
			bad := base
			bad.MemorySwapBytes = swap
			if err := bad.Validate(policy); err == nil {
				t.Fatalf("accepted invalid MemorySwapBytes=%d", swap)
			}
		})
	}
}

func TestDockerRuntimeRejectsMismatchedMemorySwap(t *testing.T) {
	d, i := dockerFixture()
	i.HostConfig.MemorySwap = int64(d.Spec.MemoryBytes) // missing the 512 MiB swap headroom
	if err := d.validateInspection(i); err == nil {
		t.Fatal("validateInspection accepted mismatched MemorySwap")
	}
}
