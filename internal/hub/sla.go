package hub

import (
	"net/http"
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

// SLA stats (fork addition): uptime worked out inversely from the packet loss of the
// network monitors in the "Internet probes" group — 0% loss is 100% uptime.
//
// The SLA is time-weighted, not just a sum of recorded probes: the hub writes a stats
// record only when a probe result arrives, so while the monitoring agent is switched off
// nothing is written at all. Treating only the recorded probes would make an outage that
// takes the agent down *improve* the SLA. Instead each period is walked as a grid of time
// slots: a slot with data counts at its success rate, and a slot with no data (and no
// recent data to bridge a normal gap) counts as 100% loss — so downtime where the agent or
// its host was off is correctly counted against uptime.

// slaGroupMatch matches the Internet-probes group by name (the seeded default is
// "Internet Probe"; the operator may have named it "Internet Probes").
const slaGroupMatch = "internet prob%"

type slaPeriod struct {
	SLA     *float64  `json:"sla"` // uptime %, nil when there is no data yet
	Loss    *float64  `json:"loss"`
	Total   int64     `json:"total"`   // total probes recorded in the period
	Success int64     `json:"success"` // successful probes recorded
	Series  []float64 `json:"series"`  // per-slot uptime %, oldest→newest (for the equaliser)
}

// slaBucketMs is the grid-slot width in milliseconds for each stat type.
var slaBucketMs = map[string]int64{
	"1m":   60_000,
	"10m":  600_000,
	"20m":  1_200_000,
	"120m": 7_200_000,
	"480m": 28_800_000,
}

const defaultProbeMs = 600_000 // default monitor interval (10 min) if none is set

type slaSlot struct {
	Idx int64 `db:"idx"`
	SC  int64 `db:"sc"`
	TC  int64 `db:"tc"`
}

// slaCompute builds the time-weighted SLA for one rollup tier over [periodStart, now].
func (h *Hub) slaCompute(statType string, periodStart, now time.Time, bars int) slaPeriod {
	tierW := slaBucketMs[statType]
	if tierW == 0 {
		return slaPeriod{}
	}
	sinceMs := periodStart.UnixMilli()
	nowMs := now.UnixMilli()

	// probe cadence: the longest monitor interval in the group (so every slot of that
	// width should contain at least one probe when healthy); default 10 minutes
	var intervalSec int64
	_ = h.DB().NewQuery(`
		SELECT COALESCE(MAX(m.interval), 0) FROM network_monitors m
		JOIN network_monitor_groups g ON g.id = m.` + "`group`" + `
		WHERE lower(g.name) LIKE {:name}
	`).Bind(dbx.Params{"name": slaGroupMatch}).Row(&intervalSec)
	probeMs := intervalSec * 1000
	if probeMs <= 0 {
		probeMs = defaultProbeMs
	}
	// Bridge only a normal probe-cadence gap (jitter/arrival spread), sized to the probe
	// interval — NOT the slot width. On the finest tier (slots narrower than the probe
	// interval) this bridges the empty minutes between probes; on coarser tiers every
	// healthy slot already holds a probe, so nothing is bridged and any missing slot is
	// downtime. maxGap also seeds the leading edge.
	maxGap := probeMs + probeMs/2 // 1.5× the probe interval
	gapSlots := maxGap / tierW
	// Coarser tiers are rolled up on a timer (~10 min), so don't judge the most recent
	// slot(s) as down before their rollup has had time to be written.
	rollupLagMs := int64(0)
	if tierW >= probeMs {
		rollupLagMs = 15 * 60 * 1000
	}

	// don't count time before monitoring existed (new monitors shouldn't read as down)
	var groupStartMs int64
	_ = h.DB().NewQuery(`
		SELECT COALESCE(CAST(strftime('%s', substr(MIN(g.created), 1, 19)) AS INTEGER), 0) * 1000
		FROM network_monitor_groups g WHERE lower(g.name) LIKE {:name}
	`).Bind(dbx.Params{"name": slaGroupMatch}).Row(&groupStartMs)
	windowStartMs := sinceMs
	if groupStartMs > windowStartMs {
		windowStartMs = groupStartMs
	}

	// aggregated success/total per slot across the group's monitors, within the period
	var slots []slaSlot
	_ = h.DB().NewQuery(`
		SELECT s.created/{:w} AS idx, SUM(s.success_count) AS sc, SUM(s.total_count) AS tc
		FROM network_monitor_stats s
		JOIN network_monitors m ON m.id = s.monitor
		JOIN network_monitor_groups g ON g.id = m.` + "`group`" + `
		WHERE lower(g.name) LIKE {:name} AND s.type = {:t} AND s.created >= {:since}
		GROUP BY s.created/{:w} ORDER BY s.created/{:w}
	`).Bind(dbx.Params{"name": slaGroupMatch, "t": statType, "since": sinceMs, "w": tierW}).All(&slots)
	if len(slots) == 0 {
		return slaPeriod{} // no data in the period → SLA unknown (nil)
	}

	// A slot that holds *some* data isn't necessarily fully up: while the agent was off,
	// fewer probes ran, so the slot's total_count is lower. Judge each slot against the
	// full-complement probing of a healthy slot of this width (the largest total_count
	// seen), so partial downtime *inside* a wide slot counts — otherwise an outage shorter
	// than the slot (e.g. a few hours inside an 8-hour month slot) would read as 100%.
	// uptime = successful probes / expected probes, which counts both loss and downtime.
	data := make(map[int64]int64, len(slots)) // idx → success_count
	var totSC, totTC, expectedTC int64
	for _, s := range slots {
		data[s.Idx] = s.SC
		totSC += s.SC
		totTC += s.TC
		if s.TC > expectedTC {
			expectedTC = s.TC
		}
	}
	if expectedTC == 0 {
		return slaPeriod{}
	}
	slotUptime := func(sc int64) float64 {
		up := float64(sc) / float64(expectedTC) * 100
		if up > 100 {
			up = 100
		}
		return up
	}

	// seed the bridge with the last slot just before the period, so the leading edge isn't
	// marked down between the period start and the first probe of the period
	lastUp := -1.0
	lastDataIdx := int64(-1) << 61
	var seed slaSlot
	seedErr := h.DB().NewQuery(`
		SELECT s.created/{:w} AS idx, SUM(s.success_count) AS sc, SUM(s.total_count) AS tc
		FROM network_monitor_stats s
		JOIN network_monitors m ON m.id = s.monitor
		JOIN network_monitor_groups g ON g.id = m.` + "`group`" + `
		WHERE lower(g.name) LIKE {:name} AND s.type = {:t} AND s.created < {:since} AND s.created >= {:floor}
		GROUP BY s.created/{:w} ORDER BY s.created/{:w} DESC LIMIT 1
	`).Bind(dbx.Params{"name": slaGroupMatch, "t": statType, "since": sinceMs, "floor": sinceMs - maxGap, "w": tierW}).One(&seed)
	if seedErr == nil && seed.TC > 0 {
		lastUp = slotUptime(seed.SC)
		lastDataIdx = seed.Idx
	}

	startIdx := windowStartMs / tierW
	lastIdx := (nowMs-rollupLagMs)/tierW - 1 // exclude the in-progress slot (and rollup lag)
	if lastIdx < startIdx {
		return slaPeriod{}
	}

	var sumUp float64
	var count int64
	series := make([]float64, 0, lastIdx-startIdx+1)
	for idx := startIdx; idx <= lastIdx; idx++ {
		var up float64
		if sc, ok := data[idx]; ok {
			up = slotUptime(sc)
			lastUp = up
			lastDataIdx = idx
		} else if lastUp >= 0 && idx-lastDataIdx <= gapSlots {
			up = lastUp // bridge a normal-cadence gap
		} else {
			up = 0 // downtime
		}
		sumUp += up
		count++
		series = append(series, up)
	}
	if count == 0 {
		return slaPeriod{}
	}

	sla := sumUp / float64(count)
	loss := 100 - sla
	if len(series) > bars {
		series = series[len(series)-bars:]
	}
	return slaPeriod{SLA: &sla, Loss: &loss, Series: series, Total: totTC, Success: totSC}
}

// slaRoute answers GET /api/beszel/sla with the hour, day and month SLA.
func (h *Hub) slaRoute(e *core.RequestEvent) error {
	now := time.Now().UTC()
	hourStart := now.Truncate(time.Hour)
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)

	// how many monitors are in the group (so the UI can tell "no group" from "no data")
	var monitors int
	_ = h.DB().NewQuery(`
		SELECT COUNT(*) FROM network_monitors m
		JOIN network_monitor_groups g ON g.id = m.` + "`group`" + `
		WHERE lower(g.name) LIKE {:name}
	`).Bind(dbx.Params{"name": slaGroupMatch}).Row(&monitors)

	return e.JSON(http.StatusOK, map[string]any{
		"monitors": monitors,
		"hour":     h.slaCompute("1m", hourStart, now, 60),
		"day":      h.slaCompute("20m", dayStart, now, 72),
		"month":    h.slaCompute("480m", monthStart, now, 90),
	})
}
