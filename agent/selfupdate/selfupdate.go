// Package selfupdate replaces the agent's binary with the hub's (fork addition).
//
// The hub sends its address and the sha256 of every agent binary it holds over the
// authenticated agent connection. The agent downloads the binary for its platform from
// the hub, checks the sum, checks that it runs and reports the hub's version, and renames
// it over its own binary. The caller then exits with ExitCode, which the systemd unit
// written by install-agent.sh restarts (RestartForceExitStatus=75), and on Windows the
// recovery action of the service.
package selfupdate

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/henrygd/beszel/internal/entities/agentupdate"
)

// ExitCode is what the agent exits with after an update: the unit restarts it.
const ExitCode = 75

const maxSize = 256 << 20

// executable is the binary to replace (a variable for tests).
var executable = os.Executable

// Apply downloads, checks and installs the hub's binary; current is the running version.
func Apply(ctx context.Context, req agentupdate.Request, current string) (agentupdate.Response, error) {
	out := agentupdate.Response{From: current}
	if err := supervised(); err != nil {
		return out, err
	}
	plat := runtime.GOOS + "/" + runtime.GOARCH
	want := strings.ToLower(strings.TrimSpace(req.Sums[plat]))
	if want == "" {
		return out, fmt.Errorf("the hub has no agent binary for %s", plat)
	}
	if req.BaseURL == "" {
		return out, errors.New("the hub didn't say where to download the agent")
	}
	exe, err := executable()
	if err != nil {
		return out, err
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	out.Path = exe
	dir := filepath.Dir(exe)
	tmp, err := os.CreateTemp(dir, ".songololo-agent-update-*"+exeSuffix)
	if err != nil {
		if errors.Is(err, fs.ErrPermission) {
			return out, fmt.Errorf("the agent can't write to %s; run the install command on this host once more (installs from 0.27.3 keep the agent where it can update itself)", dir)
		}
		return out, err
	}
	defer os.Remove(tmp.Name()) // no-op once renamed

	url := strings.TrimRight(req.BaseURL, "/") + "/api/beszel/agent/download/" + runtime.GOOS + "/" + runtime.GOARCH
	if err := download(ctx, url, tmp, want); err != nil {
		tmp.Close()
		return out, err
	}
	if err := tmp.Chmod(0o755); err != nil {
		tmp.Close()
		return out, err
	}
	if err := tmp.Close(); err != nil {
		return out, err
	}

	// the new binary must run here and be the hub's version
	vctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	b, err := exec.CommandContext(vctx, tmp.Name(), "-v").CombinedOutput()
	if err != nil {
		return out, fmt.Errorf("the new agent doesn't run on this host: %v", err)
	}
	f := strings.Fields(string(b))
	if len(f) > 0 {
		out.To = f[len(f)-1]
	}
	if req.Version != "" && out.To != req.Version {
		return out, fmt.Errorf("the hub's agent binary is version %q, not the hub's %s; copy the agents from the same release into the hub's agents folder", out.To, req.Version)
	}
	if err := replace(tmp.Name(), exe); err != nil {
		return out, err
	}
	return out, nil
}

// FetchTool gets a program the agent uses from the hub and puts it next to the agent. sum is
// its sha256, which came over the agent connection.
func FetchTool(ctx context.Context, baseURL, name, sum string) (string, error) {
	if baseURL == "" || sum == "" {
		return "", errors.New("the hub doesn't have it")
	}
	exe, err := executable()
	if err != nil {
		return "", err
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	dir := filepath.Dir(exe)
	tmp, err := os.CreateTemp(dir, ".songololo-agent-update-*"+exeSuffix)
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name()) // no-op once renamed
	url := strings.TrimRight(baseURL, "/") + "/api/beszel/agent/download/" + runtime.GOOS + "/" + runtime.GOARCH + "/" + name
	err = download(ctx, url, tmp, strings.ToLower(strings.TrimSpace(sum)))
	if err == nil {
		err = tmp.Chmod(0o755)
	}
	if e := tmp.Close(); err == nil {
		err = e
	}
	if err != nil {
		return "", err
	}
	if filepath.Ext(name) == "" { // not a library
		name += exeSuffix
	}
	to := filepath.Join(dir, name)
	return to, os.Rename(tmp.Name(), to)
}

// checked remembers the sums of files, so that a tool isn't read at every use.
var checked sync.Map // path|size|time -> sha256

// Outdated says whether a tool that this package put next to the agent isn't the one the hub has.
// One that was installed otherwise is left alone.
func Outdated(path, sum string) bool {
	exe, err := executable()
	if err != nil || sum == "" {
		return false
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	st, err := os.Stat(path)
	if err != nil || filepath.Dir(path) != filepath.Dir(exe) {
		return false
	}
	key := fmt.Sprintf("%s|%d|%d", path, st.Size(), st.ModTime().UnixNano())
	have, ok := checked.Load(key)
	if !ok {
		f, err := os.Open(path)
		if err != nil {
			return false
		}
		defer f.Close()
		h := sha256.New()
		if _, err := io.Copy(h, f); err != nil {
			return false
		}
		have = hex.EncodeToString(h.Sum(nil))
		checked.Store(key, have)
	}
	return !strings.EqualFold(have.(string), strings.TrimSpace(sum))
}

// download writes url to w and checks its sha256. The sum came over the authenticated
// agent connection, so a hub with a self-signed certificate is accepted the second time
// round: the sum, not the certificate, vouches for the binary.
func download(ctx context.Context, url string, w io.WriteSeeker, want string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	get := func(c *http.Client) error {
		if _, err := w.Seek(0, io.SeekStart); err != nil {
			return err
		}
		if t, ok := w.(interface{ Truncate(int64) error }); ok {
			_ = t.Truncate(0)
		}
		r, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return err
		}
		resp, err := c.Do(r)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("downloading %s: %s", url, resp.Status)
		}
		h := sha256.New()
		n, err := io.Copy(io.MultiWriter(w, h), io.LimitReader(resp.Body, maxSize+1))
		if err != nil {
			return err
		}
		if n > maxSize {
			return errors.New("the download is too big for an agent binary")
		}
		if got := hex.EncodeToString(h.Sum(nil)); got != want {
			return fmt.Errorf("the download's checksum doesn't match the hub's (got %s)", got[:12])
		}
		return nil
	}
	err := get(http.DefaultClient)
	var certErr *tls.CertificateVerificationError
	if errors.As(err, &certErr) {
		insecure := &http.Client{Transport: &http.Transport{
			Proxy:           http.ProxyFromEnvironment,
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // integrity comes from the sha256
		}}
		err = get(insecure)
	}
	return err
}
