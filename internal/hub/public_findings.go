package hub

import (
	"context"
	"net/http"
	"net/netip"
	"slices"
	"sync"
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"github.com/henrygd/beszel/internal/hub/shodan"
)

// publicFinding is what Shodan knows about a public address of agents, for the vulnerability
// report (fork addition).
type publicFinding struct {
	Ip     string       `json:"ip"`
	Agents []string     `json:"agents"`
	From   string       `json:"from"` // see publicAddress
	At     int64        `json:"at"`
	Host   *shodan.Host `json:"host"` // null: Shodan has nothing on it
	Error  string       `json:"error,omitempty"`
}

// publicFindings handles GET /api/beszel/public-findings: only the addresses of the user's own
// agents are looked up, and they are what is sent to Shodan.
func (h *Hub) publicFindings(e *core.RequestEvent) error {
	var rows []struct {
		Id     string `db:"id"`
		Name   string `db:"name"`
		Status string `db:"status"`
	}
	if err := h.DB().Select("id", "name", "status").From("systems").Where(dbx.Not(dbx.HashExp{"status": "paused"})).OrderBy("name").All(&rows); err != nil {
		return err
	}
	mine := h.ownSystems(e.Auth)
	found := make([][]publicAddress, len(rows))
	problems := make([]string, len(rows))
	slots := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for i, r := range rows {
		if !mine(r.Id) {
			continue
		}
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			if system, err := h.sm.GetSystem(r.Id); err == nil && r.Status == "up" {
				found[i], problems[i] = h.publicAddresses(r.Id, system)
			} else if found[i] = h.earlierAddress(r.Id); found[i] == nil {
				problems[i] = "The agent isn't connected"
			}
		})
	}
	wg.Wait()

	// agents behind the same address go together
	byIp := map[string]*publicFinding{}
	list := []*publicFinding{}
	unknown := []map[string]string{}
	for i, r := range rows {
		for _, a := range found[i] {
			f := byIp[a.Ip]
			if f == nil {
				f = &publicFinding{Ip: a.Ip, From: a.From, At: a.At}
				byIp[a.Ip] = f
				list = append(list, f)
			}
			if f.From != "agent" && a.From == "agent" {
				f.From, f.At = a.From, a.At
			}
			if !slices.Contains(f.Agents, r.Name) {
				f.Agents = append(f.Agents, r.Name)
			}
		}
		if len(found[i]) == 0 && problems[i] != "" {
			unknown = append(unknown, map[string]string{"name": r.Name, "error": problems[i]})
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	few := make(chan struct{}, 3)
	for _, f := range list {
		wg.Go(func() {
			few <- struct{}{}
			defer func() { <-few }()
			ip, _ := netip.ParseAddr(f.Ip)
			host, err := h.shodan.Host(ctx, ip)
			if err != nil {
				f.Error = err.Error()
			}
			f.Host = host
		})
	}
	wg.Wait()
	return e.JSON(http.StatusOK, map[string]any{"findings": list, "unknown": unknown})
}
