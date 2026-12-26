//go:build testing && linux

package agent

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/henrygd/beszel/internal/entities/netperf"
	"github.com/stretchr/testify/require"
)

// fakeIperf is a server that notes its pid and ignores requests to stop.
func fakeIperf(t *testing.T, script string) (pidFile string) {
	dir := t.TempDir()
	pidFile = filepath.Join(dir, "pid")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "iperf3"), []byte("#!/bin/sh\ntrap '' TERM INT HUP\necho $$ >"+pidFile+"\n"+script+"\n"), 0o755))
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	t.Setenv("PERF_PORT", "0")
	return pidFile
}

func running(t *testing.T, pidFile string) bool {
	b, err := os.ReadFile(pidFile)
	require.NoError(t, err)
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	require.NoError(t, err)
	stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	return err == nil && !strings.Contains(string(stat), ") Z ")
}

const listens = "echo 'Server listening on 5201 (test #1)'\nexec sleep 300"

func TestPerfStopEndsIperf(t *testing.T) {
	pid := fakeIperf(t, listens)
	n := &netPerf{}
	res, err := n.Handle(netperf.Request{Op: netperf.Start})
	require.NoError(t, err)
	require.True(t, running(t, pid))
	_, err = n.Handle(netperf.Request{Op: netperf.Start})
	require.ErrorContains(t, err, "is running on this agent already")
	_, err = n.Handle(netperf.Request{Op: netperf.Stop, ID: res.ID})
	require.NoError(t, err)
	require.False(t, running(t, pid), "it is gone when stop returns")
	require.Nil(t, n.test)
}

func TestPerfIperfEndsByItself(t *testing.T) {
	fakeIperf(t, "echo 'Server listening on 5201'\nexec sleep 0.5")
	n := &netPerf{}
	_, err := n.Handle(netperf.Request{Op: netperf.Start})
	require.NoError(t, err)
	require.Eventually(t, func() bool { n.mu.Lock(); defer n.mu.Unlock(); return n.test == nil }, 5*time.Second, 50*time.Millisecond)
}

func TestPerfNeverReady(t *testing.T) {
	pid := fakeIperf(t, "echo starting\nexec sleep 300")
	n := &netPerf{}
	_, err := n.Handle(netperf.Request{Op: netperf.Start})
	require.ErrorContains(t, err, "doesn't get ready")
	require.False(t, running(t, pid))
	require.False(t, n.busy)
}

// the helper process is the agent, which is killed without a chance to clean up
func TestPerfAgentKilled(t *testing.T) {
	if os.Getenv("PERF_HELPER") == "1" {
		ctx, cancel := context.WithCancel(context.Background())
		_, _, err := runIperf(ctx, cancel, findIperf())
		println("started", err == nil)
		time.Sleep(time.Minute)
		return
	}
	pid := fakeIperf(t, listens)
	cmd := exec.Command(os.Args[0], "-test.run=^TestPerfAgentKilled$")
	cmd.Env = append(os.Environ(), "PERF_HELPER=1")
	out, err := cmd.StderrPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start())
	line, _ := bufio.NewReader(out).ReadString('\n')
	require.Equal(t, "started true\n", line)
	time.Sleep(300 * time.Millisecond) // it goes on while the agent does
	require.True(t, running(t, pid))
	require.NoError(t, cmd.Process.Signal(syscall.SIGKILL))
	_ = cmd.Wait()
	require.Eventually(t, func() bool { return !running(t, pid) }, 3*time.Second, 20*time.Millisecond)
}
