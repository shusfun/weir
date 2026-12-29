package gate

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/shusfun/weir/packages/contracts"
)

func TestSingboxHotUsersResultsFormat(t *testing.T) {
	oldCfg := []byte(`{"inbounds":[{"type":"vless","tag":"vl-1","users":[{"name":"u1","uuid":"1"}]}]}`)
	newCfg := []byte(`{"inbounds":[{"type":"vless","tag":"vl-1","users":[{"name":"u2","uuid":"2"}]}]}`)

	cases := []struct {
		name     string
		response string
		revoked  []string
		wantNil  bool
		wantVal  int
	}{
		{
			name:     "no_revoke_omitted_results_is_zero",
			response: `{"ok":true}`,
			wantVal:  0,
		},
		{
			name:     "no_revoke_null_results_is_zero",
			response: `{"ok":true,"results":null}`,
			wantVal:  0,
		},
		{
			name:     "with_revoke_omitted_results_is_nil",
			response: `{"ok":true}`,
			revoked:  []string{"u1"},
			wantNil:  true,
		},
	}

	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.URL.Path == "/version" {
					_, _ = w.Write([]byte(`{"version":"sing-box 1.14.11","weir_hot_users":1}`))
					return
				}
				_, _ = w.Write([]byte(tc.response))
			}))
			defer srv.Close()

			h, _ := newSingboxHotTestHelper(t, oldCfg)
			req := ApplyRequest{
				Kernels:   map[string]string{"sing-box": "1.14.11"},
				Configs:   map[string][]byte{"sing-box": newCfg},
				Args:      singboxArgs(),
				HotUsers:  map[string]bool{"sing-box": true},
				Observers: map[string]contracts.ConnectionObserver{"sing-box": {Port: parseTestServerPort(t, srv), Secret: testSingboxSecret}},
				Revision:  int64(100 + i),
			}
			if len(tc.revoked) > 0 {
				req.RevokedUsers = map[string][]string{"sing-box": tc.revoked}
			}

			res := h.Apply(t.Context(), req)
			if !res.OK || res.Mode != contracts.ApplyHotUsers {
				t.Fatalf("Apply = %+v", res)
			}
			got, exists := res.Disconnects["sing-box"]
			if !exists {
				t.Fatalf("Disconnects[sing-box] missing from %+v", res.Disconnects)
			}
			if tc.wantNil {
				if got != nil {
					t.Fatalf("Disconnects[sing-box] = %v (%d), want nil", got, *got)
				}
			} else {
				if got == nil || *got != tc.wantVal {
					t.Fatalf("Disconnects[sing-box] = %v, want &%d", got, tc.wantVal)
				}
			}

			found := false
			for _, ev := range res.Events {
				if ev.Kind != contracts.KernelEventHotUsersSucceeded {
					continue
				}
				found = true
				if tc.wantNil {
					if ev.Disconnects != nil {
						t.Fatalf("event disconnects = %v (%d), want nil", ev.Disconnects, *ev.Disconnects)
					}
				} else {
					if ev.Disconnects == nil || *ev.Disconnects != tc.wantVal {
						t.Fatalf("event disconnects = %v, want &%d", ev.Disconnects, tc.wantVal)
					}
				}
			}
			if !found {
				t.Fatalf("missing %s event in %+v", contracts.KernelEventHotUsersSucceeded, res.Events)
			}
		})
	}
}
