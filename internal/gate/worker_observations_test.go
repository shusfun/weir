package gate

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/packages/contracts"
)

type sourceProbeTransport func(*http.Request) (*http.Response, error)

func (f sourceProbeTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestWorkerSourceProbesDoNotRetainResponsesOrCredentials(t *testing.T) {
	calls := 0
	client := &http.Client{Transport: sourceProbeTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.Method != http.MethodHead || req.URL.Scheme != "https" || req.Header.Get("Authorization") != "" || req.URL.User != nil {
			t.Fatal("source probe sent an unsafe request")
		}
		if req.URL.Host == "huggingface.co" {
			return nil, errors.New("external failure containing secret")
		}
		status := 200
		if req.URL.Host == "hf-mirror.com" {
			status = 403
		}
		return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("external secret"))}, nil
	})}
	observed := probeWorkerSources(t.Context(), client)
	if calls != 4 || !observed["github"] || observed["huggingface"] || observed["hf_mirror"] || !observed["modelscope"] {
		t.Fatalf("source capability results: %+v calls=%d", observed, calls)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got := probeWorkerSources(ctx, client); len(got) != 0 || calls != 4 {
		t.Fatal("cancelled probes performed network access")
	}
}

func TestGateRejectsRemovedLayaTasksAndRoutes(t *testing.T) {
	a := &Agent{P: Paths{Root: t.TempDir()}}
	if r := a.runAction(t.Context(), contracts.Action{Kind: "laya.classify", ExpiresAt: time.Now().Add(time.Minute)}); r.OK || r.Error != errUnknownAction.Error() {
		t.Fatalf("runAction(laya.classify) = %+v, want error %q", r, errUnknownAction.Error())
	}
	if _, err := a.runCPUTask(t.Context(), contracts.Task{Kind: "laya.classify"}); err == nil {
		t.Fatal("runCPUTask(laya.classify) unexpectedly succeeded")
	}
	caps := a.workerCapabilities()
	for _, kind := range []string{"laya.prepare", "laya.install", "laya.remove", "laya.classify"} {
		if _, ok := caps.Tasks[kind]; ok {
			t.Fatalf("worker capabilities still advertise removed task %q", kind)
		}
	}
	h := &Helper{P: Paths{KernelsDir: t.TempDir()}}
	handler := h.Handler()
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/laya"},
		{http.MethodPost, "/laya/prepare"},
		{http.MethodGet, "/laya/prepare"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound && rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s %s status = %d, want 404 or 405", tc.method, tc.path, rec.Code)
		}
	}
}
