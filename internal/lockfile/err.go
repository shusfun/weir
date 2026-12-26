package lockfile

import "errors"

// ErrBusy indicates the lock file is already held by another process or descriptor.
var ErrBusy = errors.New("lock busy")
