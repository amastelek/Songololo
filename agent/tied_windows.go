//go:build windows

package agent

import (
	"log/slog"
	"os/exec"
	"unsafe"

	"golang.org/x/sys/windows"
)

// startTied starts a program that Windows ends together with the agent, however that happens:
// it is in a job that is closed with the agent's last handle to it. The channel is closed once
// the program is gone.
func startTied(cmd *exec.Cmd) (<-chan struct{}, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err == nil {
		var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
		info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
		if _, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
			_ = windows.CloseHandle(job)
			job = 0
		}
	}
	if err := cmd.Start(); err != nil {
		if job != 0 {
			_ = windows.CloseHandle(job)
		}
		return nil, err
	}
	if err == nil {
		var p windows.Handle
		if p, err = windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid)); err == nil {
			err = windows.AssignProcessToJobObject(job, p)
			_ = windows.CloseHandle(p)
		}
	}
	if err != nil {
		slog.Warn("iperf3 isn't tied to the agent", "err", err)
	}
	gone := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		if job != 0 {
			_ = windows.CloseHandle(job)
		}
		close(gone)
	}()
	return gone, nil
}
