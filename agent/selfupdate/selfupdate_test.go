package selfupdate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/henrygd/beszel/internal/entities/agentupdate"
	"github.com/stretchr/testify/require"
)

// a stand-in agent binary: a script that prints its version
func script(version string) []byte {
	return []byte("#!/bin/sh\necho songololo-agent " + version + "\n")
}

func sum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func setup(t *testing.T, served []byte) (exe string, hub *httptest.Server) {
	t.Setenv("INVOCATION_ID", "test")
	dir := t.TempDir()
	exe = filepath.Join(dir, "songololo-agent")
	if err := os.WriteFile(exe, script("0.27.2"), 0o755); err != nil {
		t.Fatal(err)
	}
	old := executable
	executable = func() (string, error) { return exe, nil }
	t.Cleanup(func() { executable = old })
	hub = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/beszel/agent/download/"+runtime.GOOS+"/"+runtime.GOARCH {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(served)
	}))
	t.Cleanup(hub.Close)
	return exe, hub
}

func TestApply(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("linux only")
	}
	bin := script("0.27.3")
	exe, hub := setup(t, bin)
	plat := runtime.GOOS + "/" + runtime.GOARCH
	res, err := Apply(context.Background(), agentupdate.Request{BaseURL: hub.URL, Sums: map[string]string{plat: sum(bin)}, Version: "0.27.3"}, "0.27.2")
	if err != nil {
		t.Fatal(err)
	}
	if res.From != "0.27.2" || res.To != "0.27.3" || res.Path != exe {
		t.Fatalf("got %+v", res)
	}
	if b, _ := os.ReadFile(exe); string(b) != string(bin) {
		t.Fatal("binary not replaced")
	}
	// no leftovers next to it
	if ents, _ := os.ReadDir(filepath.Dir(exe)); len(ents) != 1 {
		t.Fatalf("leftovers: %v", ents)
	}
}

func TestApplyRefuses(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("linux only")
	}
	plat := runtime.GOOS + "/" + runtime.GOARCH
	bin := script("0.27.3")
	cases := []struct {
		name   string
		served []byte
		req    func(url string) agentupdate.Request
		want   string
	}{
		{"checksum", bin, func(u string) agentupdate.Request {
			return agentupdate.Request{BaseURL: u, Sums: map[string]string{plat: sum([]byte("other"))}, Version: "0.27.3"}
		}, "checksum"},
		{"wrong version", bin, func(u string) agentupdate.Request {
			return agentupdate.Request{BaseURL: u, Sums: map[string]string{plat: sum(bin)}, Version: "0.28.0"}
		}, "not the hub's"},
		{"no binary for this platform", bin, func(u string) agentupdate.Request {
			return agentupdate.Request{BaseURL: u, Sums: map[string]string{"linux/mips": sum(bin)}}
		}, "no agent binary"},
		{"doesn't run", []byte("\x7fELFgarbage"), func(u string) agentupdate.Request {
			return agentupdate.Request{BaseURL: u, Sums: map[string]string{plat: sum([]byte("\x7fELFgarbage"))}}
		}, "doesn't run"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			exe, hub := setup(t, c.served)
			_, err := Apply(context.Background(), c.req(hub.URL), "0.27.2")
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err %v, want %q", err, c.want)
			}
			if b, _ := os.ReadFile(exe); string(b) != string(script("0.27.2")) {
				t.Fatal("binary changed")
			}
			if ents, _ := os.ReadDir(filepath.Dir(exe)); len(ents) != 1 {
				t.Fatalf("leftovers: %v", ents)
			}
		})
	}
	t.Run("not under systemd", func(t *testing.T) {
		_, hub := setup(t, bin)
		t.Setenv("INVOCATION_ID", "")
		_, err := Apply(context.Background(), agentupdate.Request{BaseURL: hub.URL, Sums: map[string]string{plat: sum(bin)}}, "0.27.2")
		if err == nil || !strings.Contains(err.Error(), "systemd") {
			t.Fatalf("err %v", err)
		}
	})
}

func TestOutdated(t *testing.T) {
	dir, other := t.TempDir(), t.TempDir()
	old := executable
	defer func() { executable = old }()
	executable = func() (string, error) { return filepath.Join(dir, "agent"), nil }
	require.NoError(t, os.WriteFile(filepath.Join(dir, "agent"), nil, 0o755))
	sum := func(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }
	own, distro := filepath.Join(dir, "trip"), filepath.Join(other, "trip")
	require.NoError(t, os.WriteFile(own, []byte("old"), 0o755))
	require.NoError(t, os.WriteFile(distro, []byte("old"), 0o755))
	require.False(t, Outdated(own, sum("old")))
	require.True(t, Outdated(own, sum("new one")))
	require.False(t, Outdated(own, ""), "the hub has none")
	require.False(t, Outdated(distro, sum("new one")), "not ours")
	require.False(t, Outdated(filepath.Join(dir, "none"), sum("x")))
	require.NoError(t, os.WriteFile(own, []byte("new one"), 0o755))
	require.False(t, Outdated(own, sum("new one")))
}
