package hub

import (
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"github.com/henrygd/beszel/internal/entities/monitor"
	"github.com/henrygd/beszel/internal/entities/snmp"
	"github.com/henrygd/beszel/internal/hub/features"
	"github.com/henrygd/beszel/internal/hub/utils"
	"github.com/henrygd/beszel/internal/oui"
)

// Every SNMP device gets a ping monitor, every minute, in a network monitor group for its
// type (fork addition). It is added after the first poll, when the type is known. Together
// with the SNMP status it gives the red, amber or green of the status display. Set
// DEVICE_PINGS=false on the hub to stop adding them.

const devicePingInterval = 60 // seconds

// deviceGroups are the group names per device type.
var deviceGroups = map[string]string{
	"router": "Routers", "firewall": "Firewalls", "switch": "Switches", "ap": "Access points",
	"pdu": "PDUs", "power": "Power distribution", "ups": "UPS", "meter": "Power meters",
	"cooling": "Cooling", "sensor": "Environment sensors", "gateway": "Gateways",
	"printer": "Printers", "camera": "Cameras", "storage": "Storage", "server": "Servers", "plc": "PLCs",
}

const otherDevices = "Other devices"

func deviceGroup(devType string) string {
	if g := deviceGroups[devType]; g != "" {
		return g
	}
	return otherDevices
}

func isDeviceGroup(name string) bool {
	for _, g := range deviceGroups {
		if g == name {
			return true
		}
	}
	return name == otherDevices
}

// runDevicePings adds and updates the ping monitors in the background.
func (h *Hub) runDevicePings(stop <-chan struct{}) {
	if v, _ := utils.GetEnv("DEVICE_PINGS"); strings.EqualFold(v, "false") || v == "0" {
		return
	}
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			if features.On(features.SNMP) {
				h.syncDevicePings(stop)
			}
		}
	}
}

type pingDevice struct {
	Id     string `db:"id"`
	System string `db:"system"`
	Name   string `db:"name"`
	Host   string `db:"host"`
	Ping   string `db:"ping"`
	Type   string `db:"devType"`
}

func (h *Hub) syncDevicePings(stop <-chan struct{}) {
	var devs []pingDevice
	err := h.DB().NewQuery(`
		SELECT d.id, d.system, COALESCE(d.name, '') AS name, COALESCE(d.host, '') AS host,
			COALESCE(d.ping, '') AS ping, COALESCE(n.devType, '') AS devType
		FROM snmp_devices d JOIN snmp_nodes n ON n.device = d.id AND n.system = d.system
		WHERE d.enabled AND d.host != '' AND n.polled > 0
		ORDER BY d.system, d.name`).All(&devs)
	if err != nil {
		slog.Error("Device pings", "err", err)
		return
	}
	added := 0
	for _, d := range devs {
		select {
		case <-stop:
			return
		default:
		}
		isNew, err := syncDevicePing(h, d)
		if err != nil {
			slog.Warn("Device ping", "device", d.Name, "host", d.Host, "err", err)
		}
		if isNew {
			added++
			time.Sleep(200 * time.Millisecond) // each new monitor probes right away
		}
	}
	if added > 0 {
		slog.Info("Ping monitors added for SNMP devices", "count", added)
	}
}

