//go:build linux

package agent

import (
	"os/exec"
	"runtime"
	"syscall"
)

// startTied starts a program that the kernel kills when the agent ends, however that happens,
// and returns a channel that is closed once the program is gone.
func startTied(cmd *exec.Cmd) (<-chan struct{}, error) {
	started, gone := make(chan error, 1), make(chan struct{})
	go func() {
		// the kernel goes by the thread that started it, so that has to stay
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
		err := cmd.Start()
		started <- err
		if err == nil {
			_ = cmd.Wait()
			close(gone)
		}
	}()
	return gone, <-started
}
