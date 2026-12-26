package outages

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestDeviceNotices(t *testing.T) {
	now := time.Date(2026, 12, 26, 9, 0, 0, 0, time.FixedZone("SAST", 7200))
	ev := func(device, kind, text string, ago time.Duration, status string) DeviceEvent {
		return DeviceEvent{Device: device, Name: device, Kind: kind, Text: text, At: now.Add(-ago).UnixMilli(), Status: status}
	}
	got := DeviceNotices([]DeviceEvent{
		ev("Old", Down, "went down", 5*time.Hour, Up), ev("Old", Up, "is back up", 4*time.Hour, Up),
		ev("Dead", Down, "went down (10.0.0.9)", 5*time.Hour, Down),
		ev("Link", Down, "went down", 40*time.Minute, Up), ev("Link", Up, "is back up after 3 minutes", 37*time.Minute, Up),
		ev("Printer", Down, "went down (10.0.0.8)", 26*time.Minute, Up), ev("Printer", Up, "is back up after 1 minute", 25*time.Minute, Up),
		ev("Printer", "reboot", "rebooted 1 minute ago", 25*time.Minute, Up),
		ev("Gone", Down, "went down", time.Hour, ""),
	}, now, 2*time.Hour)
	require.Len(t, got, 3)
	require.Equal(t, []string{"Dead is down", "Printer restarted", "Link is back up after 3 minutes"}, []string{got[0].Title, got[1].Title, got[2].Title})
	require.Equal(t, []string{Down, Restart, Up}, []string{got[0].Kind, got[1].Kind, got[2].Kind})
	require.Equal(t, "04:00 went down (10.0.0.9)", got[0].Text)
	require.Equal(t, "08:34 went down (10.0.0.8)\n08:35 is back up after 1 minute\n08:35 rebooted 1 minute ago", got[1].Text)
	require.True(t, got[2].Resolved)

	var many []DeviceEvent
	for i := range 9 {
		many = append(many, ev(fmt.Sprint("SW", i), Down, "went down", time.Duration(i)*time.Minute, Down))
	}
	got = DeviceNotices(many, now, time.Hour)
	require.Len(t, got, 1)
	require.Equal(t, "9 devices are down", got[0].Title)
	require.Contains(t, got[0].Text, "• SW8")
	require.Empty(t, DeviceNotices(nil, now, time.Hour))
}
