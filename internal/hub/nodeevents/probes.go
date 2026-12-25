package nodeevents

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"github.com/henrygd/beszel/internal/entities/monitor"
)

// Probes reports network monitors (the internet probes) that stop and start answering.
type Probes struct {
	mu    sync.Mutex
	state map[string]*probe
}

type probe struct {
	device   bool // pings an SNMP device: its own events say when it is down
	camera   bool // told of only when it did answer before, and after two lost pings
	lost     int
	answered bool // a camera, at some time
	failing  bool
	since    int64
	flap     flap
}

func NewProbes() *Probes { return &Probes{state: map[string]*probe{}} }

// Results takes an agent's new probe results, by monitor id, inside the update transaction.
func (ps *Probes) Results(app core.App, systemId string, results map[string]monitor.Result) {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	now := time.Now().UnixMilli()
	cameras := map[string][]Event{}
	for id, r := range results {
		if r.TotalCount <= 0 {
			continue
		}
		p := ps.state[id]
		if p == nil {
			p = &probe{}
			// after a hub restart, go on from the last thing that was reported
			var last struct {
				Kind string `db:"kind"`
				At   int64  `db:"at"`
			}
			if app.DB().Select("kind", "at").From(collection).
				Where(dbx.And(dbx.HashExp{"device": id}, dbx.In("kind", ProbeDown, ProbeUp))).OrderBy("at DESC").Limit(1).One(&last) == nil && last.Kind == ProbeDown {
				p.failing, p.since = true, last.At
			}
			var n int
			_ = app.DB().NewQuery("SELECT COUNT(*) FROM snmp_devices WHERE LTRIM(ping, '-') = {:id}").Bind(dbx.Params{"id": id}).Row(&n)
			p.device = n > 0
			_ = app.DB().NewQuery("SELECT COUNT(*) FROM camera_pings WHERE LTRIM(ping, '-') = {:id}").Bind(dbx.Params{"id": id}).Row(&n)
			if p.camera = n > 0 && !p.device; p.camera && !p.failing {
				_ = app.DB().NewQuery("SELECT COUNT(*) FROM network_monitor_stats WHERE monitor = {:id} AND success_count > 0").Bind(dbx.Params{"id": id}).Row(&n)
				p.answered = n > 0
			}
			ps.state[id] = p
		}
		if p.device {
			continue
		}
		failing := r.SuccessCount == 0
		if p.camera {
			if !failing {
				p.answered, p.lost = true, 0
			} else if p.lost++; !p.failing && (!p.answered || p.lost < 2) {
				continue
			}
		}
		if failing == p.failing {
			continue
		}
		kind, text := ProbeDown, "probe gets no answer"
		if !failing {
			kind, text = ProbeUp, "probe is answered again after "+duration((now-p.since)/1000)
		}
		if p.camera {
			text = strings.Replace(strings.Replace(text, "probe gets no answer", "camera doesn't answer pings", 1), "probe is answered", "camera answers", 1)
		}
		p.failing, p.since = failing, now
		switch p.flap.change(now) {
		case flapUnstable:
			text = "probe keeps failing and recovering"
		case flapSilent:
			continue
		}
		var m struct {
			Name   string `db:"name"`
			Target string `db:"target"`
		}
		_ = app.DB().Select("name", "target").From("network_monitors").Where(dbx.HashExp{"id": id}).One(&m)
		name := m.Name
		if name == "" {
			name = m.Target
		} else if m.Target != "" && m.Target != name {
			text += " (" + m.Target + ")"
		}
		if p.camera {
			cameras[kind] = append(cameras[kind], Event{systemId, kind, id, name, text})
			continue
		}
		Save(app, Event{systemId, kind, id, name, text})
	}
	// a switch that fails takes many along: one event for them
	for kind, list := range cameras {
		if len(list) <= 3 {
			Save(app, list...)
			continue
		}
		text := "don't answer pings"
		if kind == ProbeUp {
			text = "answer pings again"
		}
		names := make([]string, 0, len(list))
		for _, e := range list {
			names = append(names, e.Name)
		}
		slices.Sort(names)
		if len(names) > 5 {
			names = append(names[:5], fmt.Sprintf("and %d more", len(list)-5))
		}
		Save(app, Event{systemId, kind, "", fmt.Sprintf("%d cameras", len(list)), text + ": " + strings.Join(names, ", ")})
	}
}
