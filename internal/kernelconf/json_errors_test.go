package kernelconf

import "testing"

func TestKernelconfJSONErrors(t *testing.T) {
	t.Run("withDNS returns error on bad json", func(t *testing.T) {
		if _, err := withDNS([]byte("{bad-json"), "xray", "26.3.27", true); err == nil {
			t.Fatal("expected error for bad json in withDNS")
		}
	})

	t.Run("rejectUDP returns error on bad json", func(t *testing.T) {
		if _, err := rejectUDP([]byte("{bad-json"), "xray", []string{"in"}); err == nil {
			t.Fatal("expected error for bad json in rejectUDP")
		}
	})

	t.Run("selectGroupUDP returns error on bad json", func(t *testing.T) {
		groups := []group{{id: 1, members: []int64{1, 2}, udp: []int64{1}}}
		if _, err := selectGroupUDP([]byte("{bad-json"), "xray", groups); err == nil {
			t.Fatal("expected error for bad json in selectGroupUDP")
		}
	})
}
