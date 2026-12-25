package hub

import (
	"net/http"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

// Node inventory summary (fork addition): a landing-page roll-up of what the Nodes app
// knows — how many MAC addresses, how many distinct vendors, how many have an IP address,
// and how many have at least one known vulnerability from a node scan.

type vendorCount struct {
	Vendor string `json:"vendor" db:"vendor"`
	Icon   string `json:"icon" db:"icon"`
	Count  int64  `json:"count" db:"count"`
}

// topVendors are the makers with the most nodes. Random and unknown addresses have none.
func topVendors(app core.App, limit int) []vendorCount {
	list := []vendorCount{}
	_ = app.DB().NewQuery(`
		SELECT vendor, COALESCE(MAX(icon), '') AS icon, COUNT(*) AS count
		FROM network_nodes
		WHERE COALESCE(vendor, '') NOT IN ('', 'Unknown', 'Private (random)')
		GROUP BY vendor ORDER BY count DESC, vendor LIMIT {:n}`).Bind(dbx.Params{"n": limit}).All(&list)
	return list
}

// inventoryRoute answers GET /api/beszel/inventory.
func (h *Hub) inventoryRoute(e *core.RequestEvent) error {
	var r struct {
		Macs    int64 `db:"macs"`
		Vendors int64 `db:"vendors"`
		WithIP  int64 `db:"with_ip"`
	}
	_ = h.DB().NewQuery(`
		SELECT
			COUNT(*) AS macs,
			COUNT(DISTINCT CASE WHEN vendor != '' THEN vendor END) AS vendors,
			COALESCE(SUM(CASE WHEN ip != '' THEN 1 ELSE 0 END), 0) AS with_ip
		FROM network_nodes
	`).One(&r)

	// nodes with at least one known vulnerability: node_scans rows whose MAC is still a
	// current node and whose vulnerability count is non-zero
	var withVulns int64
	_ = h.DB().NewQuery(`
		SELECT COUNT(*)
		FROM node_scans ns
		JOIN network_nodes nn ON nn.mac = ns.mac
		WHERE ns.vulns > 0
	`).Row(&withVulns)

	return e.JSON(http.StatusOK, map[string]any{
		"macs":      r.Macs,
		"vendors":   r.Vendors,
		"withIp":    r.WithIP,
		"withVulns": withVulns,
		"top":       topVendors(h, 7),
	})
}
