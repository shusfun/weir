package clientproto

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestSigningStringGoldenValues(t *testing.T) {
	pairGot := string(PairSigningString("abc123", "PUBKEY=="))
	pairWant := "weir-client-pair-v1\nabc123\nPUBKEY=="
	if pairGot != pairWant {
		t.Fatalf("PairSigningString = %q, want %q", pairGot, pairWant)
	}

	reqGot := string(RequestSigningString("POST", "/api/v1/client/hello", 42, 1700000000, "nonce_0123456789", []byte("{}")))
	// sha256("{}") = 44136fa355b3678a1146ad16f7e8649e94fb4fc21fe77e8310c060f61caaff8a
	reqWant := "weir-client-v1\nPOST\n/api/v1/client/hello\n42\n1700000000\nnonce_0123456789\n44136fa355b3678a1146ad16f7e8649e94fb4fc21fe77e8310c060f61caaff8a"
	if reqGot != reqWant {
		t.Fatalf("RequestSigningString = %q, want %q", reqGot, reqWant)
	}

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sigB64 := SignRequest(priv, "POST", "/api/v1/client/hello", 42, 1700000000, "nonce_0123456789", []byte("{}"))
	sig, err := base64.StdEncoding.DecodeString(sigB64)
	if err != nil {
		t.Fatalf("decode signature: %v", err)
	}
	if !ed25519.Verify(pub, []byte(reqWant), sig) {
		t.Fatal("SignRequest signature failed verification against golden signing string")
	}
}

func TestValidNonce(t *testing.T) {
	if !ValidNonce("0123456789abcdef") {
		t.Fatal("expected 16-char nonce to be valid")
	}
	if !ValidNonce(strings.Repeat("A", 64)) {
		t.Fatal("expected 64-char nonce to be valid")
	}
	for _, bad := range []string{"", "short_nonce", strings.Repeat("a", 65), "0123456789abcde!"} {
		if ValidNonce(bad) {
			t.Fatalf("expected nonce %q to be rejected", bad)
		}
	}
}

func TestPairValidate(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pubB64 := base64.StdEncoding.EncodeToString(pub)
	code := strings.Repeat("a", 32)
	sigB64 := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, PairSigningString(code, pubB64)))

	valid := Pair{Code: code, PublicKey: pubB64, Name: "  MacBook  ", Platform: "macos", Signature: sigB64}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid pair rejected: %v", err)
	}

	cases := []struct {
		name string
		edit func(*Pair)
	}{
		{"empty code", func(p *Pair) { p.Code = "" }},
		{"whitespace code", func(p *Pair) { p.Code = " " + code }},
		{"empty name", func(p *Pair) { p.Name = "   " }},
		{"long name", func(p *Pair) { p.Name = strings.Repeat("x", 65) }},
		{"bad platform", func(p *Pair) { p.Platform = "freebsd" }},
		{"bad pubkey base64", func(p *Pair) { p.PublicKey = "not-base64!" }},
		{"short pubkey", func(p *Pair) { p.PublicKey = base64.StdEncoding.EncodeToString([]byte("short")) }},
		{"bad sig base64", func(p *Pair) { p.Signature = "!!!" }},
		{"short sig", func(p *Pair) { p.Signature = base64.StdEncoding.EncodeToString([]byte("short")) }},
	}
	for _, tc := range cases {
		p := valid
		tc.edit(&p)
		if err := p.Validate(); err == nil {
			t.Errorf("%s: expected error", tc.name)
		}
	}
}

func TestHelloValidate(t *testing.T) {
	valid := Hello{Protocol: Protocol, Format: FormatMihomo, Digest: strings.Repeat("0a", 32), ClientVersion: "1.0.0"}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid hello rejected: %v", err)
	}
	emptyDigest := valid
	emptyDigest.Digest = ""
	emptyDigest.Format = FormatSingbox
	if err := emptyDigest.Validate(); err != nil {
		t.Fatalf("empty digest hello rejected: %v", err)
	}

	cases := []struct {
		name string
		edit func(*Hello)
	}{
		{"wrong protocol", func(h *Hello) { h.Protocol = 2 }},
		{"bad format", func(h *Hello) { h.Format = "clash" }},
		{"short digest", func(h *Hello) { h.Digest = "abcd" }},
		{"uppercase digest", func(h *Hello) { h.Digest = strings.Repeat("A", 64) }},
		{"long version", func(h *Hello) { h.ClientVersion = strings.Repeat("1", 65) }},
	}
	for _, tc := range cases {
		h := valid
		tc.edit(&h)
		if err := h.Validate(); err == nil {
			t.Errorf("%s: expected error", tc.name)
		}
	}
}

func TestDiagnoseActionValidate(t *testing.T) {
	for _, a := range []DiagnoseAction{
		{Action: DiagnoseRefetchConfig},
		{Action: DiagnoseReportErrors},
		{Action: DiagnoseSpeedtestLine, Line: "hk-1"},
	} {
		if err := a.Validate(); err != nil {
			t.Errorf("valid action %+v rejected: %v", a, err)
		}
	}
	if err := (DiagnoseAction{Action: "exec_shell"}).Validate(); !errors.Is(err, ErrDiagnoseNotAllowed) {
		t.Fatalf("unknown action err = %v, want ErrDiagnoseNotAllowed", err)
	}
	if err := (DiagnoseAction{Action: DiagnoseSpeedtestLine}).Validate(); err == nil {
		t.Fatal("speedtest_line without line must fail")
	}
}

