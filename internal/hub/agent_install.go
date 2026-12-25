package hub

// Songololo fork: the hub serves the agent installer and the agent binaries,
// so the "Copy Linux command" and "Copy Windows command" in the UI install the Songololo agent from
// this hub instead of downloading upstream Beszel from the internet.

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"github.com/henrygd/beszel/internal/hub/utils"
)

//go:embed install-agent.sh
var installAgentScript string

//go:embed install-agent.ps1
var installAgentPs1 string

// agent binaries the hub can serve, by os/arch
var agentPlatforms = []string{"linux/amd64", "linux/arm64", "windows/amd64"}

// agentBinDirs lists where the hub looks for agent binaries, in order.
// Set AGENT_BIN_DIR (or BESZEL_HUB_AGENT_BIN_DIR) to use another folder.
func (h *Hub) agentBinDirs() []string {
	var dirs []string
	if dir, ok := utils.GetEnv("AGENT_BIN_DIR"); ok && dir != "" {
		dirs = append(dirs, dir)
	}
	dirs = append(dirs, "/usr/local/share/songololo/agents")
	if exe, err := os.Executable(); err == nil {
		if real, err := filepath.EvalSymlinks(exe); err == nil {
			exe = real
		}
		dirs = append(dirs, filepath.Join(filepath.Dir(exe), "agents"))
	}
	dirs = append(dirs, filepath.Join(h.DataDir(), "agents"))
	return dirs
}

// findAgentBinary returns the agent binary for os/arch. Accepted layouts in a
// folder: linux-amd64/songololo-agent (as in the release zip) or
// songololo-agent-linux-amd64; with .exe for Windows.
func (h *Hub) findAgentBinary(goos, arch string) (string, bool) {
	return h.findAgentFile(goos, arch, "songololo-agent")
}

// agentTools are the programs an installer can fetch along with the agent: for systems
// without a package manager, and what the package managers of others don't have.
var agentTools = map[string][]string{
	"windows/amd64": {"fastfetch", "speedtest", "trip", "iperf3", "cygwin1.dll"},
	"linux/amd64":   {"trip", "iperf3"},
	"linux/arm64":   {"trip", "iperf3"},
}

func (h *Hub) findAgentFile(goos, arch, name string) (string, bool) {
	ext := ""
	if goos == "windows" && filepath.Ext(name) == "" {
		ext = ".exe"
	}
	for _, dir := range h.agentBinDirs() {
		for _, p := range []string{
			filepath.Join(dir, goos+"-"+arch, name+ext),
			filepath.Join(dir, name+"-"+goos+"-"+arch+ext),
		} {
			if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() {
				return p, true
			}
		}
	}
	return "", false
}

var agentSums sync.Map // path+mtime+size -> sha256 hex

func agentSha256(path string) (string, error) {
	st, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	key := fmt.Sprintf("%s|%d|%d", path, st.ModTime().UnixNano(), st.Size())
	if v, ok := agentSums.Load(key); ok {
		return v.(string), nil
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	sum := sha256.New()
	if _, err := io.Copy(sum, f); err != nil {
		return "", err
	}
	hexSum := hex.EncodeToString(sum.Sum(nil))
	agentSums.Store(key, hexSum)
	return hexSum, nil
}

// hubBaseURL is the URL agents should use for this hub: APP_URL when set,
// otherwise the address the request came in on.
func (h *Hub) hubBaseURL(e *core.RequestEvent) string {
	// PocketBase's placeholder APP_URL is http://localhost:8090: only use the
	// setting when it names a real address
	if appURL := strings.TrimRight(h.Settings().Meta.AppURL, "/"); appURL != "" {
		if u, err := url.Parse(appURL); err == nil && !isLoopbackHost(u.Hostname()) {
			return appURL
		}
	}
	scheme := "http"
	if e.Request.TLS != nil || strings.EqualFold(e.Request.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	return scheme + "://" + e.Request.Host
}

// GET /api/beszel/agent/install.sh
func (h *Hub) serveAgentInstaller(e *core.RequestEvent) error {
	script := strings.Replace(installAgentScript, "__HUB_URL__", h.hubBaseURL(e), 1)
	e.Response.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
	e.Response.Header().Set("Cache-Control", "no-store")
	return e.String(http.StatusOK, script)
}

// GET /api/beszel/agent/install.ps1
func (h *Hub) serveWindowsInstaller(e *core.RequestEvent) error {
	// the address can come from the request: it stays inside the quotes
	url := strings.ReplaceAll(h.hubBaseURL(e), "'", "''")
	e.Response.Header().Set("Content-Type", "text/plain; charset=utf-8")
	e.Response.Header().Set("Cache-Control", "no-store")
	return e.String(http.StatusOK, strings.Replace(installAgentPs1, "__HUB_URL__", url, 1))
}

// GET /api/beszel/agent/download/{os}/{arch} and .../{arch}/{tool}, and with .sha256 behind them
func (h *Hub) serveAgentBinary(e *core.RequestEvent) error {
	goos := e.Request.PathValue("os")
	arch := e.Request.PathValue("arch")
	tool := e.Request.PathValue("tool")
	wantSum := strings.HasSuffix(arch+tool, ".sha256")
	arch = strings.TrimSuffix(arch, ".sha256")
	tool = strings.TrimSuffix(tool, ".sha256")
	name := "songololo-agent"
	if tool != "" {
		if !slices.Contains(agentTools[goos+"/"+arch], tool) {
			return e.NotFoundError("", nil)
		}
		name = tool
	}
	supported := false
	for _, p := range agentPlatforms {
		if p == goos+"/"+arch {
			supported = true
		}
	}
	if !supported {
		return e.NotFoundError("unsupported platform "+goos+"/"+arch, nil)
	}
	path, ok := h.findAgentFile(goos, arch, name)
	if !ok {
		return e.NotFoundError("no "+name+" for "+goos+"/"+arch+" on this hub", nil)
	}
	if wantSum {
		sum, err := agentSha256(path)
		if err != nil {
			return e.InternalServerError("", err)
		}
		return e.String(http.StatusOK, sum+"  "+name+"\n")
	}
	f, err := os.Open(path)
	if err != nil {
		return e.InternalServerError("", err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return e.InternalServerError("", err)
	}
	e.Response.Header().Set("Content-Type", "application/octet-stream")
	name = strings.TrimSuffix(filepath.Base(path), "-"+goos+"-"+arch)
	e.Response.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	http.ServeContent(e.Response, e.Request, name, st.ModTime(), f)
	return nil
}

// GET /api/beszel/agent/platforms (authenticated): which agents this hub can serve,
// so the UI can warn when the binaries are missing.
func (h *Hub) listAgentPlatforms(e *core.RequestEvent) error {
	available := []string{}
	for _, p := range agentPlatforms {
		goos, arch, _ := strings.Cut(p, "/")
		if _, ok := h.findAgentBinary(goos, arch); ok {
			available = append(available, p)
		}
	}
	// where to put them: AGENT_BIN_DIR when set, otherwise the standard folder
	installDir := h.agentBinDirs()[0]
	return e.JSON(http.StatusOK, map[string]any{"platforms": available, "dirs": h.agentBinDirs(), "installDir": installDir})
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
