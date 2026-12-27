package layahost

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/shusfun/weir/packages/laya"
)

func TestControllerOnlyUsesApprovedFixedActions(t *testing.T) {
	digest := "sha256:" + strings.Repeat("a", 64)
	doc := Deployment{Schema: 1, Version: "v0.18.0", Model: laya.DefaultModel, Spec: laya.DockerSpec{Name: "test-laya", Repository: "ghcr.io/ollaya-dev/ollaya", Digest: digest, ModelVolume: "test-models", UID: 1000, GID: 1000, HostPort: 11435, MemoryBytes: laya.DefaultMemoryBytes, MemorySwapBytes: laya.DefaultMemorySwapBytes, CPUMillis: laya.DefaultCPUMillis}, Policy: laya.DockerPolicy{Repositories: []string{"ghcr.io/ollaya-dev/ollaya"}, Digests: []string{digest}, MaxMemoryBytes: laya.DefaultMaxMemoryBytes, MaxCPUMillis: laya.DefaultMaxCPUMillis}}
	calls := 0
	c := Controller{Load: func() (Deployment, error) { return doc, nil }, Execute: func(context.Context, []string) ([]byte, error) {
		calls++
		return nil, errors.New("password=DOCKER_PRIVATE_ERROR")
	}}
	for _, body := range []string{
		`{"operation":"exec","expected_digest":"` + digest + `","expected_version":"v0.18.0"}`,
		`{"operation":"ensure","expected_digest":"sha256:` + strings.Repeat("b", 64) + `","expected_version":"v0.18.0"}`,
		`{"operation":"ensure","expected_digest":"` + digest + `","expected_version":"v0.18.0","args":["--privileged"]}`,
	} {
		w := httptest.NewRecorder()
		c.Handler().ServeHTTP(w, httptest.NewRequest("POST", "/laya", strings.NewReader(body)))
		if w.Code < 400 || calls != 0 {
			t.Fatalf("unapproved operation executed: %d %d", w.Code, calls)
		}
	}
	request := httptest.NewRequest("POST", "/laya", strings.NewReader(`{"operation":"status","expected_digest":"`+digest+`","expected_version":"v0.18.0"}`))
	const trace = "0123456789abcdef0123456789abcdef"
	request.Header.Set("traceparent", "00-"+trace+"-1111111111111111-01")
	w := httptest.NewRecorder()
	c.Handler().ServeHTTP(w, request)
	if w.Code != 422 || strings.Contains(w.Body.String(), "DOCKER_PRIVATE_ERROR") || !strings.Contains(w.Header().Get("traceparent"), trace) {
		t.Fatalf("error boundary: %d %s", w.Code, w.Body.String())
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := c.Operation(ctx, Request{Operation: "ensure", ExpectedDigest: digest, ExpectedVersion: doc.Version}); !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatalf("cancel reached Docker: %d %v", calls, err)
	}
}

func TestControllerReconcileRestartPolicy(t *testing.T) {
	digest := "sha256:" + strings.Repeat("a", 64)
	doc := Deployment{Schema: 1, Version: "v0.18.0", Model: laya.DefaultModel, Spec: laya.DockerSpec{Name: "test-laya", Repository: "ghcr.io/ollaya-dev/ollaya", Digest: digest, ModelVolume: "test-models", UID: 1000, GID: 1000, HostPort: 11435, MemoryBytes: laya.DefaultMemoryBytes, MemorySwapBytes: laya.DefaultMemorySwapBytes, CPUMillis: laya.DefaultCPUMillis}, Policy: laya.DockerPolicy{Repositories: []string{"ghcr.io/ollaya-dev/ollaya"}, Digests: []string{digest}, MaxMemoryBytes: laya.DefaultMaxMemoryBytes, MaxCPUMillis: laya.DefaultMaxCPUMillis}}
	for _, test := range []struct {
		name      string
		load      func() (Deployment, error)
		policy    string
		missing   bool
		wantWrite int
	}{
		{name: "no deployment", load: func() (Deployment, error) { return Deployment{}, errors.New("missing") }},
		{name: "missing container", load: func() (Deployment, error) { return doc, nil }, missing: true},
		{name: "legacy container", load: func() (Deployment, error) { return doc, nil }, policy: "no", wantWrite: 1},
		{name: "compliant container", load: func() (Deployment, error) { return doc, nil }, policy: "unless-stopped"},
	} {
		t.Run(test.name, func(t *testing.T) {
			var writes int
			controller := Controller{Load: test.load, Execute: func(_ context.Context, args []string) ([]byte, error) {
				if args[0] == "inspect" {
					if test.missing {
						return nil, laya.ErrContainerMissing
					}
					return hostDockerInspection(doc, test.policy), nil
				}
				writes++
				return nil, nil
			}}
			controller.ReconcileRestartPolicy(t.Context())
			if writes != test.wantWrite {
				t.Fatalf("writes=%d want=%d", writes, test.wantWrite)
			}
		})
	}
}

func hostDockerInspection(doc Deployment, restartPolicy string) []byte {
	inspection := map[string]any{
		"Name":   "/" + doc.Spec.Name,
		"Config": map[string]any{"Image": doc.Spec.Repository + "@" + doc.Spec.Digest, "User": "1000:1000", "Labels": map[string]string{"laya.managed": "true"}},
		"State":  map[string]any{"Status": "running", "Running": true},
		"HostConfig": map[string]any{
			"ReadonlyRootfs": true, "RestartPolicy": map[string]string{"Name": restartPolicy},
			"CapDrop": []string{"ALL"}, "SecurityOpt": []string{"no-new-privileges=true"},
			"Memory": doc.Spec.MemoryBytes, "MemorySwap": doc.Spec.MemorySwapBytes, "NanoCpus": int64(doc.Spec.CPUMillis) * 1_000_000, "PidsLimit": 128,
			"NetworkMode": "default", "PortBindings": map[string]any{"11435/tcp": []map[string]string{{"HostIp": "127.0.0.1", "HostPort": "11435"}}},
		},
		"Mounts": []map[string]any{{"Type": "volume", "Name": doc.Spec.ModelVolume, "Destination": "/home/ollaya/.ollaya", "RW": true}},
	}
	b, _ := json.Marshal([]any{inspection})
	return b
}

func TestDeploymentRejectsLegacyRuntimeWithoutMemorySwap(t *testing.T) {
	digest := "sha256:" + strings.Repeat("a", 64)
	raw := `{"schema":1,"version":"v0.18.0","model":"` + laya.DefaultModel + `","spec":{"name":"test-laya","repository":"ghcr.io/ollaya-dev/ollaya","digest":"` + digest + `","model_volume":"test-models","uid":1000,"gid":1000,"host_port":11435,"memory_bytes":2147483648,"cpu_millis":2000},"policy":{"Repositories":["ghcr.io/ollaya-dev/ollaya"],"Digests":["` + digest + `"],"MaxMemoryBytes":2147483648,"MaxCPUMillis":2000}}`
	var doc Deployment
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatalf("unmarshal legacy deployment: %v", err)
	}
	if err := doc.Validate(); err == nil {
		t.Fatal("Deployment.Validate accepted legacy runtime.json without memory_swap_bytes")
	}
}
