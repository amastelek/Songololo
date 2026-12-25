package camera

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	ent "github.com/henrygd/beszel/internal/entities/camera"
	"github.com/stretchr/testify/require"
)

func serve(t *testing.T, h http.Handler) string {
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	return strings.TrimPrefix(s.URL, "http://")
}

func check(t *testing.T, m *Manager, target ent.Target, logins ...ent.Login) ent.Result {
	st, err := m.Handle(context.Background(), ent.Request{Op: "check", Targets: []ent.Target{target}, Logins: logins})
	require.NoError(t, err)
	require.Len(t, st.Results, 1)
	return st.Results[0]
}

var good = ent.Login{ID: "good", Username: "admin", Password: "s3cret:@"}

func TestHikvision(t *testing.T) {
	for _, f := range []*fakeCamera{{Kind: "hik"}, {Kind: "hik", SHA: true}, {Kind: "hik", OneTime: true}} {
		f.User, f.Pass, f.Behind = good.Username, good.Password, 5*time.Minute
		r := check(t, NewManager(), ent.Target{Mac: "m1", IP: serve(t, f), API: ent.ISAPI}, good)
		require.Equal(t, ent.StatusOK, r.Status, r.Error)
		require.Equal(t, "good", r.Login)
		require.Equal(t, 0, f.Wrong)
		in := r.Info
		require.Equal(t, "Front gate", in.Name)
		require.Equal(t, "V5.7.12", in.Firmware)
		require.Equal(t, "2023-03-24", in.FirmwareDate)
		require.EqualValues(t, 86461, in.Uptime)
		require.Equal(t, 75.0, *in.Mem)
		require.InDelta(t, -300, *in.Drift, 2)
		require.True(t, *in.NTP)
		require.Equal(t, "10.10.1.1", in.NTPServer)
		require.False(t, *in.DHCP)
		require.Equal(t, []ent.Stream{
			{Channel: 1, Name: "Camera 01", Main: true, Codec: "H.265", Width: 2688, Height: 1520, FPS: 25, Kbps: 3072},
			{Channel: 1, Codec: "H.264", Width: 640, Height: 360, FPS: 12.5, Kbps: 512}}, in.Streams)
		require.Equal(t, []ent.Storage{{Name: "hdd1", Status: "ok", Total: 121942 << 20, Free: 1024 << 20}}, in.Storage)
		require.Empty(t, in.Channels)
	}
}

func TestRecorder(t *testing.T) {
	f := &fakeCamera{Kind: "nvr", User: good.Username, Pass: good.Password}
	r := check(t, NewManager(), ent.Target{IP: serve(t, f), API: ent.ISAPI}, good)
	require.Equal(t, ent.StatusOK, r.Status, r.Error)
	require.True(t, r.Info.Storage[0].Bad)
	require.Equal(t, []ent.Channel{{ID: 1, Name: "Lobby", IP: "10.10.2.1", Online: true}, {ID: 2, Name: "Dock", IP: "10.10.2.2"}}, r.Info.Channels)
}

func TestDahua(t *testing.T) {
	f := &fakeCamera{Kind: "dahua", User: good.Username, Pass: good.Password}
	r := check(t, NewManager(), ent.Target{IP: serve(t, f), API: ent.CGI}, good)
	require.Equal(t, ent.StatusOK, r.Status, r.Error)
	in := r.Info
	require.Equal(t, "IPC-HFW2431S-S2", in.Model)
	require.Equal(t, "5G0ABCDPAG12345", in.Serial)
	require.Equal(t, "2.800.0000000.16.R", in.Firmware)
	require.Equal(t, "2021-05-20", in.FirmwareDate)
	require.InDelta(t, 0, *in.Drift, 2)
	require.False(t, *in.NTP)
	require.True(t, *in.DHCP)
	require.Equal(t, "10.10.1.254", in.Gateway)
	require.Equal(t, []ent.Stream{{Channel: 1, Name: "GEN", Main: true, Codec: "H.265", Width: 2560, Height: 1440, FPS: 20, Kbps: 4096}, {Channel: 1, Name: "GEN", Width: 704, Height: 576}}, in.Streams)
	require.Equal(t, []ent.Storage{{Name: "/dev/mmc0", Status: "Success", Total: 64e9, Free: 4e9}}, in.Storage)
}

