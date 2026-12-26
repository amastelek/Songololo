//go:build !linux && !windows

package agent

import "os/exec"

// startTied starts a program and returns a channel that is closed once it is gone.
func startTied(cmd *exec.Cmd) (<-chan struct{}, error) {
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	gone := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(gone)
	}()
	return gone, nil
}
