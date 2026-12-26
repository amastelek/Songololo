package hub

import (
	"context"
	"net/http"
	"net/netip"
	"sync"
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"github.com/henrygd/beszel/internal/entities/publicip"
	"github.com/henrygd/beszel/internal/hub/ripestat"
	"github.com/henrygd/beszel/internal/hub/systems"
)

// BGP info of Network tools (fork addition): the network that announces an agent's public
// address, and what happened to its routes in the past day, from RIPEstat.

const (
	publicKeep = 15 * time.Minute
	bgpTimeout = 95 * time.Second
)

// publicAddress is where the internet sees an agent.
type publicAddress struct {
	Ip   string `json:"ip"`
	From string `json:"from"` // agent; speedtest: an earlier speed test; host: the address the hub connects to
	At   int64  `json:"at"`   // unix ms
}

type publicCache struct {
	mu   sync.Mutex
	list map[string][]publicAddress // by system
}

func (c *publicCache) get(system string) []publicAddress {
	c.mu.Lock()
	defer c.mu.Unlock()
	if l := c.list[system]; len(l) > 0 && time.Since(time.UnixMilli(l[0].At)) < publicKeep {
		return l
	}
	return nil
}

func (c *publicCache) set(system string, l []publicAddress) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.list == nil {
		c.list = map[string][]publicAddress{}
	}
	c.list[system] = l
}

// lookedUp has the addresses that an agent found, IPv4 first.
func lookedUp(res publicip.Response, now time.Time) (out []publicAddress) {
	for _, ip := range []string{res.V4, res.V6} {
		if a, ok := publicIP(ip); ok {
			out = append(out, publicAddress{Ip: a.String(), From: "agent", At: now.UnixMilli()})
		}
	}
	return out
}

// earlierAddress is for an agent that can't look: from its last speed test, or its own address.
func (h *Hub) earlierAddress(system string) []publicAddress {
	if recs, err := h.FindRecordsByFilter(speedtestCol, "system = {:s} && external_ip != ''", "-created", 1, 0, dbx.Params{"s": system}); err == nil && len(recs) > 0 {
		if a, ok := publicIP(recs[0].GetString("external_ip")); ok {
			return []publicAddress{{Ip: a.String(), From: "speedtest", At: recs[0].GetDateTime("created").Time().UnixMilli()}}
		}
	}
	if rec, err := h.FindRecordById("systems", system); err == nil {
		if a, ok := publicIP(rec.GetString("host")); ok {
			return []publicAddress{{Ip: a.String(), From: "host", At: time.Now().UnixMilli()}}
		}
	}
	return nil
}

// publicAddresses has the addresses that the internet sees a connected agent at, or why there are none.
func (h *Hub) publicAddresses(id string, system *systems.System) ([]publicAddress, string) {
	if have := h.publicIPs.get(id); have != nil {
		return have, ""
	}
	problem := "This agent is too old to look up its public address; use Update agent in its menu"
	if system.SupportsPublicIP() {
		res, err := system.PublicIP()
		if err != nil {
			problem = err.Error()
		} else if found := lookedUp(res, time.Now()); len(found) > 0 {
			h.publicIPs.set(id, found)
			return found, ""
		}
	}
	return h.earlierAddress(id), problem
}

type bgpAddress struct {
	publicAddress
	ripestat.Origin
}

// bgpInfo handles GET /api/beszel/tools/bgp?system=ID.
func (h *Hub) bgpInfo(e *core.RequestEvent) error {
	id := e.Request.URL.Query().Get("system")
	system, err := h.snmpSystem(e, id)
	if err != nil {
		return err
	}
	addresses, problem := h.publicAddresses(id, system)
	if len(addresses) == 0 {
		return e.BadRequestError(problem, nil)
	}
	// not the request's own context: what is read is kept for others
	ctx, cancel := context.WithTimeout(context.Background(), bgpTimeout)
	defer cancel()
	out := make([]bgpAddress, len(addresses))
	errs := make([]error, len(addresses))
	var wg sync.WaitGroup
	for i, a := range addresses {
		wg.Go(func() {
			ip, _ := publicIP(a.Ip)
			out[i].publicAddress = a
			out[i].Origin, errs[i] = h.ripe.Origin(ctx, ip)
			if len(out[i].Asns) > 0 {
				// without it, transit and peering aren't told apart
				out[i].Peers, _ = h.ripe.Peers(ctx, out[i].Asns[0])
			}
		})
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return e.Error(http.StatusBadGateway, err.Error(), nil)
		}
	}
	return e.JSON(http.StatusOK, out)
}

// bgpPlay handles GET /api/beszel/tools/bgp/play?prefix=192.0.2.0/24.
func (h *Hub) bgpPlay(e *core.RequestEvent) error {
	prefix, err := netip.ParsePrefix(e.Request.URL.Query().Get("prefix"))
	if err != nil || prefix.Bits() == 0 {
		return e.BadRequestError("A prefix is needed", nil)
	}
	if _, ok := publicIP(prefix.Addr().String()); !ok {
		return e.BadRequestError("That prefix isn't public", nil)
	}
	ctx, cancel := context.WithTimeout(context.Background(), bgpTimeout)
	defer cancel()
	play, err := h.ripe.Play(ctx, prefix)
	if err != nil {
		return e.Error(http.StatusBadGateway, err.Error(), nil)
	}
	return e.JSON(http.StatusOK, play)
}
