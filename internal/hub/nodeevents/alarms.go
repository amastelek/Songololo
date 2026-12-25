package nodeevents

import (
	"cmp"
	"encoding/json"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"github.com/henrygd/beszel/internal/entities/snmp"
	"github.com/henrygd/beszel/internal/hub/features"
)

// Sensor alarms (fork addition): what an SNMP device says is wrong with its sensors, power
// supplies, fans and batteries, and sensors that stop reporting. The sensors ticker shows
// them; critical ones are also sent as notifications.

const (
	alarmCollection = "sensor_alarms"

	Critical = "critical"
	Warning  = "warning"

	alarmKeep = 30 * 24 * time.Hour
	// an alarm is over after this long without it, so one on the edge doesn't come and go
	clearAfter = 5 * time.Minute
	clearPolls = 3
	// a sensor absent for this long is reported, and forgotten after a day
	sensorMissingAfter = 15 * time.Minute
	sensorForgetAfter  = 24 * time.Hour
	// a device's less urgent alarms are gathered into one message per this long
	messageEvery = 15 * time.Minute
	// and the same one is sent again only after this
	repeatAfter = time.Hour

	missingSuffix = "?missing"
)

// Alarm kinds, for grouping.
const (
	kindFire     = "fire"
	kindWater    = "water"
	kindBattery  = "battery"
	kindPower    = "power"
	kindTemp     = "temperature"
	kindHumidity = "humidity"
	kindFan      = "fan"
	kindLoad     = "load"
	kindMissing  = "missing"
	kindOther    = "other"
)

var (
	reFire  = regexp.MustCompile(`(?i)\b(vesda|fire|smoke)`)
	reWater = regexp.MustCompile(`(?i)\b(flood|leak)|water (under|detect|alarm|leak|sensor)|high water|\brope\b`)
	rePower = regexp.MustCompile(`(?i)\bpsu|power supply|lost power|loss of power|power source|input power`)
	reFan   = regexp.MustCompile(`(?i)\bfans?\b|airflow|\bblower`)
	// readings of a fixed set of sensors: one that isn't there any more is worth knowing.
	// Others come and go with modules, SSIDs and the like.
	reFixed = regexp.MustCompile(`^(ak\.[ths]\.|cs\.t\.|es\.|ups\.(battery|source|charge|temp))`)
)

func alarmKind(m snmp.Metric) string {
	unit := strings.ToUpper(strings.TrimPrefix(m.Unit, "°"))
	text := m.Label
	switch {
	case reFire.MatchString(text):
		return kindFire
	case reWater.MatchString(text), strings.HasPrefix(m.Key, "ak.s.") && strings.Contains(strings.ToLower(text), "water"):
		return kindWater
	case strings.Contains(strings.ToLower(m.Status), "overload"):
		return kindLoad
	case strings.HasPrefix(m.Key, "ups."):
		return kindBattery
	case unit == "C" || unit == "F" || strings.Contains(strings.ToLower(text), "temp"):
		return kindTemp
	case unit == "%RH" || strings.Contains(strings.ToLower(text), "humidity"):
		return kindHumidity
	case rePower.MatchString(text), strings.HasPrefix(m.Key, "cs.p."), strings.HasPrefix(m.Key, "cs.fru."), strings.HasPrefix(m.Key, "mt.psu"):
		return kindPower
	case reFan.MatchString(text):
		return kindFan
	}
	return kindOther
}

// urgent alarms are sent at once and every time.
func urgent(kind string) bool {
	return kind == kindFire || kind == kindWater || kind == kindPower || kind == kindBattery
}

// alarmSeverity reads a metric's status: "" when all is well or not known.
func alarmSeverity(status string) string {
	s := strings.ToLower(status)
	switch {
	case strings.Contains(s, "critical"), strings.Contains(s, "alarm"):
		return Critical
	case strings.Contains(s, "warning"), strings.Contains(s, "error"):
		return Warning
	}
	return ""
}

func alarmValue(m snmp.Metric) string {
	if m.Text == "active" || (m.Text != "" && strings.Contains(m.Status, ",")) {
		return "" // the status says it already: "Critical, on battery"
	}
	if m.Text != "" || m.Value == nil {
		return m.Text
	}
	v := strconv.FormatFloat(*m.Value, 'f', 1, 64)
	v = strings.TrimSuffix(v, ".0")
	switch m.Unit {
	case "":
		if strings.HasPrefix(m.Key, "ak.s.") {
			return "" // the 0 or 1 of a contact says nothing
		}
		return v
	case "C", "F":
		return v + " °" + m.Unit
	}
	return v + " " + m.Unit
}