// Polling with wrong logins must never lock the account.
func TestWrongLogins(t *testing.T) {
	f := &fakeCamera{Kind: "hik", User: good.Username, Pass: good.Password}
	target := ent.Target{IP: serve(t, f), API: ent.ISAPI}
	m := NewManager()
	bad := func(id string) ent.Login { return ent.Login{ID: id, Username: "admin", Password: id} }
	for range 5 {
		require.Equal(t, ent.StatusRefused, check(t, m, target, bad("a")).Status)
	}
	require.Equal(t, 1, f.Wrong)
	// a login for the other API isn't used, one that wasn't tried yet is; three at most
	other := bad("x")
	other.API = ent.CGI
	require.Equal(t, ent.StatusRefused, check(t, m, target, bad("a"), other).Status)
	require.Equal(t, 1, f.Wrong)
	r := check(t, m, target, bad("a"), bad("b"), good)
	require.Equal(t, "good", r.Login)
	require.Equal(t, 2, f.Wrong)
	// the one that worked goes first
	target.Login = "good"
	require.Equal(t, ent.StatusOK, check(t, NewManager(), target, bad("c"), good).Status)
	require.Equal(t, 2, f.Wrong)

	f.Wrong = 5
	r = check(t, NewManager(), target, bad("a"), bad("b"), good)
	require.Equal(t, ent.StatusLocked, r.Status)
	require.Contains(t, r.Error, "29 min")
	require.Equal(t, 5, f.Wrong)

	require.Equal(t, ent.StatusNoLogin, check(t, m, target, other).Status)
	require.NotContains(t, r.Error, "s3cret")
}

func TestPickRotates(t *testing.T) {
	m, now := NewManager(), time.Now()
	target := ent.Target{IP: "10.0.0.1", API: ent.ISAPI}
	var logins []ent.Login
	for _, id := range []string{"a", "b", "c", "d", "e"} {
		logins = append(logins, ent.Login{ID: id, Username: id})
	}
	ids := func(l []ent.Login) (s string) {
		for _, x := range l {
			s += x.ID
		}
		return
	}
	first, _ := m.pick(target, logins, now)
	require.Equal(t, "abc", ids(first))
	for _, l := range first {
		m.refused[loginKey(target, l)] = now
	}
	next, _ := m.pick(target, logins, now.Add(time.Hour))
	require.Equal(t, "dea", ids(next))
}

func TestOtherAnswers(t *testing.T) {
	m := NewManager()
	basic := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Empty(t, r.Header.Get("Authorization"))
		w.Header().Set("WWW-Authenticate", `Basic realm="x"`)
		w.WriteHeader(401)
	}))
	r := check(t, m, ent.Target{IP: basic, API: ent.ISAPI}, good)
	require.Equal(t, ent.StatusError, r.Status)
	require.Contains(t, r.Error, "Basic")
	none := serve(t, http.NotFoundHandler())
	require.Contains(t, check(t, m, ent.Target{IP: none, API: ent.CGI}, good).Error, "CGI service is switched off")
	require.Equal(t, ent.StatusOffline, check(t, m, ent.Target{IP: "127.0.0.1:1", API: ent.CGI}, good).Status)
	// a redirect elsewhere isn't followed
	away := serve(t, http.RedirectHandler("https://192.0.2.1/", 302))
	require.Equal(t, ent.StatusError, check(t, m, ent.Target{IP: away, API: ent.CGI}, good).Status)
}

func TestScan(t *testing.T) {
	f := &fakeCamera{Kind: "dahua", User: good.Username, Pass: good.Password}
	ip := serve(t, f)
	m := NewManager()
	var targets []ent.Target
	for range pageSize + 5 {
		targets = append(targets, ent.Target{IP: ip, API: ent.CGI})
	}
	ctx := context.Background()
	st, _ := m.Handle(ctx, ent.Request{Op: "state"})
	require.False(t, st.Scanned)
	_, _ = m.Handle(ctx, ent.Request{Op: "scan", Targets: targets[:1], Logins: []ent.Login{good}, Partial: true})
	require.Eventually(t, func() bool { return !m.state().Running }, 5*time.Second, 10*time.Millisecond)
	require.False(t, m.state().Scanned, "a partial scan doesn't count as the hourly one")
	_, _ = m.Handle(ctx, ent.Request{Op: "scan", Targets: targets, Logins: []ent.Login{good}})
	require.Eventually(t, func() bool { return !m.state().Running }, 20*time.Second, 10*time.Millisecond)
	st, _ = m.Handle(ctx, ent.Request{Op: "results", Offset: pageSize})
	require.True(t, st.Scanned)
	require.Len(t, st.Results, 5)
	require.Equal(t, ent.StatusOK, st.Results[0].Status)
}

func TestDrift(t *testing.T) {
	now := time.Date(2026, 12, 25, 18, 0, 0, 0, time.FixedZone("SAST", 7200))
	require.EqualValues(t, 60, *drift("2026-12-25T18:01:00+02:00", now))
	require.EqualValues(t, 0, *drift("2026-12-25T16:00:00Z", now))
	require.EqualValues(t, 3600, *drift("2026-12-25 19:00:00", now))
	require.EqualValues(t, 5, *drift("2026-12-25 18:00:05", now.UTC()), "an agent on UTC")
	require.EqualValues(t, -23*3600, *drift("2026-12-24 19:00:00", now))
	require.Nil(t, drift("", now))
}
