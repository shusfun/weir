//go:build windows

package gate

import (
	"errors"
	"os"
)

// Windows 没有 SIGHUP：热重载不可用，托管方改为重启。
func signalShaperReload(*os.Process) error { return errors.New("hot reload unsupported on windows") }

func shaperReloadSignals() (<-chan os.Signal, func()) { return nil, func() {} }
