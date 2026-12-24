//go:build testing

package hub

import (
	"testing"

	"github.com/stretchr/testify/require"
)

const (
	tMin  = int64(60_000)
	tHour = 60 * tMin
	tNow  = int64(1_798_141_980_000) // 21:53 SAST
)

// probes makes raw records every 10 minutes from a to b minutes ago (a > b), with jitter.
func probes(a, b, phase int64, skip func(ago int64) bool, sc int64) (out []slaStat) {
	for ago, i := a-phase, int64(0); ago >= b; ago, i = ago-10, i+1 {
		if skip == nil || !skip(ago) {
			out = append(out, slaStat{Type: "1m", Created: tNow - ago*tMin + (i%3)*25_000, SC: sc, TC: 1})
		}
	}
	return
}

func compute(d int64, ms ...slaMonitor) slaPeriod {
	return slaCompute(ms, tNow-10*tMin-d, tNow-10*tMin, tNow)
}

func TestSLAHealthyIsFull(t *testing.T) {
	// staggered probes at any phase, and at any moment within the cycle, read 100%
	for phase := int64(0); phase < 10; phase++ {
		p := compute(tHour, slaMonitor{10 * tMin, probes(120, 0, phase, nil, 1)}, slaMonitor{10 * tMin, probes(120, 0, (phase+4)%10, nil, 1)})
		require.InDelta(t, 100, *p.SLA, 0.001, "phase %d", phase)
		require.Len(t, p.Series, slaBars)
	}
}

func TestSLARestartIsNotDowntime(t *testing.T) {
	p := compute(tHour, slaMonitor{10 * tMin, probes(120, 0, 0, func(ago int64) bool { return ago == 40 }, 1)})
	require.InDelta(t, 100, *p.SLA, 0.001)
}

func TestSLAOutages(t *testing.T) {
	// agent off: last probe 50 min ago, next 20 min ago: 20 of 60 minutes unmeasured
	off := func(ago int64) bool { return ago < 50 && ago > 20 }
	p := compute(tHour, slaMonitor{10 * tMin, probes(120, 0, 0, off, 1)})
	require.InDelta(t, 66.7, *p.SLA, 2)
	// agent still off: shows once two intervals have passed
	p = compute(tHour, slaMonitor{10 * tMin, probes(120, 40, 0, nil, 1)})
	require.InDelta(t, 66.7, *p.SLA, 2)
	// loss on one of two monitors
	p = compute(tHour, slaMonitor{10 * tMin, probes(120, 0, 0, nil, 1)}, slaMonitor{10 * tMin, probes(120, 0, 0, nil, 0)})
	require.InDelta(t, 50, *p.SLA, 0.001)
}

func TestSLARollups(t *testing.T) {
	var st []slaStat
	for i := int64(90); i >= 0; i-- { // 480m records; record 30 is half missing, 20 to 18 absent
		tc := int64(48) + i%2*-1
		if i == 30 {
			tc = 24
		}
		if i >= 18 && i <= 20 {
			continue
		}
		st = append(st, slaStat{Type: "480m", Created: tNow - i*8*tHour, SC: tc, TC: tc})
	}
	st = append(st, probes(1500, 0, 0, nil, 1)...)
	p := slaCompute([]slaMonitor{{10 * tMin, st}}, tNow-720*tHour, tNow-10*tMin, tNow)
	require.InDelta(t, 100*(90-3.5)/90, *p.SLA, 0.1)
	p = compute(24*tHour, slaMonitor{10 * tMin, st})
	require.InDelta(t, 100, *p.SLA, 0.001)
}

func TestSLAUnknown(t *testing.T) {
	require.Nil(t, compute(tHour, slaMonitor{10 * tMin, nil}).SLA)
	// a monitor added half an hour ago isn't down before that
	p := compute(tHour, slaMonitor{10 * tMin, probes(30, 0, 0, nil, 1)})
	require.InDelta(t, 100, *p.SLA, 0.001)
}