// syncDevicePing gives a device its monitor, or brings the monitor's name, group and address
// in line with the device. It reports whether a monitor was added.
func syncDevicePing(app core.App, d pingDevice) (bool, error) {
	host := strings.TrimSpace(d.Host)
	id := generateMonitorID(d.System, monitor.Config{Target: host, Protocol: "icmp"})
	mine := !strings.HasPrefix(d.Ping, "-")
	old := strings.TrimPrefix(d.Ping, "-")
	if old == id {
		rec, err := app.FindRecordById("network_monitors", id)
		if err != nil || !mine {
			return false, nil // deleted by the operator, or theirs
		}
		return false, updateDevicePing(app, rec, d)
	}

	added := false
	err := app.RunInTransaction(func(tx core.App) error {
		if old != "" && mine { // the device has another address now
			if rec, err := tx.FindRecordById("network_monitors", old); err == nil {
				if err := tx.Delete(rec); err != nil {
					return err
				}
			}
		}
		mark := id
		if existing, err := tx.FindRecordById("network_monitors", id); err == nil {
			// the operator pings it already: keep it as it is, but give it a group
			mark = "-" + id
			var n int
			_ = tx.DB().NewQuery("SELECT COUNT(*) FROM snmp_devices WHERE ping = {:p} AND id != {:d}").Bind(dbx.Params{"p": id, "d": d.Id}).Row(&n)
			if n == 0 && existing.GetString("group") == "" {
				group, err := monitorGroup(tx, d.System, deviceGroup(d.Type))
				if err != nil {
					return err
				}
				existing.Set("group", group)
				if err := tx.Save(existing); err != nil {
					return err
				}
			}
		} else {
			group, err := monitorGroup(tx, d.System, deviceGroup(d.Type))
			if err != nil {
				return err
			}
			col, err := tx.FindCachedCollectionByNameOrId("network_monitors")
			if err != nil {
				return err
			}
			rec := core.NewRecord(col)
			rec.Id = id
			rec.Set("system", d.System)
			rec.Set("name", freeMonitorName(tx, d, id))
			rec.Set("target", host)
			rec.Set("protocol", "icmp")
			rec.Set("interval", devicePingInterval)
			rec.Set("enabled", true)
			rec.Set("group", group)
			if err := tx.Save(rec); err != nil {
				return err
			}
			added = true
		}
		// not through the record: that would send the agent its device list again
		_, err := tx.DB().NewQuery("UPDATE snmp_devices SET ping = {:p} WHERE id = {:id}").Bind(dbx.Params{"p": mark, "id": d.Id}).Execute()
		return err
	})
	return added && err == nil, err
}

