package hub

import (
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"github.com/henrygd/beszel/internal/entities/snmp"
	"github.com/henrygd/beszel/internal/hub/portstats"
)

// Nodes reports (fork addition): the 40 switch ports with the most errors, or the most
// traffic, among the ports nodes are connected to, with the nodes on each. Totals come
// from portstats, so they cover at most the time since the hub started.

const reportRows = 40

type reportNode struct {
	ID     string `json:"id"`
	Mac    string `json:"mac"`
	IP     string `json:"ip,omitempty"`
	Vendor string `json:"vendor,omitempty"`
	Icon   string `json:"icon,omitempty"`
}

type reportRow struct {
	Device     string       `json:"device"`
	DeviceName string       `json:"deviceName"`
	System     string       `json:"system"`
	IfIndex    uint32       `json:"ifIndex"`
	Port       string       `json:"port"`
	Alias      string       `json:"alias,omitempty"`
	Oper       uint8        `json:"oper,omitempty"`
	Speed      uint64       `json:"speed,omitempty"` // bits per second
	InErr      uint64       `json:"inErr"`
	OutErr     uint64       `json:"outErr"`
	InDisc     uint64       `json:"inDisc"`
	OutDisc    uint64       `json:"outDisc"`
	InBytes    uint64       `json:"inBytes"`
	OutBytes   uint64       `json:"outBytes"`
	Seconds    int64        `json:"seconds"` // time the totals cover
	CurIn      uint64       `json:"curIn"`   // bytes per second at the last poll
	CurOut     uint64       `json:"curOut"`
	Nodes      []reportNode `json:"nodes"`
	NodeCount  int          `json:"nodeCount"`
}

// nodePortReport handles GET /api/beszel/nodes/port-report?kind=errors|traffic&hours=24.
func (h *Hub) nodePortReport(e *core.RequestEvent) error {
	kind := e.Request.URL.Query().Get("kind")
	if kind != "errors" && kind != "traffic" {
		return e.BadRequestError("kind must be errors or traffic", nil)
	}
	hours, _ := strconv.Atoi(e.Request.URL.Query().Get("hours"))
	if hours <= 0 {
		hours = portstats.Hours
	}
	hours = min(hours, portstats.Hours)
	now := time.Now()

	// systems this user can see
	info, _ := e.RequestInfo()
	sysCol, err := e.App.FindCachedCollectionByNameOrId("systems")
	if err != nil {
		return err
	}
	systems, err := e.App.FindAllRecords(sysCol)
	if err != nil {
		return err
	}
	var allowed []any
	for _, s := range systems {
		if ok, _ := e.App.CanAccessRecord(s, info, sysCol.ListRule); ok {
			allowed = append(allowed, s.Id)
		}
	}
	out := map[string]any{"kind": kind, "hours": hours, "rows": []reportRow{}}
	if len(allowed) == 0 {
		return e.JSON(http.StatusOK, out)
	}

	// nodes on access ports, seen in the period
	var nodes []struct {
		Id      string `db:"id"`
		Mac     string `db:"mac"`
		IP      string `db:"ip"`
		Vendor  string `db:"vendor"`
		Icon    string `db:"icon"`
		System  string `db:"system"`
		Device  string `db:"device"`
		DevName string `db:"device_name"`
		Port    string `db:"port"`
		IfIndex int64  `db:"if_index"`
	}
	err = e.App.DB().Select("id", "mac", "ip", "vendor", "icon", "system", "device", "device_name", "port", "if_index").
		From("network_nodes").
		Where(dbx.In("system", allowed...)).
		AndWhere(dbx.NewExp("device != '' AND if_index > 0 AND uplink = 0 AND infra = 0 AND last_seen >= {:since}",
			dbx.Params{"since": now.Add(-time.Duration(hours) * time.Hour).UnixMilli()})).
		OrderBy("ip DESC", "mac").All(&nodes)
	if err != nil {
		return err
	}

	type key struct {
		dev string
		idx uint32
	}
	rows := map[key]*reportRow{}
	var devIDs []any
	for _, n := range nodes {
		k := key{n.Device, uint32(n.IfIndex)}
		r := rows[k]
		if r == nil {
			t, ok := portstats.Default.Get(n.Device, k.idx, hours, now)
			if !ok {
				continue
			}
			r = &reportRow{Device: n.Device, DeviceName: n.DevName, System: n.System, IfIndex: k.idx, Port: n.Port,
				InErr: t.InErr, OutErr: t.OutErr, InDisc: t.InDisc, OutDisc: t.OutDisc,
				InBytes: t.InBytes, OutBytes: t.OutBytes, Seconds: t.Seconds, Nodes: []reportNode{}}
			rows[k] = r
			devIDs = append(devIDs, n.Device)
		}
		r.NodeCount++
		if len(r.Nodes) < 5 {
			r.Nodes = append(r.Nodes, reportNode{ID: n.Id, Mac: n.Mac, IP: n.IP, Vendor: n.Vendor, Icon: n.Icon})
		}
	}

	list := make([]*reportRow, 0, len(rows))
	for _, r := range rows {
		if kind == "errors" && r.InErr+r.OutErr+r.InDisc+r.OutDisc == 0 {
			continue
		}
		if kind == "traffic" && r.InBytes+r.OutBytes == 0 {
			continue
		}
		list = append(list, r)
	}
	sort.Slice(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if kind == "errors" {
			if ea, eb := a.InErr+a.OutErr, b.InErr+b.OutErr; ea != eb {
				return ea > eb
			}
			if da, db := a.InDisc+a.OutDisc, b.InDisc+b.OutDisc; da != db {
				return da > db
			}
		}
		if ta, tb := a.InBytes+a.OutBytes, b.InBytes+b.OutBytes; ta != tb {
			return ta > tb
		}
		return a.DeviceName+a.Port < b.DeviceName+b.Port
	})
	if len(list) > reportRows {
		list = list[:reportRows]
	}

	// port name, alias, speed, state and current rates from the latest poll
	if len(list) > 0 {
		var recs []struct {
			Device     string `db:"device"`
			Interfaces string `db:"interfaces"`
		}
		_ = e.App.DB().Select("device", "interfaces").From("snmp_nodes").Where(dbx.In("device", devIDs...)).All(&recs)
		ifs := map[key]snmp.Interface{}
		for _, rec := range recs {
			var list []snmp.Interface
			if json.Unmarshal([]byte(rec.Interfaces), &list) == nil {
				for _, i := range list {
					ifs[key{rec.Device, i.Index}] = i
				}
			}
		}
		for _, r := range list {
			if i, ok := ifs[key{r.Device, r.IfIndex}]; ok {
				if i.Name != "" {
					r.Port = i.Name
				}
				r.Alias = strings.TrimSpace(i.Alias)
				r.Oper, r.Speed, r.CurIn, r.CurOut = i.Oper, i.Speed, i.InBps, i.OutBps
			}
		}
	}
	out["rows"] = list
	return e.JSON(http.StatusOK, out)
}
