package nodeprobe

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/shusfun/weir/packages/contracts"
)

const mihomoStartupNoise = "time=\"2026-12-30T05:00:00Z\" level=info msg=\"Start initial configuration in progress\"\n" +
	"time=\"2026-12-30T05:00:00Z\" level=info msg=\"Initial configuration complete, total time: 2ms\"\n" +
	"time=\"2026-12-30T05:00:00Z\" level=info msg=\"Mixed(http+socks) proxy listening at: 127.0.0.1:41000\"\n"

func remoteDialLog(detail string) string {
	return mihomoStartupNoise + "time=\"2026-12-30T05:00:08Z\" level=warning msg=\"[TCP] dial node-test (match Match/) 127.0.0.1:50122 --> center.example.test:443 error: " + detail + "\"\n"
}

// 本机测试代理先接受了连接、远端拨号超时后断流：客户端只看到 TLS 阶段的 EOF，原因必须归到拨号超时。
func TestClassifyFailureRemoteDialTimeoutIsNotTLS(t *testing.T) {
	eof := errors.New(`Get "https://center.example.test/api/v1/node-test/download": EOF`)
	for _, detail := range []string{"dial tcp 203.0.113.9:443: i/o timeout", "context deadline exceeded", "203.0.113.9:443 connect error: context deadline exceeded"} {
		f := ClassifyFailure("tls", eof, remoteDialLog(detail))
		if f.Stage != "dial" || !strings.HasPrefix(f.Summary, "连接节点超时：") || strings.Contains(f.Summary, "TLS 握手失败") || !strings.Contains(f.Summary, detail) {
			t.Fatalf("detail %q classified as %+v, want dial timeout with kernel detail", detail, f)
		}
	}
	refused := ClassifyFailure("tls", eof, remoteDialLog("dial tcp 203.0.113.9:443: connect: connection refused"))
	if refused.Stage != "dial" || !strings.HasPrefix(refused.Summary, "连接节点失败：") {
		t.Fatalf("remote refused classified as %+v", refused)
	}
}

// 负向：真正的证书/握手错误、或没有远端拨号证据时，仍按 TLS 握手失败报告。
func TestClassifyFailureKeepsGenuineTLS(t *testing.T) {
	x509 := errors.New(`Get "https://center.example.test/x": tls: failed to verify certificate: x509: certificate signed by unknown authority`)
	if f := ClassifyFailure("tls", x509, remoteDialLog("context deadline exceeded")); f.Stage != "tls" || !strings.HasPrefix(f.Summary, "TLS 握手失败") {
		t.Fatalf("genuine x509 error reclassified: %+v", f)
	}
	eof := errors.New(`Get "https://center.example.test/x": EOF`)
	if f := ClassifyFailure("tls", eof, mihomoStartupNoise); f.Stage != "tls" {
		t.Fatalf("EOF without remote dial evidence reclassified: %+v", f)
	}
	if f := ClassifyFailure("tls", eof, ""); f.Stage != "tls" {
		t.Fatalf("EOF without log reclassified: %+v", f)
	}
}

// 真链路复现：本机 SOCKS5 应答成功后立即断开（同 mihomo 远端拨号超时断流），经 doStagedRequest 访问 HTTPS 端点。
func TestStagedRequestThroughProxyAttributesRemoteDialTimeout(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				buf := make([]byte, 512)
				if _, err := io.ReadAtLeast(c, buf, 3); err != nil { // greeting
					return
				}
				_, _ = c.Write([]byte{5, 0})
				if _, err := io.ReadAtLeast(c, buf, 5); err != nil { // connect request
					return
				}
				_, _ = c.Write([]byte{5, 0, 0, 1, 127, 0, 0, 1, 0, 80})
				_ = c.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
				_, _ = c.Read(buf) // ClientHello，随后断流
			}(c)
		}
	}()
	proxyURL, err := url.Parse("socks5://" + l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	tr := newStagedTransport(proxyURL, normalizeTimeouts(time.Second, time.Second, time.Second))
	defer tr.CloseIdleConnections()
	req, _ := http.NewRequestWithContext(t.Context(), "GET", "https://center.example.test/api/v1/node-test/download", nil)
	_, f, err := doStagedRequest(t.Context(), &http.Client{Transport: tr}, req, time.Second, 64, nil, func() string {
		return remoteDialLog("dial tcp 203.0.113.9:443: i/o timeout")
	})
	if err == nil || f == nil {
		t.Fatalf("expected failure, got err=%v f=%v", err, f)
	}
	if f.Stage != "dial" || strings.Contains(err.Error(), "TLS 握手失败") || !strings.Contains(err.Error(), "i/o timeout") {
		t.Fatalf("through-proxy remote dial timeout reported as %+v (err=%v)", f, err)
	}
}

// 自检失败没有任何输出时，原因必须保留真实 err，不能是「测试客户端自检失败：」空冒号。
func TestRunSelfCheckFailureKeepsRealError(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing-kernel")
	client := contracts.NodeTestClient{Target: "p", Proxies: []map[string]any{{"name": "p", "type": "socks5", "server": "127.0.0.1", "port": 1}}}
	_, err := Run(t.Context(), Options{Binary: missing, KernelVersion: "1.19.0", Target: "https://127.0.0.1/x", Token: "t",
		Run: []string{"-f", "{config}"}, Check: []string{"-t", "-f", "{config}"}, Client: client})
	assertSelfCheckReason(t, err)

	_, err = RunConcurrency(context.Background(), ConcurrencyOptions{Binary: missing, Target: "https://127.0.0.1/x", Token: "t",
		Run: []string{"-f", "{config}"}, Check: []string{"-t", "-f", "{config}"}, PrebuiltConfig: []byte("{}"), PrebuiltSOCKS: 1,
		Mode: "fixed", Levels: []int{1}, Rounds: 1, PayloadBytes: contracts.ConcurrencyPayloadNone, MaxDuration: time.Second})
	assertSelfCheckReason(t, err)
}

func assertSelfCheckReason(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("missing kernel binary passed self-check")
	}
	msg := err.Error()
	if !strings.HasPrefix(msg, "测试客户端自检失败：") || strings.TrimSpace(strings.TrimPrefix(msg, "测试客户端自检失败：")) == "" || !strings.Contains(msg, "missing-kernel") {
		t.Fatalf("self-check reason = %q, want real exec error", msg)
	}
}
