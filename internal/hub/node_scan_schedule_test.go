//go:build testing

package hub

import (
	"testing"
	"time"
)

func TestScheduleDue(t *testing.T) {
	loc := time.FixedZone("SAST", 2*3600)
	sc := scanSchedule{Enabled: true, Weekday: int(time.Tuesday), Time: "09:00"}
	cases := []struct{ now, due, next string }{
		{"2026-12-22 09:00", "2026-12-22 09:00", "2026-12-29 09:00"}, // Tuesday, on time
		{"2026-12-22 08:59", "2026-12-15 09:00", "2026-12-22 09:00"}, // a minute early
		{"2026-12-21 18:00", "2026-12-15 09:00", "2026-12-22 09:00"}, // Monday
		{"2026-12-23 10:00", "2026-12-22 09:00", "2026-12-29 09:00"}, // Wednesday
	}
	for _, c := range cases {
		now, _ := time.ParseInLocation("2006-01-02 15:04", c.now, loc)
		if got := sc.due(now).Format("2006-01-02 15:04"); got != c.due {
			t.Errorf("due(%s) = %s, want %s", c.now, got, c.due)
		}
		if got := sc.next(now).Format("2006-01-02 15:04"); got != c.next {
			t.Errorf("next(%s) = %s, want %s", c.now, got, c.next)
		}
	}
}
