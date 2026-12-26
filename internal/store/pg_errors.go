package store

import "errors"

// IsRetryableTxError reports whether err is a PostgreSQL deadlock (40P01) or
// serialization failure (40001) that may succeed when the whole transaction is
// retried.
func IsRetryableTxError(err error) bool {
	if err == nil {
		return false
	}
	var state interface{ SQLState() string }
	if !errors.As(err, &state) {
		return false
	}
	code := state.SQLState()
	return code == "40P01" || code == "40001"
}
