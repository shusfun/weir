//go:build windows

package gate

import "os"

func signalTerminate(*os.Process) bool { return false }
