package hub

import (
	"log/slog"
	"net/http"
	"strings"
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"github.com/henrygd/beszel/internal/entities/monitor"
	"github.com/henrygd/beszel/internal/entities/snmp"
	"github.com/henrygd/beszel/internal/hub/features"
	"github.com/henrygd/beszel/internal/oui"
)

// The cameras among the nodes, by maker, get a ping every 5 minutes in the network monitor
// group Cameras, and a red, amber or green of their own on the home page (fork addition).

const (
	cameraPingInterval = 300  // seconds
	cameraLossAmber    = 25.0 // percent of the last hour's pings: 3 of 12
)

// cameraVendors is the list of camera makers for a query; none has a quote in its name.
var cameraVendors = "'" + strings.Join(oui.CameraMakers(), "', '") + "'"

// cameraNodes has the cameras with an address. When a camera is replaced by one with the same
// address the old node stays for a while: the one seen last counts.
var cameraNodes = `FROM network_nodes n
	WHERE n.vendor IN (` + cameraVendors + `) AND COALESCE(n.ip, '') != '' AND n.ip NOT LIKE 'fe80:%' AND COALESCE(n.system, '') != ''
	AND NOT EXISTS (SELECT 1 FROM network_nodes o WHERE o.ip = n.ip AND o.system = n.system AND o.mac != n.mac
		AND (o.last_seen > n.last_seen + 3600000 OR (o.last_seen >= n.last_seen - 3600000 AND o.mac < n.mac AND o.vendor IN (` + cameraVendors + `))))`

type camera struct {
	Mac     string `db:"mac"`
	System  string `db:"system"`
	Vendor  string `db:"vendor"`
	Host    string `db:"ip"`
	Comment string `db:"comment"` // from the Nodes app
}

func (c *camera) name() string {
	if s := []rune(strings.Join(strings.Fields(c.Comment), " ")); len(s) > 0 {
		return string(s[:min(len(s), 80)])
	}
	return c.Vendor + " " + c.Host
}

func (h *Hub) syncCameraPings(stop <-chan struct{}) {
	var cams []camera
	if err := h.DB().NewQuery(`SELECT n.mac, n.system, n.vendor, n.ip,
		COALESCE((SELECT text FROM comments WHERE key = 'node|' || n.mac), '') AS comment ` + cameraNodes + ` ORDER BY n.system, n.vendor, n.ip`).All(&cams); err != nil {
		slog.Error("Camera pings", "err", err)
		return
	}
	added := 0
	for _, c := range cams {
		select {
		case <-stop:
			return
		default:
		}
		isNew, err := syncCameraPing(h, c)
		if err != nil {
			slog.Warn("Camera ping", "camera", c.Mac, "host", c.Host, "err", err)
		}
		if isNew {
			added++
			time.Sleep(200 * time.Millisecond) // each new monitor probes right away
		}
	}
	if added > 0 {
		slog.Info("Ping monitors added for cameras", "count", added)
	}
	removeCameraPings(h)
}

