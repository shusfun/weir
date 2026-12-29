package center

import (
	"go/parser"
	"go/token"
	"testing"
)

func TestFindSwallowedJSONCodecErrorsSelfTest(t *testing.T) {
	cases := []struct {
		name     string
		src      string
		wantHits int
	}{
		{
			name: "discard_marshal_err_blank",
			src: `package p
import "encoding/json"
func f(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}`,
			wantHits: 1,
		},
		{
			name: "discard_unmarshal_err_blank",
			src: `package p
import "encoding/json"
func f(b []byte, v any) {
	_ = json.Unmarshal(b, v)
}`,
			wantHits: 1,
		},
		{
			name: "eq_nil_comparison_dropped",
			src: `package p
import "encoding/json"
func f(b []byte, v any) {
	if json.Unmarshal(b, v) == nil {
		_ = v
	}
}`,
			wantHits: 1,
		},
		{
			name: "two_stmt_empty_branch",
			src: `package p
import "encoding/json"
func f(b []byte, v any) {
	err := json.Unmarshal(b, v)
	if err != nil {
	}
}`,
			wantHits: 1,
		},
		{
			name: "stream_decode_discarded",
			src: `package p
import (
	"encoding/json"
	"io"
)
func f(r io.Reader, v any) {
	_ = json.NewDecoder(r).Decode(v)
}`,
			wantHits: 1,
		},
		{
			name: "stream_encode_var_discarded",
			src: `package p
import (
	"encoding/json"
	"io"
)
func f(w io.Writer, v any) {
	enc := json.NewEncoder(w)
	enc.Encode(v)
}`,
			wantHits: 1,
		},
		{
			name: "slog_only_branch_falls_through",
			src: `package p
import (
	"encoding/json"
	"log/slog"
)
func f(b []byte, v any) {
	if err := json.Unmarshal(b, v); err != nil {
		slog.Warn("decode failed", "err", err)
	}
}`,
			wantHits: 1,
		},
		{
			name: "slog_only_with_empty_return",
			src: `package p
import (
	"encoding/json"
	"log/slog"
)
func f(b []byte, v any) {
	if err := json.Unmarshal(b, v); err != nil {
		slog.Warn("decode failed", "err", err)
		return
	}
}`,
			wantHits: 1,
		},
		{
			name: "tasks_note_only_branch",
			src: `package p
import "encoding/json"
type t struct{}
func (t) note(string) {}
type s struct{ tasks t }
func (x *s) f(b []byte, v any) {
	if err := json.Unmarshal(b, v); err != nil {
		x.tasks.note("decode failed")
	}
}`,
			wantHits: 1,
		},
		{
			name: "slog_only_tolerated_with_reason",
			src: `package p
import (
	"encoding/json"
	"log/slog"
)
func f(b []byte, v any) {
	// json-err-tolerated: best-effort diagnostic snapshot only
	if err := json.Unmarshal(b, v); err != nil {
		slog.Warn("decode failed", "err", err)
	}
}`,
			wantHits: 0,
		},
		{
			name: "slog_only_tolerated_without_reason_rejected",
			src: `package p
import (
	"encoding/json"
	"log/slog"
)
func f(b []byte, v any) {
	// json-err-tolerated:
	if err := json.Unmarshal(b, v); err != nil {
		slog.Warn("decode failed", "err", err)
	}
}`,
			wantHits: 1,
		},
		{
			name: "return_err_allowed",
			src: `package p
import "encoding/json"
func f(b []byte, v any) error {
	if err := json.Unmarshal(b, v); err != nil {
		return err
	}
	return nil
}`,
			wantHits: 0,
		},
		{
			name: "return_wrapped_err_allowed",
			src: `package p
import (
	"encoding/json"
	"fmt"
)
func f(b []byte, v any) error {
	if err := json.Unmarshal(b, v); err != nil {
		return fmt.Errorf("decode failed: %w", err)
	}
	return nil
}`,
			wantHits: 0,
		},
		{
			name: "assign_unknown_and_return_allowed",
			src: `package p
import (
	"encoding/json"
	"log/slog"
)
type res struct{ Status string }
func f(b []byte, v any) res {
	var r res
	if err := json.Unmarshal(b, v); err != nil {
		slog.Warn("decode failed", "err", err)
		r.Status = "unknown"
		return r
	}
	return r
}`,
			wantHits: 0,
		},
		{
			name: "log_printf_only_branch_falls_through",
			src: `package p
import (
	"encoding/json"
	"log"
)
func f(b []byte, v any) {
	if err := json.Unmarshal(b, v); err != nil {
		log.Printf("decode failed: %v", err)
	}
}`,
			wantHits: 1,
		},
		{
			name: "log_println_with_empty_return",
			src: `package p
import (
	"encoding/json"
	"log"
)
func f(b []byte, v any) {
	if err := json.Unmarshal(b, v); err != nil {
		log.Println("decode failed", err)
		return
	}
}`,
			wantHits: 1,
		},
		{
			name: "return_unrelated_err_rejected",
			src: `package p
import "encoding/json"
func f(b []byte, v any, otherErr error) error {
	if err := json.Unmarshal(b, v); err != nil {
		return otherErr
	}
	return nil
}`,
			wantHits: 1,
		},
		{
			name: "return_errors_new_rejected",
			src: `package p
import (
	"encoding/json"
	"errors"
)
func f(b []byte, v any) error {
	if err := json.Unmarshal(b, v); err != nil {
		return errors.New("bad json")
	}
	return nil
}`,
			wantHits: 1,
		},
		{
			name: "return_unknown_literal_rejected",
			src: `package p
import "encoding/json"
func f(b []byte, v any) string {
	if err := json.Unmarshal(b, v); err != nil {
		return "unknown"
	}
	return "ok"
}`,
			wantHits: 1,
		},
		{
			name: "if_else_swallowed_branch",
			src: `package p
import (
	"encoding/json"
	"log"
)
func f(b []byte, v any) int {
	if err := json.Unmarshal(b, v); err != nil {
		log.Printf("bad: %v", err)
	} else {
		return 1
	}
	return 0
}`,
			wantHits: 1,
		},
		{
			name: "two_stmt_if_else_swallowed_branch",
			src: `package p
import (
	"encoding/json"
	"log/slog"
)
func f(b []byte, v any) int {
	err := json.Unmarshal(b, v)
	if err != nil {
		slog.Warn("bad", "err", err)
	} else {
		return 1
	}
	return 0
}`,
			wantHits: 1,
		},
		{
			name: "return_fmt_errorf_without_err_rejected",
			src: `package p
import (
	"encoding/json"
	"fmt"
)
func f(b []byte, v any, other error) error {
	if err := json.Unmarshal(b, v); err != nil {
		return fmt.Errorf("bad: %w", other)
	}
	return nil
}`,
			wantHits: 1,
		},
		{
			name: "return_err_prefixed_const_rejected",
			src: `package p
import "encoding/json"
const errBadPayload = "bad_payload"
func f(b []byte, v any) string {
	if err := json.Unmarshal(b, v); err != nil {
		return errBadPayload
	}
	return "ok"
}`,
			wantHits: 1,
		},
	}

	fset := token.NewFileSet()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, err := parser.ParseFile(fset, tc.name+".go", tc.src, parser.ParseComments|parser.SkipObjectResolution)
			if err != nil {
				t.Fatalf("parse %s: %v", tc.name, err)
			}
			hits := findSwallowedJSONCodecErrors(fset, f)
			if len(hits) != tc.wantHits {
				t.Fatalf("got %d hits (%v), want %d", len(hits), hits, tc.wantHits)
			}
		})
	}
}