// endsWithout reports whether an alarm that isn't in a poll is over: those are only listed
// while they last. The device must have answered the rest of the question.
func endsWithout(key string, polled map[string]snmp.Metric) bool {
	if strings.HasPrefix(key, "lgc.") {
		_, ok := polled["lgc.count"]
		return ok
	}
	if strings.HasPrefix(key, "ups.al.") {
		_, ok := polled["ups.source"]
		return ok
	}
	return false
}

type alarm struct {
	Id       string `db:"id"`
	Device   string `db:"device"`
	Name     string `db:"name"`
	Key      string `db:"key"`
	Label    string `db:"label"`
	Kind     string `db:"kind"`
	Severity string `db:"severity"`
	Status   string `db:"status"`
	Value    string `db:"value"`
	Started  int64  `db:"started"`
	Cleared  int64  `db:"cleared"`
	Notified int64  `db:"notified"`
}

func (a *alarm) line() string {
	s := a.Label
	if a.Value != "" {
		s += ": " + a.Value
	}
	if a.Status != "" {
		s += " (" + a.Status + ")"
	}
	return s
}

type quiet struct {
	since int64
	polls int
}

type alarmDevice struct {
	id      string // identity, kept while a poll can't read the serial number
	polled  int64
	sensors map[string]*sensor
}

type sensor struct {
	metric snmp.Metric
	absent quiet
}

// Alarms follows the alarms of all devices.
type Alarms struct {
	// Send delivers a notification to the users of a system. It is called in the background.
	Send func(systemId, title, message string)
	Now  func() time.Time

	mu      sync.Mutex
	devices map[string]*alarmDevice // system|device
	calm    map[string]*quiet       // alarm id -> without it since
	sent    map[string]int64        // system|device -> last message
	over    map[string][]*alarm     // system|device -> ended, not told yet
	pruned  int64
}

func NewAlarms(send func(systemId, title, message string)) *Alarms {
	return &Alarms{Send: send, Now: time.Now, devices: map[string]*alarmDevice{}, calm: map[string]*quiet{}, sent: map[string]int64{}, over: map[string][]*alarm{}}
}

// Poll handles an agent's nodes. Like Watcher.Poll it runs inside the update transaction,
// before the stored snapshot is replaced. What is open is read from the database each time.
func (al *Alarms) Poll(app core.App, systemId string, nodes []*snmp.Node) {
	if !features.On(features.SNMP) {
		return
	}
	al.mu.Lock()
	defer al.mu.Unlock()
	if err := al.poll(app, systemId, nodes, al.Now().UnixMilli()); err != nil {
		slog.Error("Sensor alarms", "err", err)
	}
}

func (al *Alarms) poll(app core.App, systemId string, nodes []*snmp.Node, now int64) error {
	var open []*alarm
	if err := app.DB().Select("id", "device", "name", "key", "label", "kind", "severity", "status", "value", "started", "cleared", "notified").
		From(alarmCollection).Where(dbx.HashExp{"system": systemId, "cleared": 0}).All(&open); err != nil {
		return err
	}
	here := map[string]bool{}
	for _, n := range nodes {
		if n == nil || n.ID == "" {
			continue
		}
		here[n.ID] = true
		k := systemId + "|" + n.ID
		d := al.devices[k]
		if d == nil {
			d = &alarmDevice{id: k, sensors: storedSensors(app, systemId, n.ID)}
			al.devices[k] = d
		}
		if n.Status != snmp.StatusUp || n.Polled == 0 || n.Polled == d.polled {
			continue // no answer says nothing about the alarms
		}
		d.polled = n.Polled
		if id := identity(systemId, n); id != k {
			d.id = id
		}
		var err error
		if open, err = al.device(app, systemId, d, n, open, now); err != nil {
			return err
		}
		if err := al.notify(app, systemId, n, open, now); err != nil {
			return err
		}
	}

	// devices no longer polled take their alarms with them
	var on map[string]bool
	for _, a := range open {
		if here[a.Device] || a.Cleared != 0 {
			continue
		}
		if on == nil {
			on = map[string]bool{}
			var ids []string
			if err := app.DB().Select("id").From("snmp_devices").Where(dbx.HashExp{"system": systemId, "enabled": true}).Column(&ids); err != nil {
				return err
			}
			for _, id := range ids {
				on[id] = true
			}
		}
		if !on[a.Device] {
			if err := al.clear(app, a, now); err != nil {
				return err
			}
			delete(al.devices, systemId+"|"+a.Device)
		}
	}
	if now-al.pruned > time.Hour.Milliseconds() {
		al.pruned = now
		_, _ = app.DB().Delete(alarmCollection, dbx.NewExp("cleared > 0 AND cleared < {:c}", dbx.Params{"c": now - alarmKeep.Milliseconds()})).Execute()
	}
	return nil
}