// syncCameraPing gives a camera its monitor, and lets it follow the camera's address and
// comment. It reports whether a monitor was added.
func syncCameraPing(app core.App, c camera) (bool, error) {
	id := generateMonitorID(c.System, monitor.Config{Target: c.Host, Protocol: "icmp"})
	link, err := app.FindFirstRecordByData("camera_pings", "mac", c.Mac)
	if err != nil {
		col, err := app.FindCachedCollectionByNameOrId("camera_pings")
		if err != nil {
			return false, err
		}
		link = core.NewRecord(col)
		link.Set("mac", c.Mac)
	}
	mark := link.GetString("ping")
	mine := !strings.HasPrefix(mark, "-")
	old := strings.TrimPrefix(mark, "-")
	d := pingDevice{System: c.System, Name: c.name(), Host: c.Host}
	if old == id {
		rec, err := app.FindRecordById("network_monitors", id)
		// deleted by the operator, theirs, or renamed by them
		if err != nil || !mine || rec.GetString("name") != link.GetString("name") {
			return false, nil
		}
		name := freeMonitorName(app, d, id)
		if name == rec.GetString("name") {
			return false, nil
		}
		return false, app.RunInTransaction(func(tx core.App) error {
			rec.Set("name", name)
			if err := tx.Save(rec); err != nil {
				return err
			}
			link.Set("name", name)
			return tx.Save(link)
		})
	}

	added := false
	err = app.RunInTransaction(func(tx core.App) error {
		wanted := true
		if old != "" && mine { // the camera has another address now
			if rec, err := tx.FindRecordById("network_monitors", old); err == nil {
				if err := tx.Delete(rec); err != nil {
					return err
				}
			} else {
				wanted = false // the operator deleted it: that goes for the camera, not the address
			}
		}
		link.Set("ping", id)
		if existing, err := tx.FindRecordById("network_monitors", id); err == nil {
			link.Set("ping", "-"+id) // pinged already: keep it as it is, but give it a group
			if existing.GetString("group") == "" {
				group, err := monitorGroup(tx, c.System, deviceGroups["camera"])
				if err != nil {
					return err
				}
				existing.Set("group", group)
				if err := tx.Save(existing); err != nil {
					return err
				}
			}
		} else if wanted {
			group, err := monitorGroup(tx, c.System, deviceGroups["camera"])
			if err != nil {
				return err
			}
			rec, err := newPingMonitor(tx, d, id, group, cameraPingInterval)
			if err != nil {
				return err
			}
			link.Set("name", rec.GetString("name"))
			added = true
		}
		return tx.Save(link)
	})
	return added && err == nil, err
}

// removeCameraPings removes the monitors of cameras the Nodes app has forgotten.
func removeCameraPings(app core.App) {
	links, err := app.FindRecordsByFilter("camera_pings", "", "", 0, 0)
	if err != nil {
		return
	}
	var macs []string
	if app.DB().Select("mac").From("network_nodes").Column(&macs) != nil || len(macs) == 0 {
		return
	}
	known := make(map[string]bool, len(macs))
	for _, mac := range macs {
		known[mac] = true
	}
	for _, link := range links {
		if known[link.GetString("mac")] {
			continue
		}
		removeDevicePing(app, link)
		if err := app.Delete(link); err != nil {
			slog.Warn("Camera ping", "camera", link.GetString("mac"), "err", err)
		}
	}
}

// ---------------------------------------------------------------- status display

// rateCamera works out the colour from the pings alone. One lost ping isn't down yet.
func (d *deviceStatus) rateCamera(p *pingHistory) {
	switch {
	case p == nil:
		d.Rag, d.Reasons = statusNone, []string{"No recent ping"}
	case p.answered == 0:
		d.Rag, d.Reasons = statusNone, []string{"Hasn't answered a ping yet"}
	case !p.up.Ok && !p.before:
		d.Rag, d.Reasons = statusRed, []string{"Down"}
	case !p.up.Ok:
		d.Rag, d.Reasons = statusAmber, []string{"Missed the last ping"}
	case p.up.Hour != nil && 100-*p.up.Hour >= cameraLossAmber:
		d.Rag, d.Reasons = statusAmber, []string{"Losing pings"}
	default:
		d.Rag = statusGreen
	}
	if p != nil && p.answered > 0 {
		d.Ping = p.up
	}
}

func cameraStatuses(app core.App, now time.Time) ([]*deviceStatus, error) {
	var list []*deviceStatus
	if err := app.DB().NewQuery(`
		SELECT c.id, m.system, m.name, m.target AS host, n.vendor, n.mac AS base_mac, n.icon,
			EXISTS (SELECT 1 FROM iot_devices i WHERE i.mac = n.mac AND i.status = 'ok') AS readable,
			TRIM(COALESCE(n.device_name, '') || ' ' || COALESCE(n.port, '')) AS location,
			m.id AS monitor, m.interval AS every,
			COALESCE(CAST(strftime('%s', substr(m.created, 1, 19)) AS INTEGER), 0) AS since
		FROM camera_pings c
		JOIN network_nodes n ON n.mac = c.mac
		JOIN network_monitors m ON m.id = LTRIM(c.ping, '-') AND m.enabled
		GROUP BY m.id`).All(&list); err != nil {
		return nil, err
	}
	pings, err := pingHistories(app, "SELECT LTRIM(ping, '-') FROM camera_pings", now)
	if err != nil {
		return nil, err
	}
	for _, d := range list {
		d.Snmp, d.Type = snmp.StatusUp, "camera"
		d.Readable = d.Readable && features.On(features.IOT)
		d.rateCamera(pings.of(d, now))
	}
	return list, nil
}

