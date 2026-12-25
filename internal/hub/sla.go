package hub

import (
	"math"
	"net/http"
	"slices"
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

// SLA stats (fork addition): uptime worked out inversely from the packet loss of the
// network monitors in the "Internet probes" group: 0% loss is 100% uptime.
//
// Every period is a rolling window that ends slaDelay (one probe interval) ago, so it only
// covers time that has been measured. Each monitor's results are laid out on a timeline:
//
//   - A probe's result holds until the next probe. Probes up to two intervals apart are
//     normal (jitter, or the stagger after an agent restart); in a longer gap the result
//     holds for one interval and the rest is downtime, because an agent that is off writes
//     nothing at all.
//   - Raw probe records are kept for a day. Before the oldest of them the rollups are used,
//     finest first. A rollup covers the span that ends when it was written; it counts at its
//     success rate, less any probes missing from the number its interval should give.
//   - Time before a monitor was added is unknown, not downtime, also where a rollup covers it.
//
// The SLA of a site (a system) is the average over time and over its monitors.

// slaGroupMatch matches the Internet-probes group by name (the seeded default is
// "Internet Probe"; the operator may have named it "Internet Probes").
const slaGroupMatch = "internet prob%"

const (
	defaultProbeMs = 600_000 // monitor interval (10 min) if none is set
	slaSlackMs     = 90_000  // results reach the hub up to a minute after the probe
	slaBars        = 48      // equaliser columns, the number the widget draws
)

type slaPeriod struct {
	SLA     *float64  `json:"sla"` // uptime %, nil when there is no data yet
	Loss    *float64  `json:"loss"`
	Total   int64     `json:"total"`   // probes recorded in the period
	Success int64     `json:"success"` // successful probes recorded
	Series  []float64 `json:"series"`  // uptime % of equal parts of the period, oldest→newest
}

// slaTiers are the rollups from fine to coarse, with the span one record covers.
var slaTiers = []struct {
	name string
	span int64
}{
	{"20m", 20 * 60_000},
	{"120m", 120 * 60_000},
	{"480m", 480 * 60_000},
}

type slaStat struct {
	Monitor string `db:"monitor"`
	Type    string `db:"type"`
	Created int64  `db:"created"`
	SC      int64  `db:"sc"`
	TC      int64  `db:"tc"`
}

// slaSeg is a stretch of time with a known uptime (0..1). Time in no segment is downtime.
type slaSeg struct {
	from, to int64
	up       float64
}

func (s slaStat) rate() float64 {
	if s.TC <= 0 {
		return 0
	}
	return math.Min(1, float64(s.SC)/float64(s.TC))
}

// slaTimeline turns one monitor's records (oldest first) into non-overlapping segments, and
// returns the start of the time they can speak for.
func slaTimeline(stats []slaStat, intervalMs, created, nowMs int64) (segs []slaSeg, start int64) {
	if intervalMs <= 0 {
		intervalMs = defaultProbeMs
	}
	byType := map[string][]slaStat{}
	for _, s := range stats {
		if s.TC > 0 {
			byType[s.Type] = append(byType[s.Type], s)
		}
	}
	until := nowMs // finer data has been used from here on
	if raw := byType["1m"]; len(raw) > 0 {
		until = raw[0].Created
		for i, p := range raw {
			next := nowMs
			if i+1 < len(raw) {
				next = raw[i+1].Created
			}
			to := next
			if next-p.Created > 2*intervalMs+slaSlackMs {
				to = p.Created + intervalMs
			}
			segs = append(segs, slaSeg{p.Created, to, p.rate()})
		}
	}
	for _, tier := range slaTiers {
		recs := byType[tier.name]
		if len(recs) == 0 || recs[0].Created-tier.span >= until {
			continue
		}
		prevTo := int64(math.MinInt64)
		for _, r := range recs {
			// the first ones of a new monitor reach back to before it was there
			begin := max(r.Created-tier.span, created)
			from, to := max(begin, prevTo), min(r.Created, until)
			prevTo = r.Created
			if from >= to {
				continue
			}
			up := r.rate()
			expected := math.Max(1, float64(r.Created-begin)/float64(intervalMs))
			// one probe either way is timing, not downtime
			if tc := float64(r.TC); tc < expected-1 {
				up *= tc / expected
			}
			segs = append(segs, slaSeg{from, to, up})
		}
		until = max(recs[0].Created-tier.span, created)
	}
	return segs, until
}

// slaFill adds the up-time of segs within [from, to) to n equal bins (in ms).
func slaFill(bins []float64, segs []slaSeg, from, to int64) {
	w := float64(to-from) / float64(len(bins))
	for _, s := range segs {
		a, b := float64(max(s.from, from)-from), float64(min(s.to, to)-from)
		for i := int(a / w); a < b && i < len(bins); i++ {
			lo, hi := math.Max(a, float64(i)*w), math.Min(b, float64(i+1)*w)
			if hi > lo {
				bins[i] += (hi - lo) * s.up
			}
		}
	}
}

type slaMonitor struct {
	interval int64 // ms
	stats    []slaStat
	created  int64 // when it was added, unix ms
}

// slaCompute averages the monitors' uptime over [from, to).
func slaCompute(monitors []slaMonitor, from, to, nowMs int64) slaPeriod {
	up := make([]float64, slaBars)
	known := make([]float64, slaBars)
	var out slaPeriod
	for _, m := range monitors {
		segs, start := slaTimeline(m.stats, m.interval, m.created, nowMs)
		if len(segs) == 0 || start >= to {
			continue // never reported in this period: unknown rather than down
		}
		slaFill(up, segs, from, to)
		// time before the first record is unknown, everything after it counts
		slaFill(known, []slaSeg{{max(start, from), to, 1}}, from, to)
		for _, s := range m.stats {
			if s.Type == "1m" && s.Created >= from && s.Created < to {
				out.Total += s.TC
				out.Success += s.SC
			}
		}
	}
	var sumUp, sumKnown float64
	for i := range up {
		if known[i] <= 0 {
			continue
		}
		sumUp += up[i]
		sumKnown += known[i]
		out.Series = append(out.Series, math.Min(100, up[i]/known[i]*100))
	}
	if sumKnown <= 0 {
		return slaPeriod{}
	}
	sla := math.Min(100, sumUp/sumKnown*100)
	loss := 100 - sla
	out.SLA, out.Loss = &sla, &loss
	return out
}

type slaSite struct {
	System   string    `json:"system"`
	Name     string    `json:"name"`
	Monitors int       `json:"monitors"`
	Hour     slaPeriod `json:"hour"`
	Day      slaPeriod `json:"day"`
	Month    slaPeriod `json:"month"`
}

// slaSites works out the SLA of every system with internet probes, the oldest first. Each
// agent is taken to be at a site with an internet line of its own. A paused system doesn't
// probe, so it has none.
func slaSites(app core.App, now int64) ([]slaSite, error) {
	const from = ` FROM network_monitors m JOIN network_monitor_groups g ON g.id = m.[[group]]
		JOIN systems y ON y.id = m.system AND y.status != 'paused' `
	const where = " WHERE m.enabled AND lower(g.name) LIKE {:name} "
	name := dbx.Params{"name": slaGroupMatch}
	var mons []struct {
		Id       string `db:"id"`
		System   string `db:"system"`
		Name     string `db:"name"`
		Interval int64  `db:"interval"`
		Created  int64  `db:"created"`
	}
	if err := app.DB().NewQuery("SELECT m.id, m.system, y.name, m.interval, COALESCE(CAST(strftime('%s', substr(m.created, 1, 19)) AS INTEGER), 0) * 1000 AS created" +
		from + where + "ORDER BY y.created, y.id, m.id").Bind(name).All(&mons); err != nil {
		return nil, err
	}
	var stats []slaStat
	if err := app.DB().NewQuery("SELECT s.monitor, s.type, s.created, s.success_count AS sc, s.total_count AS tc" + from +
		"JOIN network_monitor_stats s ON s.monitor = m.id" + where + "AND s.type IN ('1m', '20m', '120m', '480m') ORDER BY s.created").Bind(name).All(&stats); err != nil {
		return nil, err
	}
	byMonitor := map[string][]slaStat{}
	for _, s := range stats {
		byMonitor[s.Monitor] = append(byMonitor[s.Monitor], s)
	}
	sites := []slaSite{}
	for i := 0; i < len(mons); {
		site := slaSite{System: mons[i].System, Name: mons[i].Name}
		var monitors []slaMonitor
		delay := int64(0)
		for ; i < len(mons) && mons[i].System == site.System; i++ {
			m := mons[i]
			iv := m.Interval * 1000
			if iv <= 0 {
				iv = defaultProbeMs
			}
			delay = max(delay, iv)
			monitors = append(monitors, slaMonitor{iv, byMonitor[m.Id], m.Created})
		}
		// stay one probe interval behind, so the newest stretch has been measured
		to := now - min(delay, time.Hour.Milliseconds())
		site.Monitors = len(monitors)
		site.Hour = slaCompute(monitors, to-time.Hour.Milliseconds(), to, now)
		site.Day = slaCompute(monitors, to-24*time.Hour.Milliseconds(), to, now)
		// rollups are kept for 30 days: end the window there rather than an interval past it
		site.Month = slaCompute(monitors, now-30*24*time.Hour.Milliseconds(), to, now)
		sites = append(sites, site)
	}
	return sites, nil
}

// slaRoute answers GET /api/beszel/sla with the SLA of the last hour, 24 hours and 30 days
// of each site the user can see.
func (h *Hub) slaRoute(e *core.RequestEvent) error {
	sites, err := slaSites(h, time.Now().UnixMilli())
	if err != nil {
		return e.InternalServerError("", err)
	}
	mine := h.ownSystems(e.Auth)
	sites = slices.DeleteFunc(sites, func(s slaSite) bool { return !mine(s.System) })
	return e.JSON(http.StatusOK, map[string]any{"sites": sites})
}
