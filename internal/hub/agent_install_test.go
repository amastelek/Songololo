//go:build testing

package hub_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestServeWindowsAgent(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("AGENT_BIN_DIR", dir)
	hub, handler := firstUserTestMux(t)
	defer hub.Cleanup()
	get := func(path, host string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/beszel/agent/"+path, nil)
		req.Host = host
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		return w
	}
	w := get("install.ps1", "10.10.1.198:8090")
	require.Equal(t, 200, w.Code)
	require.Contains(t, w.Body.String(), "$Url = 'http://10.10.1.198:8090',")
	require.NotContains(t, w.Body.String(), "github.com")
	require.Contains(t, get("install.ps1", "a';calc;'").Body.String(), "$Url = 'http://a'';calc;''',")

	require.Equal(t, 404, get("download/windows/amd64", "h").Code)
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "windows-amd64"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "windows-amd64", "songololo-agent.exe"), []byte("MZ"), 0o644))
	w = get("download/windows/amd64", "h")
	require.Equal(t, "MZ", w.Body.String())
	require.Contains(t, w.Header().Get("Content-Disposition"), "songololo-agent.exe")
	require.Contains(t, get("download/windows/amd64.sha256", "h").Body.String(), "9b8db510ef42b8ed54a3712636fda55a4f8cfcd5493e20b74ab00cd4f3979f2d")
	require.Equal(t, 404, get("download/windows/arm64", "h").Code)

	require.Equal(t, 404, get("download/windows/amd64/fastfetch", "h").Code)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "windows-amd64", "fastfetch.exe"), []byte("MZff"), 0o644))
	w = get("download/windows/amd64/fastfetch", "h")
	require.Equal(t, "MZff", w.Body.String())
	require.Contains(t, w.Header().Get("Content-Disposition"), "fastfetch.exe")
	require.Contains(t, get("download/windows/amd64/fastfetch.sha256", "h").Body.String(), "  fastfetch\n")
	require.Equal(t, 404, get("download/windows/amd64/songololo-agent", "h").Code)
	require.Equal(t, 404, get("download/linux/amd64/fastfetch", "h").Code)
}
