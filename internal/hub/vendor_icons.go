package hub

import (
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"github.com/henrygd/beszel/internal/hub/vendoricons"
)

// Vendor icons for the Nodes app. Built in: NeDi's img/oui set (internal/hub/vendoricons),
// by the code stored on each node (ubi.png). Your own files in <data dir>/vendor-icons,
// or the folder VENDOR_ICON_DIR names, take precedence: name them after the vendor as the
// Nodes app shows it, lower case with dashes (ubiquiti.svg, hewlett-packard.webp), or
// after a NeDi code to replace that icon (ubi.png). Vendors with neither get a badge.

var reIconFile = regexp.MustCompile(`^([a-z0-9][a-z0-9-]{0,63})\.(svg|png|webp|jpg|jpeg|gif)$`)

// built-in NeDi icon names have capitals in a few cases (Snom.png)
var reBuiltinIcon = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,31}\.png$`)

func (h *Hub) vendorIconDir() string {
	if d := os.Getenv("VENDOR_ICON_DIR"); d != "" {
		return d
	}
	return filepath.Join(h.DataDir(), "vendor-icons")
}

// listVendorIcons returns {"icons": {"ubiquiti": "ubiquiti.svg", ...}}.
func (h *Hub) listVendorIcons(e *core.RequestEvent) error {
	icons := map[string]string{}
	entries, _ := os.ReadDir(h.vendorIconDir())
	for _, en := range entries {
		if m := reIconFile.FindStringSubmatch(strings.ToLower(en.Name())); m != nil && !en.IsDir() && en.Name() == strings.ToLower(en.Name()) {
			if _, dup := icons[m[1]]; !dup || m[2] == "svg" {
				icons[m[1]] = en.Name()
			}
		}
	}
	e.Response.Header().Set("Cache-Control", "private, max-age=300")
	return e.JSON(http.StatusOK, map[string]any{"icons": icons})
}

// serveVendorIcon serves one icon file. Public, so <img> tags can load it.
func (h *Hub) serveVendorIcon(e *core.RequestEvent) error {
	name := e.Request.PathValue("file")
	hd := e.Response.Header()
	path := filepath.Join(h.vendorIconDir(), name)
	fi, err := os.Stat(path)
	if !reIconFile.MatchString(name) || err != nil || fi.IsDir() || fi.Size() > 512<<10 {
		// not in the user's folder: the built-in set
		if !reBuiltinIcon.MatchString(name) {
			return e.NotFoundError("", nil)
		}
		b, err := vendoricons.FS.ReadFile("oui/" + name)
		if err != nil {
			return e.NotFoundError("", nil)
		}
		hd.Set("Cache-Control", "public, max-age=604800")
		hd.Set("X-Content-Type-Options", "nosniff")
		return e.Blob(http.StatusOK, "image/png", b)
	}
	hd.Set("Cache-Control", "public, max-age=86400")
	hd.Set("X-Content-Type-Options", "nosniff")
	// SVG files can carry script; never run it, even if opened directly
	hd.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	if strings.HasSuffix(name, ".svg") {
		hd.Set("Content-Type", "image/svg+xml")
	}
	http.ServeFile(e.Response, e.Request, path)
	return nil
}
