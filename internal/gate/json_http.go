package gate

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
)

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	if err := json.NewEncoder(w).Encode(v); err != nil { // json-err-tolerated: HTTP response headers already sent; cannot emit secondary error payload
		log.Printf("operation=gate.helper.write_json outcome=failed code=%d reason=%q", code, err.Error())
	}
}

func decodeJSONLimit(w http.ResponseWriter, r *http.Request, limit int64, op string, dst any, errMsg string) bool {
	if err := json.NewDecoder(io.LimitReader(r.Body, limit)).Decode(dst); err != nil {
		log.Printf("operation=%s outcome=failed reason=%q", op, err.Error())
		writeJSON(w, http.StatusBadRequest, ApplyResult{Error: errMsg})
		return false
	}
	return true
}