// storedSensors are the sensors of the last snapshot, so one lost during a hub restart is
// noticed.
func storedSensors(app core.App, systemId, device string) map[string]*sensor {
	out := map[string]*sensor{}
	var raw string
	if err := app.DB().Select("COALESCE(metrics, '')").From("snmp_nodes").Where(dbx.HashExp{"system": systemId, "device": device}).Row(&raw); err != nil {
		return out
	}
	var ms []snmp.Metric
	_ = json.Unmarshal([]byte(raw), &ms)
	for _, m := range ms {
		if reFixed.MatchString(m.Key) {
			out[m.Key] = &sensor{metric: m}
		}
	}
	return out
}

func (al *Alarms) device(app core.App, systemId string, d *alarmDevice, n *snmp.Node, open []*alarm, now int64) ([]*alarm, error) {
	// the same physical device can be polled at more than one address: one alarm is enough
	mine := map[string]*alarm{}
	for _, a := range open {
		if a.Cleared != 0 {
			continue
		}
		other := al.devices[systemId+"|"+a.Device]
		if a.Device == n.ID || (other != nil && other.id == d.id) {
			mine[a.Key] = a
		}
	}
	raise := func(m snmp.Metric, key, kind, severity, status, value string) error {
		a := mine[key]
		if a != nil {
			delete(al.calm, a.Id)
			if a.Severity == severity && a.Status == status && a.Value == value && a.Name == label(n) && a.Label == m.Label {
				return nil
			}
			if severity == Critical && a.Severity != Critical {
				a.Notified = 0
			}
			changed := a.Severity != severity
			a.Severity, a.Status, a.Value, a.Name, a.Label = severity, status, value, label(n), m.Label
			return store(app, systemId, a, changed)
		}
		a = &alarm{Device: n.ID, Name: label(n), Key: key, Label: m.Label, Kind: kind, Severity: severity, Status: status, Value: value, Started: now}
		mine[key] = a
		open = append(open, a)
		return store(app, systemId, a, true)
	}

	polled := make(map[string]snmp.Metric, len(n.Metrics))
	for _, m := range n.Metrics {
		polled[m.Key] = m
		if strings.HasPrefix(m.Key, "ak.s.") && m.Status == "High critical" {
			m.Status = "Critical" // a contact shares the codes of the sensors, but has no high or low
		}
		if severity := alarmSeverity(m.Status); severity != "" {
			if err := raise(m, m.Key, alarmKind(m), severity, m.Status, alarmValue(m)); err != nil {
				return open, err
			}
		}
		if reFixed.MatchString(m.Key) {
			d.sensors[m.Key] = &sensor{metric: m}
		}
	}

	for key, s := range d.sensors {
		if _, ok := polled[key]; ok {
			continue
		}
		if s.absent.polls++; s.absent.polls == 1 {
			s.absent.since = now
		}
		away := time.Duration(now-s.absent.since) * time.Millisecond
		switch {
		case away >= sensorForgetAfter:
			delete(d.sensors, key) // taken away for good
			for _, k := range []string{key, key + missingSuffix} {
				if a := mine[k]; a != nil {
					if err := al.clear(app, a, now); err != nil {
						return open, err
					}
				}
			}
		case away >= sensorMissingAfter && s.absent.polls >= clearPolls:
			if err := raise(s.metric, key+missingSuffix, kindMissing, Warning, "Not reporting", ""); err != nil {
				return open, err
			}
		}
	}

	for key, a := range mine {
		if a.Cleared != 0 {
			continue
		}
		base, missing := strings.CutSuffix(key, missingSuffix)
		m, there := polled[base]
		switch {
		case missing && !there:
			delete(al.calm, a.Id)
			continue
		case !missing && there && alarmSeverity(m.Status) != "":
			continue
		case !missing && !there && !endsWithout(key, polled):
			// nothing heard: it goes on, but not for ever when the part was taken out
			if d.sensors[base] != nil || !al.settled(a.Id, now, sensorForgetAfter) {
				continue
			}
			if err := al.clear(app, a, now); err != nil {
				return open, err
			}
			continue
		}
		if !al.settled(a.Id, now, clearAfter) {
			continue
		}
		if err := al.clear(app, a, now); err != nil {
			return open, err
		}
		if a.Notified > 0 {
			k := systemId + "|" + n.ID
			al.over[k] = append(al.over[k], a)
		}
	}
	return open, nil
}

// settled counts the polls without an alarm and reports whether it has been quiet for d.
func (al *Alarms) settled(id string, now int64, d time.Duration) bool {
	q := al.calm[id]
	if q == nil {
		q = &quiet{since: now}
		al.calm[id] = q
	}
	q.polls++
	return q.polls >= clearPolls && now-q.since >= d.Milliseconds()
}

func (al *Alarms) clear(app core.App, a *alarm, now int64) error {
	delete(al.calm, a.Id)
	rec, err := app.FindRecordById(alarmCollection, a.Id)
	if err != nil {
		return err
	}
	a.Cleared = now
	rec.Set("cleared", now)
	return app.SaveNoValidate(rec)
}

