package nodeevents

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/types"
	"github.com/henrygd/beszel/internal/entities/snmp"
	"github.com/henrygd/beszel/internal/hub/features"
)

// summaryHour is when the daily summary is due, in the hub's local time.
const summaryHour = 7

// RunSummaries writes each agent's daily summary from 07:00, or when the hub starts later.
func RunSummaries(app core.App, stop <-chan struct{}) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case now := <-t.C:
			Summaries(app, now)
		}
	}
}

// Summaries writes the summaries that are due.
func Summaries(app core.App, now time.Time) {
	if now.Hour() < summaryHour || (!features.On(features.SNMP) && !features.On(features.Nodes)) {
		return
	}
	var systems []struct {
		Id   string `db:"id"`
		Name string `db:"name"`
	}
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).UnixMilli()
	_ = app.DB().Select("id", "name").From("systems").
		Where(dbx.NewExp("id NOT IN (SELECT system FROM node_events WHERE kind = {:k} AND at >= {:m})", dbx.Params{"k": Summary, "m": midnight})).
		All(&systems)
	for _, s := range systems {
		if text := summary(app, s.Id, now); text != "" {
			Save(app, Event{s.Id, Summary, "", s.Name, text})
		}
	}
}

func summary(app core.App, systemId string, now time.Time) string {
	since := now.Add(-24 * time.Hour)
	var rows []struct {
		Kind string `db:"kind"`
		N    int    `db:"n"`
	}
	_ = app.DB().Select("kind", "COUNT(*) AS n").From(collection).
		Where(dbx.NewExp("system = {:s} AND at >= {:t}", dbx.Params{"s": systemId, "t": since.UnixMilli()})).GroupBy("kind").All(&rows)
	count := map[string]int{}
	for _, r := range rows {
		count[r.Kind] = r.N
	}
	var devices, nodes, fresh int
	_ = app.DB().NewQuery("SELECT COUNT(*) FROM snmp_nodes WHERE system = {:s}").Bind(dbx.Params{"s": systemId}).Row(&devices)
	_ = app.DB().NewQuery("SELECT COUNT(*), COALESCE(SUM(first_seen >= {:t}), 0) FROM network_nodes WHERE system = {:s}").
		Bind(dbx.Params{"s": systemId, "t": since.UnixMilli()}).Row(&nodes, &fresh)
	if devices == 0 && nodes == 0 {
		return "" // an agent without network gear has nothing to sum up
	}
	parts := []string{plural(count[Reboot], "reboot"), plural(count[Down], "outage")}
	if count[PortDown] > 0 {
		parts = append(parts, plural(count[PortDown], "link failure"))
	}
	if fresh < nodes { // else the table was only just filled
		parts = append(parts, plural(fresh, "new node"))
	}
	if count[Conflict] > 0 {
		parts = append(parts, plural(count[Conflict], "IP conflict"))
	}
	if name, bps := busiest(app, systemId, since); name != "" {
		parts = append(parts, fmt.Sprintf("busiest device %s with %s in on average", name, bits(bps)))
	}
	return "last 24 hours: " + strings.Join(parts, ", ")
}

// busiest is the device with the highest average incoming traffic, in bytes per second.
func busiest(app core.App, systemId string, since time.Time) (string, uint64) {
	var rows []string
	_ = app.DB().Select("stats").From("snmp_stats").
		Where(dbx.NewExp("system = {:s} AND type = '20m' AND created >= {:t}", dbx.Params{"s": systemId, "t": since.UTC().Format(types.DefaultDateLayout)})).
		OrderBy("created").Column(&rows)
	type sum struct {
		name string
		in   uint64
	}
	sums := map[string]*sum{}
	for _, raw := range rows {
		var stats []snmp.Stats
		if json.Unmarshal([]byte(raw), &stats) != nil {
			continue
		}
		for _, s := range stats {
			if sums[s.ID] == nil {
				sums[s.ID] = &sum{}
			}
			sums[s.ID].name = s.Name
			sums[s.ID].in += s.NetIO[0]
		}
	}
	var best *sum
	for _, s := range sums {
		if s.in > 0 && (best == nil || s.in > best.in || (s.in == best.in && s.name < best.name)) {
			best = s
		}
	}
	if best == nil {
		return "", 0
	}
	return best.name, best.in / uint64(len(rows))
}

func plural(n int, unit string) string {
	switch n {
	case 0:
		return "no " + unit + "s"
	case 1:
		return "1 " + unit
	}
	return fmt.Sprintf("%d %ss", n, unit)
}
