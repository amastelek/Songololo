//go:build testing

package agent

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/henrygd/beszel/internal/entities/netping"
	"github.com/stretchr/testify/require"
)

func TestNetPing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := newNetPinger()
		n.resolve = func(context.Context, string) (string, error) { return "10.0.0.1", nil }
		var sent atomic.Int32
		n.ping = func(ctx context.Context, ip string) (int64, error) {
			if sent.Add(1) == 3 {
				<-ctx.Done() // lost
				return -1, ctx.Err()
			}
			time.Sleep(10 * time.Millisecond)
			return 10_000, nil
		}
		_, err := n.Handle(netping.Request{Op: netping.Start, Target: "--help"})
		require.Error(t, err)
		run, err := n.Handle(netping.Request{Op: netping.Start, Target: "sw1"})
		require.NoError(t, err)
		require.True(t, run.Running)
		state := func(op string, since int) netping.Response {
			r, err := n.Handle(netping.Request{Op: op, ID: run.ID, Since: since})
			require.NoError(t, err)
			return r
		}
		time.Sleep(3500 * time.Millisecond) // the third is still out, and holds up the fourth
		require.Equal(t, []int32{10_000, 10_000}, state(netping.State, 0).Results)
		time.Sleep(time.Second)
		require.Equal(t, []int32{-1, 10_000, 10_000}, state(netping.State, 2).Results)
		require.False(t, state(netping.Stop, 5).Running)
		time.Sleep(5 * time.Second)
		require.Empty(t, state(netping.State, 5).Results)
		require.True(t, func() bool { r, _ := n.Handle(netping.Request{Op: netping.State, ID: "x"}); return r.Gone }())

		// a thousand, and not one more
		run, err = n.Handle(netping.Request{Op: netping.Start, Target: "sw1"})
		require.NoError(t, err)
		got := 0
		for range 2000 {
			time.Sleep(time.Second)
			r := state(netping.State, got)
			got += len(r.Results)
			if !r.Running {
				break
			}
		}
		require.Equal(t, netping.Max, got)

		// nobody looks
		sent.Store(10)
		_, err = n.Handle(netping.Request{Op: netping.Start, Target: "sw1"})
		require.NoError(t, err)
		time.Sleep(time.Hour)
		require.InDelta(t, 160, sent.Load(), 3)

		n.resolve = func(context.Context, string) (string, error) { return "", errors.New("no such host") }
		_, err = n.Handle(netping.Request{Op: netping.Start, Target: "sw1"})
		require.ErrorContains(t, err, "no such host")
	})
}
