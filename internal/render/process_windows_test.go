package render

import (
	"syscall"
	"testing"
)

// processEnded returns a probe that asks the system whether the running
// process pid has ended. os.Process cannot tell here: on Windows its Signal
// only supports Kill. The handle, opened while the process runs, keeps the
// PID from being reused.
func processEnded(t *testing.T, pid int) func() bool {
	t.Helper()
	handle, err := syscall.OpenProcess(syscall.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		t.Fatalf("open browser process: %v", err)
	}
	t.Cleanup(func() { _ = syscall.CloseHandle(handle) })
	return func() bool {
		event, err := syscall.WaitForSingleObject(handle, 0)
		return err == nil && event == syscall.WAIT_OBJECT_0
	}
}
