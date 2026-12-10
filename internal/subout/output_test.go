package subout

import (
	"strings"
	"testing"
)

func TestSubscriptionXHTTPAndGRPCSettings(t *testing.T) {
	const base = "vless://03618a13-809f-4cbe-9a75-521f2e0b32a9@104.16.0.8:443"
	xh := base + "?type=xhttp&security=tls&sni=cdn.example.test&xhttp-host=cdn.example.test&path=%2Fweir&mode=stream-one"
	p, err := ClashProxy(xh)
	if err != nil {
		t.Fatal(err)
	}
	opt, ok := p["xhttp-opts"].(map[string]any)
	if !ok || p["network"] != "xhttp" || p["tls"] != true || opt["host"] != "cdn.example.test" || opt["path"] != "/weir" || opt["mode"] != "stream-one" {
		t.Fatalf("XHTTP options: %v", p)
	}
	if _, err := singboxOutput([]string{xh}); err == nil {
		t.Fatal("sing-box should reject an unsupported XHTTP transport")
	}
	grpc := base + "?type=grpc&security=tls&sni=cdn.example.test&authority=cdn.example.test&serviceName=weir"
	p, err = ClashProxy(grpc)
	if err != nil {
		t.Fatal(err)
	}
	opt, ok = p["grpc-opts"].(map[string]any)
	if !ok || opt["grpc-service-name"] != "weir" || p["servername"] != "cdn.example.test" {
		t.Fatalf("gRPC options: %v", p)
	}
	b, err := singboxOutput([]string{grpc})
	if err != nil || !strings.Contains(string(b), "service_name") || !strings.Contains(string(b), "cdn.example.test") {
		t.Fatalf("sing-box gRPC: %s %v", b, err)
	}
	ws := base + "?type=ws&security=tls&sni=cdn.example.test"
	p, err = ClashProxy(ws)
	if err != nil || p["ws-opts"].(map[string]any)["headers"] != nil {
		t.Fatal("empty WS Host was emitted")
	}
}
