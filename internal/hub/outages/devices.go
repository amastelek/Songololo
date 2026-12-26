package outages

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// Restart is the kind of a notice about a device that started again.
const Restart = "restart"

const (
	singleDowns = 6  // with more devices down they are one notice
	maxDevices  = 20 // the latest of the rest
)

// DeviceEvent is one from the Nodes ticker about an SNMP device: down, up or reboot.
type DeviceEvent struct {
	Device string `db:"device"`
	Name   string `db:"name"`
	Kind   string `db:"kind"`
	Text   string `db:"text"`
	At     int64  `db:"at"`
	Status string `db:"status"` // of the device now
}

// DeviceNotices makes one notice per device of what happened to it, the oldest event first. What
// is down stays while it is; the rest goes after some hours.
func DeviceNotices(events []DeviceEvent, now time.Time, keep time.Duration) []Notice {
	byDevice := map[string][]DeviceEvent{}
	var order []string
	for _, e := range events {
		if byDevice[e.Device] == nil {
			order = append(order, e.Device)
		}
		byDevice[e.Device] = append(byDevice[e.Device], e)
	}
	since := now.Add(-keep).UnixMilli()
	var downs, rest []Notice
	for _, id := range order {
		list := byDevice[id]
		last := list[len(list)-1]
		n := Notice{Id: fmt.Sprintf("device-%s-%d", id, last.At), At: last.At, Kind: Up}
		var lines []string
		restarted := false
		for _, e := range list {
			if e.At >= since || (last.Kind == Down && e.At == last.At) {
				lines = append(lines, time.UnixMilli(e.At).In(now.Location()).Format("15:04")+" "+e.Text)
				restarted = restarted || e.Kind == "reboot"
			}
		}
		n.Text = strings.Join(lines[max(0, len(lines)-12):], "\n")
		switch {
		case last.Kind == Down && last.Status == Down:
			n.Kind, n.Title = Down, last.Name+" is down"
			downs = append(downs, n)
			continue
		case last.At < since || last.Kind == Down: // that wasn't followed by an up
			continue
		case restarted:
			n.Kind, n.Title = Restart, last.Name+" restarted"
		default:
			n.Title, n.Resolved = last.Name+" "+last.Text, true
		}
		rest = append(rest, n)
	}
	newest := func(l []Notice) { sort.SliceStable(l, func(i, j int) bool { return l[i].At > l[j].At }) }
	newest(downs)
	newest(rest)
	if len(downs) > singleDowns {
		names := make([]string, len(downs))
		for i, d := range downs {
			names[i] = "• " + strings.TrimSuffix(d.Title, " is down")
		}
		downs = []Notice{{Id: fmt.Sprintf("devices-%d-%d", len(downs), downs[0].At), At: downs[0].At, Kind: Down, Title: fmt.Sprintf("%d devices are down", len(downs)), Text: strings.Join(names, "\n")}}
	}
	return append(downs, rest[:min(len(rest), maxDevices)]...)
}
