package nodeevents

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/henrygd/beszel/internal/entities/snmp"
)

const (
	// a port with this many errors in errorWindow, spread over several polls, is reported
	errorMin    = 100
	errorPolls  = 3
	errorWindow = 10 * time.Minute
	errorEvery  = 6 * time.Hour
	// a new firmware version must be read this many times: a poll that times out halfway
	// can fall back to a less exact source
	firmwareReads = 3
)

// allPorts reports every port, not only those to other network gear (NODE_PORT_EVENTS=all).
var allPorts = strings.EqualFold(os.Getenv("NODE_PORT_EVENTS"), "all")

type portState struct {
	oper, admin uint8
	speed       uint64 // of the last time it was up
	peer        string // the network gear it was last known to face
	flap        flap
	errStart    int64
	errCount    uint64
	errPolls    int
}

// flap limits how often something that keeps changing is reported: three changes in ten
// minutes, then once that it is unstable.
type flap struct {
	start int64
	n     int
}

type flapVerdict int

const (
	flapReport flapVerdict = iota
	flapUnstable
	flapSilent
)

func (f *flap) change(now int64) flapVerdict {
	if now-f.start > (10 * time.Minute).Milliseconds() {
		f.start, f.n = now, 0
	}
	f.n++
	switch {
	case f.n <= 3:
		return flapReport
	case f.n == 4:
		return flapUnstable
	}
	return flapSilent
}

// checkPorts reports links to other network gear that went down, came up or changed speed,
// and ports that collect errors.
func (w *Watcher) checkPorts(systemId string, d *device, n *snmp.Node, now int64) (out []Event) {
	if len(n.Interfaces) == 0 {
		return nil
	}
	ev := func(kind, text string) Event { return Event{systemId, kind, n.ID, d.name, text} }
	var changes []Event
	downs := 0
	var worst snmp.Interface
	var worstCount uint64
	bad := 0
	if d.states == nil {
		d.states = map[uint32]*portState{}
	}
	for _, i := range n.Interfaces {
		if logical[i.Type] {
			continue
		}
		p := d.states[i.Index]
		if p == nil {
			p = &portState{oper: i.Oper, admin: i.Admin}
			d.states[i.Index] = p
		}
		if w.Facing != nil {
			if peer := w.Facing(n.ID, i.Index); peer != "" {
				p.peer = peer
			}
		}
		up, wasUp := i.Oper == 1, p.oper == 1
		name := "port " + portName(i)
		if p.peer != "" {
			name += " to " + p.peer
		}
		kind, text := "", ""
		switch {
		case wasUp && !up:
			kind, text = PortDown, name+" went down"
			if i.Admin == 2 {
				text = name + " was switched off"
			}
		case !wasUp && up:
			kind, text = PortUp, name+" is up"
			if i.Speed > 0 {
				text += " at " + bits(i.Speed/8)
			}
		case up && i.Type != 71 && p.speed > 0 && i.Speed > 0 && i.Speed != p.speed: // 71: Wi-Fi
			kind, text = Change, fmt.Sprintf("%s runs at %s, was %s", name, bits(i.Speed/8), bits(p.speed/8))
			if i.Speed < p.speed {
				text = fmt.Sprintf("%s dropped from %s to %s", name, bits(p.speed/8), bits(i.Speed/8))
			}
		}
		p.oper, p.admin = i.Oper, i.Admin
		if up && i.Speed > 0 {
			p.speed = i.Speed
		}
		if kind != "" && (p.peer != "" || allPorts) && !w.elsewhere(fmt.Sprintf("%s|port|%d|%s", identity(systemId, n), i.Index, kind), n.ID, now) {
			switch p.flap.change(now) {
			case flapReport:
				changes = append(changes, ev(kind, text))
				if kind == PortDown {
					downs++
				}
			case flapUnstable:
				changes = append(changes, ev(PortDown, name+" keeps going up and down"))
			}
		}

		if errs := i.InErr + i.OutErr; errs > 0 {
			p.errCount += errs
			p.errPolls++
		}
		if p.errStart == 0 {
			p.errStart = now
		}
		if now-p.errStart >= errorWindow.Milliseconds() {
			if p.errCount >= errorMin && p.errPolls >= errorPolls && w.once(fmt.Sprintf("%s|errors|%d", identity(systemId, n), i.Index), now, errorEvery) {
				bad++
				if p.errCount > worstCount {
					worst, worstCount = i, p.errCount
				}
			}
			p.errStart, p.errCount, p.errPolls = now, 0, 0
		}
	}
	if downs > maxSeparate {
		out = append(out, ev(PortDown, fmt.Sprintf("%d ports to other network gear went down", downs)))
		for _, c := range changes {
			if c.Kind != PortDown {
				out = append(out, c)
			}
		}
	} else {
		out = changes
	}
	if bad > 0 {
		text := fmt.Sprintf("%d errors on %s in 10 minutes", worstCount, portName(worst))
		var link []string
		if worst.Speed > 0 {
			link = append(link, bits(worst.Speed/8))
		}
		if worst.Duplex == 2 {
			link = append(link, "half duplex")
		}
		if len(link) > 0 {
			text += " (" + strings.Join(link, ", ") + ")"
		}
		if bad == 2 {
			text += " and on 1 more port"
		} else if bad > 2 {
			text += fmt.Sprintf(" and on %d more ports", bad-1)
		}
		out = append(out, ev(Errors, text))
	}
	return out
}

// checkFirmware reports a new version once it has been read a few times in a row.
func (w *Watcher) checkFirmware(systemId string, d *device, n *snmp.Node, now int64) (Event, bool) {
	fw := strings.TrimSpace(n.Firmware)
	if fw == "" || fw == d.firmware {
		d.fwNew, d.fwReads = "", 0
		return Event{}, false
	}
	if d.firmware == "" {
		d.firmware = fw
		return Event{}, false
	}
	if fw != d.fwNew {
		d.fwNew, d.fwReads = fw, 0
	}
	if d.fwReads++; d.fwReads < firmwareReads {
		return Event{}, false
	}
	old := d.firmware
	d.firmware, d.fwNew, d.fwReads = fw, "", 0
	if w.elsewhere(identity(systemId, n)+"|firmware|"+fw, n.ID, now) {
		return Event{}, false
	}
	return Event{systemId, Change, n.ID, d.name, "firmware changed from " + old + " to " + fw}, true
}

// elsewhere reports whether the same thing was just reported for the same physical device
// under another of its addresses; if not, it is noted as reported for id.
func (w *Watcher) elsewhere(key, id string, now int64) bool {
	if r, ok := w.reported[key]; ok && r.id != id && now-r.at < (10*time.Minute).Milliseconds() {
		return true
	}
	if len(w.reported) > 5000 {
		w.reported = map[string]reported{}
	}
	w.reported[key] = reported{id, now}
	return false
}

type reported struct {
	id string
	at int64
}
