package ripestat

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/henrygd/beszel"
)

const (
	keepExchanges = 24 * time.Hour
	maxNeighbours = 150
	// transitShare is the part of all routes that a network has to carry to count as transit:
	// a peer only passes them on to its own customers.
	transitShare = 0.05
)

// Peer is a network next to another one.
type Peer struct {
	Asn     uint32 `json:"asn"`
	Transit bool   `json:"transit,omitempty"`
	// Exchanges that both networks are on, according to PeeringDB.
	Exchanges []string `json:"exchanges,omitempty"`
	power     int
}

// Peers has the neighbours of a network, those that carry the most first. Without exchanges when
// PeeringDB can't be read.
func (c *Client) Peers(ctx context.Context, asn uint32) ([]Peer, error) {
	peers, err := cached(c, fmt.Sprint("peers ", asn), keepInfo, func() ([]Peer, error) {
		var x struct {
			Neighbours []struct {
				Asn   number `json:"asn"`
				Power int    `json:"power"`
			} `json:"neighbours"`
		}
		if err := c.get(ctx, "asn-neighbours", url.Values{"resource": {fmt.Sprint("AS", asn)}}, &x); err != nil {
			return nil, err
		}
		var out []Peer
		total := 0
		for _, n := range x.Neighbours {
			if n.Asn != 0 {
				out = append(out, Peer{Asn: uint32(n.Asn), power: n.Power})
				total += n.Power
			}
		}
		slices.SortFunc(out, func(a, b Peer) int { return cmp.Or(b.power-a.power, cmp.Compare(a.Asn, b.Asn)) })
		out = out[:min(len(out), maxNeighbours)]
		for i := range out {
			// with a handful of neighbours a share says little
			out[i].Transit = float64(out[i].power) >= transitShare*float64(total) && (out[i].power > 9 || len(out) < 4)
		}
		return out, nil
	})
	if err != nil || len(peers) == 0 {
		return peers, err
	}
	shared, err := cached(c, fmt.Sprint("exchanges ", asn), keepExchanges, func() (map[uint32][]string, error) {
		return c.sharedExchanges(ctx, asn, peers)
	})
	if err != nil {
		return peers, nil
	}
	out := slices.Clone(peers)
	for i := range out {
		out[i].Exchanges = shared[out[i].Asn]
	}
	return out, nil
}

// sharedExchanges reads from PeeringDB on which internet exchanges a network meets its neighbours.
func (c *Client) sharedExchanges(ctx context.Context, asn uint32, peers []Peer) (map[uint32][]string, error) {
	list := []string{strconv.FormatUint(uint64(asn), 10)}
	for _, p := range peers {
		list = append(list, strconv.FormatUint(uint64(p.Asn), 10))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.PeeringDB+"/api/netixlan?fields=asn,ix_id,name&asn__in="+strings.Join(list, ","), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Songololo/"+beszel.Version)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("PeeringDB answered %s", resp.Status)
	}
	var body struct {
		Data []struct {
			Asn  uint32 `json:"asn"`
			Ix   int    `json:"ix_id"`
			Name string `json:"name"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(&body); err != nil {
		return nil, err
	}
	own := map[int]string{}
	for _, x := range body.Data {
		if x.Asn == asn {
			// "NAPAfrica IX Johannesburg: Peering": without the LAN
			name, _, _ := strings.Cut(x.Name, ":")
			own[x.Ix] = strings.TrimSpace(name)
		}
	}
	out := map[uint32][]string{}
	for _, x := range body.Data {
		if name := own[x.Ix]; x.Asn != asn && name != "" && !slices.Contains(out[x.Asn], name) {
			out[x.Asn] = append(out[x.Asn], name)
		}
	}
	for _, names := range out {
		slices.Sort(names)
	}
	return out, nil
}
