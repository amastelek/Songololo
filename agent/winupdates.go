package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/henrygd/beszel/internal/entities/system"
)

// Pending Windows updates (fork addition), asked of the Windows Update Agent, which uses
// Windows Update or the WSUS server the machine is set to. It only searches: nothing is
// downloaded or installed.

const (
	// how often Windows Update is asked; in between the search uses what Windows has cached
	windowsUpdatesOnline  = 12 * time.Hour
	windowsUpdatesTimeout = 20 * time.Minute
)

// Defender definitions come several times a day and install themselves, so they are left out.
const windowsUpdatesScript = `$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
[Console]::OutputEncoding = New-Object System.Text.UTF8Encoding($false)
$searcher = (New-Object -ComObject Microsoft.Update.Session).CreateUpdateSearcher()
$searcher.Online = $ONLINE
$found = $searcher.Search("IsInstalled=0 and IsHidden=0 and Type='Software'")
$list = @(foreach ($u in $found.Updates) {
  $ids = @(foreach ($c in $u.Categories) { [string]$c.CategoryID })
  if ($ids -contains 'e0789628-ce08-4437-be74-2495b842f43b') { continue }
  [pscustomobject]@{
    title = [string]$u.Title
    kb = [string](@(foreach ($k in $u.KBArticleIDs) { 'KB' + $k }) -join ' ')
    security = [bool]($ids -contains '0fa1201d-4330-4fa8-8ae9-b877473b6441')
  }
})
ConvertTo-Json -Compress -InputObject @{ updates = $list }
`

func newWindowsUpdatesCheck() packageUpdatesCheck {
	shell := "powershell.exe"
	if root := os.Getenv("SystemRoot"); root != "" {
		if p := filepath.Join(root, "System32", "WindowsPowerShell", "v1.0", shell); fileExists(p) {
			shell = p
		}
	}
	var lastOnline time.Time
	return func(ctx context.Context) (packageUpdatesResult, error) {
		// a first search can take far longer than a package manager
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), windowsUpdatesTimeout)
		defer cancel()
		search := func(online bool) (packageUpdatesResult, error) {
			script := strings.Replace(windowsUpdatesScript, "$ONLINE", fmt.Sprintf("$%t", online), 1)
			out, err := runPackageCommand(ctx, nil, shell, "-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", script)
			if err != nil {
				return packageUpdatesResult{}, err
			}
			return parseWindowsUpdates(out)
		}
		if time.Since(lastOnline) < windowsUpdatesOnline {
			return search(false)
		}
		result, err := search(true)
		if err != nil {
			// Windows Update out of reach: what Windows found itself
			return search(false)
		}
		lastOnline = time.Now()
		return result, nil
	}
}

func fileExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}

func parseWindowsUpdates(out string) (packageUpdatesResult, error) {
	var found struct {
		Updates []struct {
			Title    string `json:"title"`
			KB       string `json:"kb"`
			Security bool   `json:"security"`
		} `json:"updates"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(out, "\ufeff"))), &found); err != nil {
		return packageUpdatesResult{}, fmt.Errorf("windows update: %w", err)
	}
	result := packageUpdatesResult{packages: []system.PackageUpdate{}, securityKnown: true}
	for _, u := range found.Updates {
		result.packages = append(result.packages, system.PackageUpdate{Name: u.Title, Available: u.KB, Security: u.Security})
	}
	result.counts = []uint16{uint16(len(result.packages)), countSecurity(result.packages)}
	return result, nil
}
