// Package portstats keeps running totals of each SNMP interface's errors, discards and
// traffic in hourly buckets for the last 24 hours (fork addition). The Nodes reports
// rank ports by them: an interface reading is a snapshot (errors since the last poll,
// current rates), which says little on its own.
//
// Totals live in memory, so they restart empty with the hub.
package portstats

import (
	"sync"
	"time"

	"github.com/henrygd/beszel/internal/entities/snmp"
)

// Hours is how far back totals go.
const Hours = 24

// a poll gap longer than this isn't counted as traffic: the device or agent was away
const maxGap = 15 * time.Minute

// Totals of one interface over a period.
type Totals struct {
	InErr, OutErr   uint64
	InDisc, OutDisc uint64
	InBytes         uint64
	OutBytes        uint64
	Seconds         int64 // polled time the totals cover
}

func (t *Totals) add(o Totals) {
	t.InErr += o.InErr
	t.OutErr += o.OutErr
	t.InDisc += o.InDisc
	t.OutDisc += o.OutDisc
	t.InBytes += o.InBytes
	t.OutBytes += o.OutBytes
	t.Seconds += o.Seconds
}

type bucket struct {
	hour int64 // unix hours
	Totals
}

type port struct {
	b [Hours]bucket
}

type device struct {
	polled int64 // unix ms of the last poll counted
	ports  map[uint32]*port
}

type Store struct {
	mu      sync.Mutex
	devices map[string]*device
}

// Default is the hub's store.
var Default = New()

func New() *Store { return &Store{devices: map[string]*device{}} }

// Record adds one poll of a device's interfaces. A poll already counted (same polled
// time, e.g. sent again) is ignored. Errors are per poll; bytes are the rates times the
// time since the previous poll.
func (s *Store) Record(deviceID string, polled int64, ifs []snmp.Interface) {
	if deviceID == "" || polled <= 0 || len(ifs) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.devices[deviceID]
	if d == nil {
		d = &device{ports: map[uint32]*port{}}
		s.devices[deviceID] = d
	}
	if polled <= d.polled {
		return
	}
	gap := time.Duration(polled-d.polled) * time.Millisecond
	first := d.polled == 0
	d.polled = polled
	hour := polled / 3_600_000
	for _, i := range ifs {
		p := d.ports[i.Index]
		if p == nil {
			p = &port{}
			d.ports[i.Index] = p
		}
		b := &p.b[hour%Hours]
		if b.hour != hour {
			*b = bucket{hour: hour}
		}
		// the first poll only sets the clock: its error counts cover an unknown time
		if first {
			continue
		}
		b.InErr += i.InErr
		b.OutErr += i.OutErr
		b.InDisc += i.InDisc
		b.OutDisc += i.OutDisc
		if gap <= maxGap {
			secs := gap.Seconds()
			b.InBytes += uint64(float64(i.InBps) * secs)
			b.OutBytes += uint64(float64(i.OutBps) * secs)
			b.Seconds += int64(secs + 0.5)
		}
	}
}

// Get returns an interface's totals over the last hours (1 to Hours), up to now.
func (s *Store) Get(deviceID string, ifIndex uint32, hours int, now time.Time) (Totals, bool) {
	hours = min(max(hours, 1), Hours)
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.devices[deviceID]
	if d == nil {
		return Totals{}, false
	}
	p := d.ports[ifIndex]
	if p == nil {
		return Totals{}, false
	}
	var t Totals
	cur := now.UnixMilli() / 3_600_000
	for _, b := range p.b {
		if b.hour > cur-int64(hours) && b.hour <= cur {
			t.add(b.Totals)
		}
	}
	return t, true
}
