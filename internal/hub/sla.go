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
	Cnt int64 `db:"cnt"`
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
	// Judge uptime at probe-cycle resolution: a grid slot must be at least one probe
	// interval wide so every healthy slot holds a full set of probes. On the "hour" view
	// the 1-minute tier is finer than the probe interval, so a 1-minute grid would put
	// each monitor's probe in a different slot and normalise badly (false gaps); widening
	// the slot to the probe interval fixes that.
	gridW := tierW
	if probeMs > gridW {
		gridW = probeMs
	}
	// bridge a single slot of cadence jitter (a probe landing just over a slot boundary);
	// a longer gap is real downtime. maxGap also seeds the leading edge.
	maxGap := probeMs + probeMs/2 // 1.5× the probe interval
	gapSlots := maxGap / gridW
	// Rolled-up tiers (not the 1-minute base) are written on a timer, so don't judge the
	// most recent slot as down before its rollup has had time to be written.
	rollupLagMs := int64(0)
	if statType != "1m" {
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

	// records-per-slot plus success/total, across the group's monitors, within the period
	var slots []slaSlot
	_ = h.DB().NewQuery(`
		SELECT s.created/{:w} AS idx, COUNT(*) AS cnt, SUM(s.success_count) AS sc, SUM(s.total_count) AS tc
		FROM network_monitor_stats s
		JOIN network_monitors m ON m.id = s.monitor
		JOIN network_monitor_groups g ON g.id = m.` + "`group`" + `
		WHERE lower(g.name) LIKE {:name} AND s.type = {:t} AND s.created >= {:since}
		GROUP BY s.created/{:w} ORDER BY s.created/{:w}
	`).Bind(dbx.Params{"name": slaGroupMatch, "t": statType, "since": sinceMs, "w": gridW}).All(&slots)
	if len(slots) == 0 {
		return slaPeriod{} // no data in the period → SLA unknown (nil)
	}

	// how many monitors actually reported in the period (so a slot's "expected" record
	// count tracks the probes that really run, not the raw group size)
	var reporting int64
	_ = h.DB().NewQuery(`
		SELECT COUNT(DISTINCT s.monitor)
		FROM network_monitor_stats s
		JOIN network_monitors m ON m.id = s.monitor
		JOIN network_monitor_groups g ON g.id = m.` + "`group`" + `
		WHERE lower(g.name) LIKE {:name} AND s.type = {:t} AND s.created >= {:since}
	`).Bind(dbx.Params{"name": slaGroupMatch, "t": statType, "since": sinceMs}).Row(&reporting)
	if reporting < 1 {
		reporting = 1
	}
	// A slot is judged by how much of it was actually probed, deterministically: a healthy
	// slot holds (slot width / probe interval) probe cycles for each reporting monitor, so
	// expectedRecords = cycles × monitors. coverage = records present / expected (≤1), and
	// uptime = coverage × success rate — counting both loss (ran, failed) and downtime
	// (didn't run). This avoids the instability of judging against the busiest slot, which
	// made staggered probes read as a false gap.
	cyclesPerSlot := gridW / probeMs
	if cyclesPerSlot < 1 {
		cyclesPerSlot = 1
	}
	expectedRecords := float64(cyclesPerSlot * reporting)
	if expectedRecords < 1 {
		expectedRecords = 1
	}
	data := make(map[int64]slaSlot, len(slots))
	var totSC, totTC int64
	for _, s := range slots {
		data[s.Idx] = s
		totSC += s.SC
		totTC += s.TC
	}
	slotUptime := func(s slaSlot) float64 {
		cov := float64(s.Cnt) / expectedRecords
		if cov > 1 {
			cov = 1
		}
		loss := 1.0
		if s.TC > 0 {
			loss = float64(s.SC) / float64(s.TC)
		}
		return cov * loss * 100
	}

	// seed the bridge with the last slot just before the period, so the leading edge isn't
	// marked down between the period start and the first probe of the period
	lastUp := -1.0
	lastDataIdx := int64(-1) << 61
	var seed slaSlot
	seedErr := h.DB().NewQuery(`
		SELECT s.created/{:w} AS idx, COUNT(*) AS cnt, SUM(s.success_count) AS sc, SUM(s.total_count) AS tc
		FROM network_monitor_stats s
		JOIN network_monitors m ON m.id = s.monitor
		JOIN network_monitor_groups g ON g.id = m.` + "`group`" + `
		WHERE lower(g.name) LIKE {:name} AND s.type = {:t} AND s.created < {:since} AND s.created >= {:floor}
		GROUP BY s.created/{:w} ORDER BY s.created/{:w} DESC LIMIT 1
	`).Bind(dbx.Params{"name": slaGroupMatch, "t": statType, "since": sinceMs, "floor": sinceMs - maxGap, "w": gridW}).One(&seed)
	if seedErr == nil && seed.TC > 0 {
		lastUp = slotUptime(seed)
		lastDataIdx = seed.Idx
	}

	startIdx := windowStartMs / gridW
	lastIdx := (nowMs-rollupLagMs)/gridW - 1 // exclude the in-progress slot (and rollup lag)
	if lastIdx < startIdx {
		return slaPeriod{}
	}

	var sumUp float64
	var count int64
	series := make([]float64, 0, lastIdx-startIdx+1)
	for idx := startIdx; idx <= lastIdx; idx++ {
		var up float64
		if s, ok := data[idx]; ok {
			up = slotUptime(s)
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
	// upsample a short series (e.g. the hour's few probe-cycle slots) so the equaliser
	// stays visually dense and consistent with the day/month rows
	if n := len(series); n > 0 && n < bars/2 {
		rep := bars / n
		up := make([]float64, 0, n*rep)
		for _, v := range series {
			for i := 0; i < rep; i++ {
				up = append(up, v)
			}
		}
		series = up
	}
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
