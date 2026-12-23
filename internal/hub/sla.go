package hub

import (
	"net/http"
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

// SLA stats (fork addition): uptime worked out inversely from the packet loss of the
// network monitors in the "Internet probes" group — 0% loss is 100% uptime. Each period
// reads the network_monitor_stats rollup whose retention matches it (1m kept 1 hour, 20m
// kept 1 day, 480m kept 30 days), and sums successful vs total probes across the group's
// monitors, so SLA = successful / total.

// slaGroupMatch matches the Internet-probes group by name (the seeded default is
// "Internet Probe"; the operator may have named it "Internet Probes").
const slaGroupMatch = "internet prob%"

type slaPeriod struct {
	SLA     *float64  `json:"sla"` // uptime %, nil when there is no data yet
	Loss    *float64  `json:"loss"`
	Total   int64     `json:"total"`   // total probes in the period
	Success int64     `json:"success"` // successful probes
	Series  []float64 `json:"series"`  // per-bucket uptime %, oldest→newest (for the equaliser)
}

// slaBucketMs is the rollup-bucket width in milliseconds for each stat type, used to
// group the per-bucket series for the equaliser bars.
var slaBucketMs = map[string]int64{
	"1m":   60_000,
	"10m":  600_000,
	"20m":  1_200_000,
	"120m": 7_200_000,
	"480m": 28_800_000,
}

// slaSeries returns the per-bucket uptime % for the group over one rollup type since a
// start time (unix ms), oldest first, at most `limit` buckets.
func (h *Hub) slaSeries(statType string, since int64, limit int) []float64 {
	w := slaBucketMs[statType]
	if w == 0 {
		return nil
	}
	var rows []struct {
		TC int64 `db:"tc"`
		SC int64 `db:"sc"`
	}
	err := h.DB().NewQuery(`
		SELECT COALESCE(SUM(s.total_count), 0) AS tc, COALESCE(SUM(s.success_count), 0) AS sc
		FROM network_monitor_stats s
		JOIN network_monitors m ON m.id = s.monitor
		JOIN network_monitor_groups g ON g.id = m.` + "`group`" + `
		WHERE lower(g.name) LIKE {:name} AND s.type = {:t} AND s.created >= {:since}
		GROUP BY s.created / {:w}
		ORDER BY s.created / {:w} DESC
		LIMIT {:lim}
	`).Bind(dbx.Params{"name": slaGroupMatch, "t": statType, "since": since, "w": w, "lim": limit}).All(&rows)
	if err != nil || len(rows) == 0 {
		return nil
	}
	// rows are newest-first; reverse into chronological order
	out := make([]float64, len(rows))
	for i, r := range rows {
		up := 100.0
		if r.TC > 0 {
			up = float64(r.SC) / float64(r.TC) * 100
		}
		out[len(rows)-1-i] = up
	}
	return out
}

// slaFor sums probes for the group over one rollup type since a start time (unix ms).
func (h *Hub) slaFor(statType string, since int64) slaPeriod {
	var r struct {
		TC int64 `db:"tc"`
		SC int64 `db:"sc"`
	}
	err := h.DB().NewQuery(`
		SELECT COALESCE(SUM(s.total_count), 0) AS tc, COALESCE(SUM(s.success_count), 0) AS sc
		FROM network_monitor_stats s
		JOIN network_monitors m ON m.id = s.monitor
		JOIN network_monitor_groups g ON g.id = m.` + "`group`" + `
		WHERE lower(g.name) LIKE {:name} AND s.type = {:t} AND s.created >= {:since}
	`).Bind(dbx.Params{"name": slaGroupMatch, "t": statType, "since": since}).One(&r)
	p := slaPeriod{Total: r.TC, Success: r.SC}
	if err != nil || r.TC == 0 {
		return p
	}
	sla := float64(r.SC) / float64(r.TC) * 100
	loss := 100 - sla
	p.SLA, p.Loss = &sla, &loss
	return p
}

// slaForWithSeries adds the per-bucket equaliser series to slaFor.
func (h *Hub) slaForWithSeries(statType string, since int64, bars int) slaPeriod {
	p := h.slaFor(statType, since)
	p.Series = h.slaSeries(statType, since, bars)
	return p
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
		"hour":     h.slaForWithSeries("1m", hourStart.UnixMilli(), 60),
		"day":      h.slaForWithSeries("20m", dayStart.UnixMilli(), 72),
		"month":    h.slaForWithSeries("480m", monthStart.UnixMilli(), 90),
	})
}