// store saves an alarm. A new value alone goes past the record, which would send every
// open page an event for every reading.
func store(app core.App, systemId string, a *alarm, whole bool) error {
	if !whole {
		_, err := app.DB().Update(alarmCollection, dbx.Params{"status": a.Status, "value": a.Value, "name": a.Name, "label": a.Label}, dbx.HashExp{"id": a.Id}).Execute()
		return err
	}
	var rec *core.Record
	if a.Id != "" {
		var err error
		if rec, err = app.FindRecordById(alarmCollection, a.Id); err != nil {
			return err
		}
	} else {
		col, err := app.FindCachedCollectionByNameOrId(alarmCollection)
		if err != nil {
			return err
		}
		rec = core.NewRecord(col)
	}
	for k, v := range map[string]any{"system": systemId, "device": a.Device, "name": a.Name, "key": a.Key, "label": a.Label, "kind": a.Kind,
		"severity": a.Severity, "status": a.Status, "value": a.Value, "started": a.Started, "cleared": a.Cleared, "notified": a.Notified} {
		rec.Set(k, v)
	}
	err := app.SaveNoValidate(rec)
	a.Id = rec.Id
	return err
}

// ---------------------------------------------------------------- notifications

// notify sends a device's new critical alarms, and the ones that ended, in one message.
func (al *Alarms) notify(app core.App, systemId string, n *snmp.Node, open []*alarm, now int64) error {
	k := systemId + "|" + n.ID
	var due []*alarm
	rush := false
	for _, a := range open {
		if a.Device != n.ID || a.Cleared != 0 || a.Severity != Critical || a.Notified != 0 {
			continue
		}
		if !features.On(features.SensorAlerts) || al.Send == nil {
			if err := setNotified(app, a, -1); err != nil {
				return err
			}
			continue
		}
		if urgent(a.Kind) {
			rush = true
		} else {
			var last int64
			_ = app.DB().Select("COALESCE(MAX(notified), 0)").From(alarmCollection).
				Where(dbx.HashExp{"system": systemId, "device": a.Device, "key": a.Key}).Row(&last)
			if last > 0 && now-last < repeatAfter.Milliseconds() {
				continue
			}
		}
		due = append(due, a)
	}
	over := al.over[k]
	for _, a := range over {
		rush = rush || urgent(a.Kind)
	}
	if len(due)+len(over) == 0 || (!rush && now-al.sent[k] < messageEvery.Milliseconds()) {
		return nil
	}
	delete(al.over, k)
	al.sent[k] = now
	if !features.On(features.SensorAlerts) || al.Send == nil {
		return nil
	}
	for _, a := range due {
		if err := setNotified(app, a, now); err != nil {
			return err
		}
	}
	title, message := alarmMessage(label(n), n.Host, due, over)
	go al.Send(systemId, title, message)
	return nil
}

func setNotified(app core.App, a *alarm, at int64) error {
	a.Notified = at
	_, err := app.DB().Update(alarmCollection, dbx.Params{"notified": at}, dbx.HashExp{"id": a.Id}).Execute()
	return err
}

func alarmMessage(name, host string, due, over []*alarm) (title, message string) {
	const maxLines = 25
	list := func(head string, as []*alarm, text func(*alarm) string) string {
		slices.SortStableFunc(as, func(a, b *alarm) int {
			if urgent(a.Kind) != urgent(b.Kind) {
				return map[bool]int{true: -1, false: 1}[urgent(a.Kind)]
			}
			return cmp.Compare(a.Label, b.Label)
		})
		lines := []string{head}
		for i, a := range as {
			if i == maxLines {
				lines = append(lines, fmt.Sprintf("and %d more", len(as)-maxLines))
				break
			}
			lines = append(lines, "- "+text(a))
		}
		return strings.Join(lines, "\n")
	}
	var parts []string
	if len(due) > 0 {
		parts = append(parts, list(fmt.Sprintf("Critical on %s (%s):", name, host), due, (*alarm).line))
	}
	if len(over) > 0 {
		parts = append(parts, list(fmt.Sprintf("Back to normal on %s (%s):", name, host), over, func(a *alarm) string {
			return a.Label + ", after " + duration((a.Cleared-a.Started)/1000)
		}))
	}
	switch {
	case len(due) == 1:
		title = fmt.Sprintf("%s: %s \U0001F534", name, due[0].line())
	case len(due) > 1:
		title = fmt.Sprintf("%s: %d critical alarms \U0001F534", name, len(due))
	case len(over) == 1:
		title = fmt.Sprintf("%s: %s is back to normal \u2705", name, over[0].Label)
	default:
		title = fmt.Sprintf("%s: %d alarms are over \u2705", name, len(over))
	}
	return title, strings.Join(parts, "\n\n")
}
