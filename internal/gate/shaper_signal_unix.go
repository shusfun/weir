//go:build !windows

package gate

import (
	"os"
	"os/signal"
	"syscall"
)

func signalShaperReload(p *os.Process) error { return p.Signal(syscall.SIGHUP) }

func shaperReloadSignals() (<-chan os.Signal, func()) {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGHUP)
	return ch, func() { signal.Stop(ch) }
}