// iotStatusRoute answers GET /api/beszel/iot-status: the cameras the user can see.
func (h *Hub) iotStatusRoute(e *core.RequestEvent) error {
	list, err := cameraStatuses(h, time.Now())
	if err != nil {
		return e.InternalServerError("", err)
	}
	mine := h.ownSystems(e.Auth)
	out := make([]*deviceStatus, 0, len(list))
	for _, d := range list {
		if mine(d.System) {
			if d.Icon == "" {
				d.Icon = oui.IconFor("", d.Vendor, d.Vendor)
			}
			out = append(out, d)
		}
	}
	return e.JSON(http.StatusOK, out)
}

// ---------------------------------------------------------------- pings of a set of monitors

// pingHistory is how a monitor's target answers.
type pingHistory struct {
	up       *pingUp
	before   bool  // the ping before the last one was answered
	answered int64 // in the last 30 days
	hourly   int64 // sent in the last hour
	hourlyOK int64
	at       int64
}

type pingSet map[string]*pingHistory

// of returns the history of a device's monitor, or nil when it isn't recent.
func (s pingSet) of(d *deviceStatus, now time.Time) *pingHistory {
	p := s[d.Monitor]
	if p == nil || now.UnixMilli()-p.at >= max(5*60, 3*d.Every)*1000 {
		return nil
	}
	// a longer period says nothing while the monitor is younger than the shorter one
	if age := now.Unix() - d.Since; age < 3600 {
		p.up.Day, p.up.Month = nil, nil
	} else if age < 24*3600 {
		p.up.Month = nil
	}
	return p
}

// pingHistories reads the monitors that the query returns the ids of.
func pingHistories(app core.App, monitors string, now time.Time) (pingSet, error) {
	in := "monitor IN (" + monitors + ")"
	var lasts []struct {
		Monitor string `db:"monitor"`
		OK      int64  `db:"ok"`
		At      int64  `db:"at"`
		N       int    `db:"n"`
	}
	if err := app.DB().NewQuery(`SELECT * FROM (SELECT monitor, success_count AS ok, created AS at,
			ROW_NUMBER() OVER (PARTITION BY monitor ORDER BY created DESC) AS n
		FROM network_monitor_stats WHERE ` + in + ` AND type = '1m') WHERE n <= 2 ORDER BY n`).All(&lasts); err != nil {
		return nil, err
	}
	out := pingSet{}
	for _, l := range lasts {
		if l.N == 1 {
			// with no earlier one, that isn't held against it
			out[l.Monitor] = &pingHistory{up: &pingUp{Ok: l.OK > 0}, before: true, at: l.At}
		} else if p := out[l.Monitor]; p != nil {
			p.before = l.OK > 0
		}
	}
	var sums []struct {
		Monitor string `db:"monitor"`
		Type    string `db:"type"`
		OK      int64  `db:"ok"`
		Total   int64  `db:"total"`
		Us      int64  `db:"us"`
	}
	if err := app.DB().NewQuery(`
		SELECT monitor, type, SUM(success_count) AS ok, SUM(total_count) AS total, CAST(SUM(res_sum) AS INTEGER) AS us
		FROM network_monitor_stats
		WHERE ` + in + ` AND (type IN ('20m', '480m') OR (type = '1m' AND created > {:hour}))
		GROUP BY monitor, type`).Bind(dbx.Params{"hour": now.Add(-time.Hour).UnixMilli()}).All(&sums); err != nil {
		return nil, err
	}
	for _, r := range sums {
		p := out[r.Monitor]
		if p == nil || r.Total <= 0 {
			continue
		}
		p.answered += r.OK
		percent := float64(r.OK) / float64(r.Total) * 100
		switch r.Type {
		case "1m":
			p.hourly, p.hourlyOK, p.up.Hour = r.Total, r.OK, &percent
			if r.OK > 0 {
				p.up.Us = r.Us / r.OK
			}
		case "20m":
			p.up.Day = &percent
		case "480m":
			p.up.Month = &percent
		}
	}
	return out, nil
}