func updateDevicePing(app core.App, rec *core.Record, d pingDevice) error {
	changed := false
	if name := rec.GetString("name"); d.Name != "" && name != d.Name && name != d.Name+" ("+strings.TrimSpace(d.Host)+")" {
		rec.Set("name", freeMonitorName(app, d, rec.Id))
		changed = true
	}
	// a failed poll has no type; and a group the operator chose stays
	if d.Type != "" {
		if g, err := app.FindRecordById("network_monitor_groups", rec.GetString("group")); err == nil && isDeviceGroup(g.GetString("name")) && g.GetString("name") != deviceGroup(d.Type) {
			group, err := monitorGroup(app, d.System, deviceGroup(d.Type))
			if err != nil {
				return err
			}
			rec.Set("group", group)
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return app.Save(rec)
}

// freeMonitorName: names are unique per system.
func freeMonitorName(app core.App, d pingDevice, id string) string {
	host := strings.TrimSpace(d.Host)
	if d.Name == "" {
		return host
	}
	if taken, _ := app.FindFirstRecordByFilter("network_monitors", "system={:s} && name={:n} && id!={:id}",
		map[string]any{"s": d.System, "n": d.Name, "id": id}); taken != nil {
		return d.Name + " (" + host + ")"
	}
	return d.Name
}

func monitorGroup(app core.App, systemId, name string) (string, error) {
	if g, err := app.FindFirstRecordByFilter("network_monitor_groups", "system={:s} && name={:n}", map[string]any{"s": systemId, "n": name}); err == nil {
		return g.Id, nil
	}
	col, err := app.FindCachedCollectionByNameOrId("network_monitor_groups")
	if err != nil {
		return "", err
	}
	g := core.NewRecord(col)
	g.Set("system", systemId)
	g.Set("name", name)
	if err := app.Save(g); err != nil {
		return "", err
	}
	return g.Id, nil
}

// removeDevicePing deletes the monitor the hub made for a deleted device.
func removeDevicePing(app core.App, device *core.Record) {
	id := device.GetString("ping")
	if id == "" || strings.HasPrefix(id, "-") {
		return
	}
	if rec, err := app.FindRecordById("network_monitors", id); err == nil {
		if err := app.Delete(rec); err != nil {
			slog.Warn("Device ping", "device", device.GetString("name"), "err", err)
		}
	}
}

// ---------------------------------------------------------------- status display

const (
	statusRed   = "red"
	statusAmber = "amber"
	statusGreen = "green"
	statusNone  = "none" // no recent data

	pingLossAmber   = 5.0       // percent of the last hour's pings
	rebootAmber     = 3600      // seconds of uptime
	statusStale     = 15 * 60   // seconds without a poll, or three poll intervals
	pingsToGiveUpOn = int64(10) // unanswered from the start: the device doesn't answer pings
)

type deviceStatus struct {
	Id       string `json:"id" db:"id"`
	System   string `json:"system" db:"system"`
	Name     string `json:"name" db:"name"`
	Host     string `json:"host" db:"host"`
	Snmp     string `json:"status" db:"status"`
	Type     string `json:"devType" db:"devType"`
	Profiles string `json:"profiles" db:"profiles"`
	Vendor   string `json:"vendor" db:"vendor"`
	Model    string `json:"model" db:"model"`
	Descr    string `json:"sysDescr" db:"sysDescr"`
	Serial   string `json:"serial" db:"serial"`
	BaseMac  string `json:"base_mac" db:"base_mac"`
	Uptime   int64  `json:"uptime" db:"uptime"` // seconds, of the last poll
	Device   string `json:"device" db:"device"`
	Location string `json:"location" db:"location"`
	Placed   bool   `json:"placed,omitempty" db:"placed"` // location given by hand
	Icon     string `json:"icon,omitempty" db:"-"`        // of the vendor

	Rag     string   `json:"rag" db:"-"`
	Reasons []string `json:"reasons,omitempty" db:"-"`
	Ping    *pingUp  `json:"ping,omitempty" db:"-"`

	Polled   int64  `json:"-" db:"polled"`
	Interval int64  `json:"-" db:"interval"`
	Monitor  string `json:"-" db:"monitor"`
	Every    int64  `json:"-" db:"every"`  // seconds between pings
	Since    int64  `json:"-" db:"since"`  // when the monitor was made, unix seconds
	Alarms   int    `json:"-" db:"alarms"` // critical sensor alarms
	Alarm    string `json:"-" db:"alarm"`  // one of them
}

// pingUp is how a device answers its pings.
type pingUp struct {
	Ok    bool     `json:"ok"`              // the last one was answered
	Never bool     `json:"never,omitempty"` // it doesn't answer pings at all
	Us    int64    `json:"us,omitempty"`    // average response time of the last hour
	Hour  *float64 `json:"hour,omitempty"`  // percent answered
	Day   *float64 `json:"day,omitempty"`
	Month *float64 `json:"month,omitempty"`
}

// rate works out the colour: red when the device is gone, amber when something is off.
func (d *deviceStatus) rate(now time.Time) {
	stale := max(int64(statusStale), 3*d.Interval)
	if d.Polled == 0 || now.Unix()-d.Polled/1000 > stale || (d.Snmp != snmp.StatusUp && d.Snmp != snmp.StatusDown) {
		d.Rag, d.Reasons = statusNone, []string{"No recent poll"}
		return
	}
	ping := d.Ping
	if ping != nil && ping.Never {
		ping = nil
	}
	switch {
	case d.Snmp == snmp.StatusDown && (ping == nil || !ping.Ok):
		d.Rag, d.Reasons = statusRed, []string{"Down"}
		return
	case d.Snmp == snmp.StatusDown:
		d.Reasons = append(d.Reasons, "Answers pings but not SNMP")
	case ping != nil && !ping.Ok:
		d.Reasons = append(d.Reasons, "Answers SNMP but not the last ping")
	}
	if ping != nil && ping.Ok && ping.Hour != nil && 100-*ping.Hour >= pingLossAmber {
		d.Reasons = append(d.Reasons, "Losing pings")
	}
	if d.Snmp == snmp.StatusUp && d.Uptime > 0 && d.Uptime < rebootAmber {
		d.Reasons = append(d.Reasons, "Restarted in the last hour")
	}
	if d.Alarms == 1 {
		d.Reasons = append(d.Reasons, d.Alarm)
	} else if d.Alarms > 1 {
		d.Reasons = append(d.Reasons, fmt.Sprintf("%d critical sensor alarms", d.Alarms))
	}
	d.Rag = statusGreen
	if len(d.Reasons) > 0 {
		d.Rag = statusAmber
	}
}

// deviceStatusRoute answers GET /api/beszel/device-status: every polled device the user can
// see with its colour, uptime and pings.
func (h *Hub) deviceStatusRoute(e *core.RequestEvent) error {
	list, err := deviceStatuses(h, time.Now())
	if err != nil {
		return e.InternalServerError("", err)
	}
	allowed := map[string]bool{}
	out := make([]*deviceStatus, 0, len(list))
	for _, d := range list {
		ok, seen := allowed[d.System]
		if !seen {
			system, err := h.sm.GetSystem(d.System)
			ok = err == nil && system.HasUser(e.App, e.Auth)
			allowed[d.System] = ok
		}
		if ok {
			if d.Vendor != "" {
				d.Icon = oui.IconFor("", d.Vendor, d.Vendor)
			}
			out = append(out, d)
		}
	}
	return e.JSON(http.StatusOK, out)
}

func deviceStatuses(app core.App, now time.Time) ([]*deviceStatus, error) {
	var list []*deviceStatus
	if err := app.DB().NewQuery(`
		SELECT n.id, n.system, n.name, n.host, n.status, n.devType, n.profiles, n.vendor, n.model, n.sysDescr,
			COALESCE(n.serial, '') AS serial, COALESCE(n.base_mac, '') AS base_mac, CAST(n.uptime AS INTEGER) AS uptime,
			n.device, COALESCE(n.location, '') AS location, COALESCE(d.location, '') != '' AS placed,
			n.polled, COALESCE(d.interval, 0) AS interval, COALESCE(m.id, '') AS monitor, COALESCE(m.interval, 0) AS every,
			COALESCE(CAST(strftime('%s', substr(m.created, 1, 19)) AS INTEGER), 0) AS since,
			COALESCE(a.alarms, 0) AS alarms, COALESCE(a.alarm, '') AS alarm
		FROM snmp_nodes n
		LEFT JOIN snmp_devices d ON d.id = n.device
		LEFT JOIN network_monitors m ON m.id = LTRIM(COALESCE(d.ping, ''), '-') AND m.enabled
		LEFT JOIN (SELECT system, device, COUNT(*) AS alarms, MIN(label || ': ' || status) AS alarm
			FROM sensor_alarms WHERE cleared = 0 AND severity = 'critical' GROUP BY system, device) a ON a.device = n.device AND a.system = n.system`).All(&list); err != nil {
		return nil, err
	}
	const pinged = "monitor IN (SELECT LTRIM(ping, '-') FROM snmp_devices WHERE COALESCE(ping, '') != '')"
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
		WHERE ` + pinged + ` AND (type IN ('20m', '480m') OR (type = '1m' AND created > {:hour}))
		GROUP BY monitor, type`).Bind(dbx.Params{"hour": now.Add(-time.Hour).UnixMilli()}).All(&sums); err != nil {
		return nil, err
	}
	var lasts []struct {
		Monitor string `db:"monitor"`
		OK      int64  `db:"ok"`
		At      int64  `db:"at"`
	}
	// with MAX, SQLite takes the other columns from the row that has it
	if err := app.DB().NewQuery(`SELECT monitor, success_count AS ok, MAX(created) AS at FROM network_monitor_stats
		WHERE ` + pinged + ` AND type = '1m' GROUP BY monitor`).All(&lasts); err != nil {
		return nil, err
	}

	pings := map[string]*pingUp{}
	at := map[string]int64{}
	for _, l := range lasts {
		pings[l.Monitor], at[l.Monitor] = &pingUp{Ok: l.OK > 0}, l.At
	}
	answered, sent := map[string]int64{}, map[string]int64{}
	for _, r := range sums {
		p := pings[r.Monitor]
		if p == nil || r.Total <= 0 {
			continue
		}
		answered[r.Monitor] += r.OK
		percent := float64(r.OK) / float64(r.Total) * 100
		switch r.Type {
		case "1m":
			sent[r.Monitor], p.Hour = r.Total, &percent
			if r.OK > 0 {
				p.Us = r.Us / r.OK
			}
		case "20m":
			p.Day = &percent
		case "480m":
			p.Month = &percent
		}
	}
	for _, d := range list {
		if p := pings[d.Monitor]; p != nil && now.UnixMilli()-at[d.Monitor] < max(5*60, 3*d.Every)*1000 {
			p.Never = answered[d.Monitor] == 0 && sent[d.Monitor] >= pingsToGiveUpOn
			// a longer period says nothing while the monitor is younger than the shorter one
			if age := now.Unix() - d.Since; age < 3600 {
				p.Day, p.Month = nil, nil
			} else if age < 24*3600 {
				p.Month = nil
			}
			d.Ping = p
		}
		d.rate(now)
	}
	return list, nil
}
