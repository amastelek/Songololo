//go:build testing

package hub

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	pbtests "ganigeorgiev.com/pocketbase/pocketbase/tests"
	"github.com/stretchr/testify/require"
)

func cveJSON(desc, affected string) string {
	return `{"cveMetadata":{"state":"PUBLISHED"},"containers":{"cna":{"descriptions":[{"lang":"en","value":"` + desc + `"}],"affected":[` + affected + `]}}}`
}

func TestParseCVE(t *testing.T) {
	p := func(desc, aff string) cveInfo {
		in, err := parseCVE([]byte(cveJSON(desc, aff)))
		require.NoError(t, err)
		return in
	}
	require.Equal(t, []string{"9.6"}, p("The protocol in OpenSSH before 9.6 and other products allows X.", `{"versions":[{"version":"n/a","status":"affected"}]}`).Fixed)
	in := p("ssh-agent in ExampleSSH through 7.7 is prone to X.", "")
	require.Empty(t, in.Fixed)
	require.Equal(t, []string{"7.7"}, in.Last)
	require.Equal(t, []string{"2.4.58"}, p("Apache HTTP Server 2.4.57 and earlier. Fixed in 2.4.58.", "").Fixed)
	require.Equal(t, []string{"3.0.7", "1.1.1x"}, p("A buffer overrun.", `{"versions":[{"version":"3.0.0","lessThan":"3.0.7","status":"affected","versionType":"semver"},{"version":"1.1.1","lessThan":"1.1.1x","status":"affected"},{"lessThan":"abc123","versionType":"git"}]}`).Fixed)
	long := p("First sentence says what this flaw in the product actually is. "+strings.Repeat("More words here ", 30)+".", "")
	require.Equal(t, "First sentence says what this flaw in the product actually is.", long.Summary)
	rej, err := parseCVE([]byte(`{"cveMetadata":{"state":"REJECTED"}}`))
	require.NoError(t, err)
	require.True(t, rej.Rejected)
}

func TestCVELookupCaches(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if strings.HasSuffix(r.URL.Path, "0404") {
			w.WriteHeader(404)
			return
		}
		_, _ = w.Write([]byte(cveJSON("A flaw in Foo before 2.0.", "")))
	}))
	old := cveAPI
	cveAPI = srv.URL
	defer func() { cveAPI = old }()
	app, err := pbtests.NewTestApp(t.TempDir())
	require.NoError(t, err)
	defer app.Cleanup()
	h := &Hub{App: app}
	ids := []string{"CVE-2024-0001"}
	got, err := h.cveLookup(context.Background(), ids)
	require.NoError(t, err)
	require.Equal(t, []string{"2.0"}, got["CVE-2024-0001"].Fixed)
	_, err = h.cveLookup(context.Background(), append(ids, "CVE-2024-0404"))
	require.NoError(t, err)
	require.Equal(t, 2, calls)
	srv.Close()
	got, err = h.cveLookup(context.Background(), append(ids, "CVE-2024-9999"))
	require.Error(t, err) // reported, and what is stored is still returned
	require.Len(t, got, 1)
}
