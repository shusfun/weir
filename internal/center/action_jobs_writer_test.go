package center

import (
	"net/http"
	"testing"
)

func TestDetachedResponseWriterWriteHeaderIdempotent(t *testing.T) {
	rec := newDetachedRecorder()
	w := newDetachedResponseWriter(rec)

	// 未写出前允许多次修正状态码，以最后一次为准。
	w.WriteHeader(http.StatusCreated)
	if w.Status() != http.StatusCreated {
		t.Fatalf("status before write = %d, want 201", w.Status())
	}

	w.WriteHeaderNow()
	if !w.Written() || rec.Code != http.StatusCreated {
		t.Fatalf("after WriteHeaderNow: written=%v code=%d, want true/201", w.Written(), rec.Code)
	}

	// 写出后再次调用 WriteHeader 不得覆盖已提交的状态码。
	w.WriteHeader(http.StatusInternalServerError)
	if w.Status() != http.StatusCreated || rec.Code != http.StatusCreated {
		t.Fatalf("after second WriteHeader: w.Status=%d rec.Code=%d, want 201/201", w.Status(), rec.Code)
	}
}
