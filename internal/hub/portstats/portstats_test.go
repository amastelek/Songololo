package portstats

import (
	"testing"
	"time"

	"github.com/henrygd/beszel/internal/entities/snmp"
)

func TestRecord(t *testing.T) {
	s := New()
	t0 := time.Date(2026, 12, 22, 8, 30, 0, 0, time.UTC)
	ms := func(d time.Duration) int64 { return t0.Add(d).UnixMilli() }
	ifs := func(inErr, inBps uint64) []snmp.Interface {
		return []snmp.Interface{{Index: 5, InErr: inErr, InBps: inBps, OutBps: 10}}
	}
	s.Record("d", ms(0), ifs(99, 1000))             // first poll: clock only
	s.Record("d", ms(time.Minute), ifs(3, 1000))    // 60 s
	s.Record("d", ms(time.Minute), ifs(3, 1000))    // same poll again: ignored
	s.Record("d", ms(2*time.Minute), ifs(4, 2000))  // 60 s
	s.Record("d", ms(40*time.Minute), ifs(1, 5000)) // 38 min gap: errors yes, bytes no
	s.Record("d", ms(41*time.Minute), ifs(0, 100))  // next hour (09:11)

	got, ok := s.Get("d", 5, 24, t0.Add(42*time.Minute))
	if !ok {
		t.Fatal("no totals")
	}
	if got.InErr != 8 || got.InBytes != 60*1000+60*2000+60*100 || got.OutBytes != 3*60*10 || got.Seconds != 180 {
		t.Fatalf("totals %+v", got)
	}
	// only the last hour: 09:00-09:59
	last, _ := s.Get("d", 5, 1, t0.Add(42*time.Minute))
	if last.InErr != 1 || last.InBytes != 6000 {
		t.Fatalf("last hour %+v", last)
	}
	// a day later the old buckets have aged out
	old, _ := s.Get("d", 5, 24, t0.Add(26*time.Hour))
	if old.InErr != 0 {
		t.Fatalf("stale %+v", old)
	}
}
