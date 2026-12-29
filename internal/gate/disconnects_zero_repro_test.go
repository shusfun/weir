package gate

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/shusfun/weir/packages/contracts"
)

func TestSingboxHotUsersDisconnectsZeroWithoutRevoke(t *testing.T) {
	oldCfg := []byte(`{"inbounds":[{"type":"vless","tag":"vl-1","users":[{"name":"u1","uuid":"1"}]}]}`)
	newCfg := []byte(`{"inbounds":[{"type":"vless","tag":"vl-1","users":[{"name":"u2","uuid":"2"}]}]}`)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/version" {
			_, _ = w.Write([]byte(`{"version":"sing-box 1.14.11","weir_hot_users":1}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"results":[]}`))
	}))
	defer srv.Close()

	h, _ := newSingboxHotTestHelper(t, oldCfg)
	res := h.Apply(t.Context(), ApplyRequest{
		Kernels:   map[string]string{"sing-box": "1.14.11"},
		Configs:   map[string][]byte{"sing-box": newCfg},
		Args:      singboxArgs(),
		HotUsers:  map[string]bool{"sing-box": true},
		Observers: map[string]contracts.ConnectionObserver{"sing-box": {Port: parseTestServerPort(t, srv), Secret: testSingboxSecret}},
		Revision:  91,
	})
	if !res.OK || res.Mode != contracts.ApplyHotUsers {
		t.Fatalf("Apply = %+v", res)
	}
	if got := res.Disconnects["sing-box"]; got == nil || *got != 0 {
		t.Fatalf("Disconnects[sing-box] = %v, want &0 when no revocation", got)
	}
	found := false
	for _, ev := range res.Events {
		if ev.Kind == contracts.KernelEventHotUsersSucceeded {
			found = true
			if ev.Disconnects == nil || *ev.Disconnects != 0 {
				t.Fatalf("event disconnects = %v, want &0 when no revocation", ev.Disconnects)
			}
		}
	}
	if !found {
		t.Fatalf("missing %s event in %+v", contracts.KernelEventHotUsersSucceeded, res.Events)
	}
}
