package outages

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestParseAlert(t *testing.T) {
	now := time.UnixMilli(1000)
	for body, want := range map[string]Alert{
		`{"event":"down","title":"Site is DOWN","text":"No answer in 10 s","monitor_id":17,"link":"https://eish.example/m/17"}`: {Key: "17", Kind: Down, Title: "Site is DOWN", Text: "No answer in 10 s", Link: "https://eish.example/m/17"},
		`{"event":"up","title":"Site is up","monitorId":"17","url":"javascript:alert(1)"}`:                                      {Key: "17", Kind: Up, Title: "Site is up"},
		`{"event":"test","title":"Test","text":"It works"}`:                                                                     {Key: Test, Kind: Test, Title: "Test", Text: "It works"},
		`{"event":"uptime.down","trigger":"down","name":"Some Page","url":"https://example.com/health"}`:                        {Key: "Some Page", Kind: Down, Title: "Some Page: down", Link: "https://example.com/health"},
		`{"type":"alert","data":{"status":"Degraded","monitor":{"id":"a1","name":"API"},"message":"<b>slow</b>"}}`:              {Key: "a1", Kind: Degraded, Title: "API: degraded", Text: "slow"},
		`{"text":"hello\nworld"}`: {Key: "hello", Kind: Info, Title: "hello", Text: "hello\nworld"},
	} {
		got, err := ParseAlert([]byte(body), now)
		require.NoError(t, err, body)
		want.At = 1000
		require.Equal(t, want, got, body)
	}
	for _, body := range []string{"", "[]", "{}", `{"a":1}`, "x=1", `"text"`} {
		_, err := ParseAlert([]byte(body), now)
		require.Error(t, err, body)
	}
}

func TestHookNotices(t *testing.T) {
	now := time.Now()
	h := &Hook{}
	add := func(kind, key string, ago time.Duration) {
		h.Add(Alert{Key: key, Kind: kind, Title: key + " " + kind, At: now.Add(-ago).UnixMilli()})
	}
	titles := func() (out []string) {
		for _, n := range h.Notices(now, 2*time.Hour) {
			out = append(out, n.Title)
		}
		return out
	}
	add(Down, "lost", 25*time.Hour)
	add(Down, "a", 5*time.Hour)
	add(Down, "b", 4*time.Hour)
	add(Up, "c", 3*time.Hour)
	add(Up, "b", time.Hour)
	add(Test, "t", 11*time.Minute)
	add(Degraded, "d", time.Minute)
	require.Equal(t, []string{"a down", "d degraded", "b up"}, titles(), "a stays while it is down")
	add(Up, "a", 0)
	require.Equal(t, []string{"d degraded", "a up", "b up"}, titles())
	require.Equal(t, 8, h.Count)
}
