package xray

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net/http"
	"testing"
)

type stubRoundTripper func(*http.Request) (*http.Response, error)

func (fn stubRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func wrapTestFrame(msg []byte) []byte {
	buf := make([]byte, 5+len(msg))
	binary.BigEndian.PutUint32(buf[1:5], uint32(len(msg)))
	copy(buf[5:], msg)
	return buf
}

func TestQueryStatsRejectsOverflowedProtoLengths(t *testing.T) {
	maxVarint := []byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0x01}

	cases := []struct {
		name    string
		payload []byte
	}{
		{
			name:    "top_level_stat_length_overflow",
			payload: append([]byte{0x0a}, maxVarint...),
		},
		{
			name: "stat_name_length_overflow",
			payload: func() []byte {
				inner := append([]byte{0x0a}, maxVarint...)
				return append([]byte{0x0a, byte(len(inner))}, inner...)
			}(),
		},
		{
			name:    "unknown_bytes_field_length_overflow",
			payload: append([]byte{0x1a}, maxVarint...),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			frame := wrapTestFrame(tc.payload)
			client := &GRPCStatsClient{
				baseURL: "http://127.0.0.1:10085",
				service: "xray.app.stats.command.StatsService",
				engine:  "xray",
				transport: stubRoundTripper(func(*http.Request) (*http.Response, error) {
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Grpc-Status": []string{"0"}},
						Body:       io.NopCloser(bytes.NewReader(frame)),
					}, nil
				}),
			}
			if _, err := client.QueryTrafficStats(context.Background()); err == nil {
				t.Fatalf("expected decode error for %s, got nil", tc.name)
			}
		})
	}
}