func TestDecodeTelemetry(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	start := now.Add(-10 * time.Minute).Format(time.RFC3339)
	end := now.Format(time.RFC3339)

	good := `{"window_start":"` + start + `","window_end":"` + end + `","lines":[{"line":"hk-1","attempts":10,"successes":8,"drops":1,"latency_ms":[1,2,2,1,1,1,0,0]}]}`
	got, err := DecodeTelemetry(strings.NewReader(good), now)
	if err != nil {
		t.Fatalf("valid telemetry rejected: %v", err)
	}
	if len(got.Lines) != 1 || got.Lines[0].Line != "hk-1" {
		t.Fatalf("unexpected telemetry: %+v", got)
	}

	for _, field := range []string{`"domain":"example.com"`, `"connections":[]`} {
		bad := strings.TrimSuffix(good, "}") + "," + field + "}"
		_, err := DecodeTelemetry(strings.NewReader(bad), now)
		if !errors.Is(err, ErrForbiddenField) {
			t.Errorf("with %s: err = %v, want ErrForbiddenField", field, err)
		}
	}

	badLineField := `{"window_start":"` + start + `","window_end":"` + end + `","lines":[{"line":"hk-1","attempts":1,"successes":1,"drops":0,"latency_ms":[1,0,0,0,0,0,0,0],"domain":"a.b"}]}`
	if _, err := DecodeTelemetry(strings.NewReader(badLineField), now); !errors.Is(err, ErrForbiddenField) {
		t.Errorf("line domain field: err = %v, want ErrForbiddenField", err)
	}

	badCases := []struct {
		name string
		body string
	}{
		{"wrong histogram len", `{"window_start":"` + start + `","window_end":"` + end + `","lines":[{"line":"hk-1","attempts":1,"successes":1,"drops":0,"latency_ms":[1,0,0]}]}`},
		{"sum exceeds successes", `{"window_start":"` + start + `","window_end":"` + end + `","lines":[{"line":"hk-1","attempts":5,"successes":2,"drops":0,"latency_ms":[1,1,1,0,0,0,0,0]}]}`},
		{"negative bucket", `{"window_start":"` + start + `","window_end":"` + end + `","lines":[{"line":"hk-1","attempts":5,"successes":2,"drops":0,"latency_ms":[-1,1,0,0,0,0,0,0]}]}`},
		{"window too short", `{"window_start":"` + now.Add(-30*time.Second).Format(time.RFC3339) + `","window_end":"` + end + `","lines":[{"line":"hk-1","attempts":1,"successes":1,"drops":0,"latency_ms":[1,0,0,0,0,0,0,0]}]}`},
		{"empty lines", `{"window_start":"` + start + `","window_end":"` + end + `","lines":[]}`},
		{"trailing data", good + `{}`},
	}
	for _, tc := range badCases {
		if _, err := DecodeTelemetry(strings.NewReader(tc.body), now); err == nil {
			t.Errorf("%s: expected error", tc.name)
		}
	}
}

func TestDecodeDiagnoseResult(t *testing.T) {
	at := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC).Format(time.RFC3339)
	good := `{"id":"diag1","action":"report_errors","ok":true,"errors":[{"stage":"dns","code":"timeout","count":3,"last_at":"` + at + `"}]}`
	if _, err := DecodeDiagnoseResult(strings.NewReader(good)); err != nil {
		t.Fatalf("valid diagnose result rejected: %v", err)
	}
	badForbidden := strings.TrimSuffix(good, "}") + `,"domain":"example.com"}`
	if _, err := DecodeDiagnoseResult(strings.NewReader(badForbidden)); !errors.Is(err, ErrForbiddenField) {
		t.Fatalf("forbidden field err = %v, want ErrForbiddenField", err)
	}
	badAction := `{"id":"diag1","action":"shell","ok":true}`
	if _, err := DecodeDiagnoseResult(strings.NewReader(badAction)); !errors.Is(err, ErrDiagnoseNotAllowed) {
		t.Fatalf("bad action err = %v, want ErrDiagnoseNotAllowed", err)
	}
	badToken := `{"id":"diag1","action":"report_errors","ok":true,"errors":[{"stage":"DNS!","code":"timeout","count":1,"last_at":"` + at + `"}]}`
	if _, err := DecodeDiagnoseResult(strings.NewReader(badToken)); err == nil {
		t.Fatal("invalid stage token must fail")
	}
	negLatency := `{"id":"diag1","action":"speedtest_line","ok":true,"latency_ms":-5}`
	if _, err := DecodeDiagnoseResult(strings.NewReader(negLatency)); err == nil {
		t.Fatal("negative latency must fail")
	}
	var errs []string
	for i := 0; i < 51; i++ {
		errs = append(errs, `{"stage":"dns","code":"timeout","count":1,"last_at":"`+at+`"}`)
	}
	tooMany := `{"id":"diag1","action":"report_errors","ok":false,"errors":[` + strings.Join(errs, ",") + `]}`
	if _, err := DecodeDiagnoseResult(strings.NewReader(tooMany)); err == nil {
		t.Fatal(">50 errors must fail")
	}
}
