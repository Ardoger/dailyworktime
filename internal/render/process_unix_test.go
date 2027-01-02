//go:build !windows

package render

import (
	"errors"
	"syscall"
	"testing"
)

// processEnded returns a probe that asks the system whether the running
// process pid has ended and has been waited for (a zombie still exists).
func processEnded(t *testing.T, pid int) func() bool {
	t.Helper()
	if err := syscall.Kill(pid, 0); err != nil {
		t.Fatalf("probe browser process: %v", err)
	}
	return func() bool { return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) }
}
