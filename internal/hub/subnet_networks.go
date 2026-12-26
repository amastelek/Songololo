package hub

import (
	"cmp"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"github.com/henrygd/beszel/internal/entities/hostif"
)

// agentAddress is an address of an agent's own host.
type agentAddress struct {
	System string `json:"system"`
	Name   string `json:"name"` // of the system
	Ip     string `json:"ip"`
	Port   string `json:"port"` // interface
}

// seenNetwork is a network to choose in the subnet calculator (fork addition).
type seenNetwork struct {
	Net    string         `json:"net"`
	Agents []agentAddress `json:"agents,omitempty"` // that are in it; none: a /24 with addresses that are known
	Known  int            `json:"known"`
	// Inside is of a network that only exists inside a host, like that of its containers.
	Inside bool `json:"inside,omitempty"`
	prefix netip.Prefix
}

const (
	addressesKeep = 5 * time.Minute
	maxNetworks   = 200
)

type hostAddresses struct {
	at   time.Time
	list []hostif.Interface
}

// hostAddressCache has the interfaces of the agents' hosts for a while, by system.
type hostAddressCache struct {
	mu   sync.Mutex
	list map[string]hostAddresses
}

// interfaces of a system's host; false when the agent can't tell.
func (h *Hub) hostAddresses(system string) ([]hostif.Interface, bool) {
	c := &h.addresses
	c.mu.Lock()
	have, ok := c.list[system]
	c.mu.Unlock()
	if ok && time.Since(have.at) < addressesKeep {
		return have.list, true
	}
	sys, err := h.sm.GetSystem(system)
	if err != nil {
		return nil, false
	}
	res, err := sys.HostInterfaces(false)
	if err != nil {
		return nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.list == nil {
		c.list = map[string]hostAddresses{}
	}
	c.list[system] = hostAddresses{time.Now(), res.Interfaces}
	return res.Interfaces, true
}

// insideHost says whether an interface is for the containers or guests of a host.
func insideHost(i hostif.Interface) bool {
	for _, start := range []string{"docker", "br-", "podman", "cni", "flannel", "cali", "virbr", "lxcbr", "lxdbr", "incusbr", "veth", "vEthernet (Default", "vEthernet (WSL"} {
		if strings.HasPrefix(i.Name, start) {
			return true
		}
	}
	return false
}

// networksOf groups the agents' addresses by network.
func networksOf(list map[agentAddress][]hostif.Interface) []*seenNetwork {
	byNet := map[netip.Prefix]*seenNetwork{}
	for agent, interfaces := range list {
		for _, i := range interfaces {
			for _, text := range i.Addrs {
				p, err := netip.ParsePrefix(text)
				if err != nil || p.IsSingleIP() || p.Addr().IsLoopback() || p.Addr().IsLinkLocalUnicast() || i.Kind == "loopback" {
					continue
				}
				n := byNet[p.Masked()]
				if n == nil {
					n = &seenNetwork{Net: p.Masked().String(), Inside: true, prefix: p.Masked()}
					byNet[p.Masked()] = n
				}
				n.Inside = n.Inside && insideHost(i)
				agent.Ip, agent.Port = p.Addr().String(), i.Name
				n.Agents = append(n.Agents, agent)
			}
		}
	}
	out := make([]*seenNetwork, 0, len(byNet))
	for _, n := range byNet {
		slices.SortFunc(n.Agents, func(a, b agentAddress) int {
			return cmp.Or(strings.Compare(a.Name, b.Name), strings.Compare(a.Ip, b.Ip))
		})
		out = append(out, n)
	}
	return out
}

// countKnown counts the known addresses in the networks, and puts the others together per /24.
func countKnown(networks []*seenNetwork, known []netip.Addr) []*seenNetwork {
	others := map[netip.Prefix]*seenNetwork{}
	for _, a := range known {
		in := false
		for _, n := range networks {
			if n.prefix.Contains(a) {
				n.Known++
				in = true
			}
		}
		if in || !a.Is4() || !a.IsGlobalUnicast() {
			continue
		}
		p, _ := a.Prefix(24)
		if others[p] == nil {
			others[p] = &seenNetwork{Net: p.String(), prefix: p}
		}
		others[p].Known++
	}
	for _, n := range others {
		networks = append(networks, n)
	}
	group := func(n *seenNetwork) int {
		switch {
		case n.Inside:
			return 2
		case len(n.Agents) == 0:
			return 1
		}
		return 0
	}
	slices.SortFunc(networks, func(a, b *seenNetwork) int {
		return cmp.Or(cmp.Compare(group(a), group(b)), a.prefix.Addr().Compare(b.prefix.Addr()), cmp.Compare(a.prefix.Bits(), b.prefix.Bits()))
	})
	return networks[:min(len(networks), maxNetworks)]
}

// subnetNetworks handles GET /api/beszel/tools/subnet/networks (fork addition): the networks the
// agents are in, and the others they know addresses of.
func (h *Hub) subnetNetworks(e *core.RequestEvent) error {
	var rows []struct {
		Id   string `db:"id"`
		Name string `db:"name"`
	}
	if err := h.DB().Select("id", "name").From("systems").Where(dbx.HashExp{"status": "up"}).OrderBy("name").All(&rows); err != nil {
		return err
	}
	mine := h.ownSystems(e.Auth)
	list := map[agentAddress][]hostif.Interface{}
	silent := []string{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	slots := make(chan struct{}, 8)
	for _, r := range rows {
		if !mine(r.Id) {
			continue
		}
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			interfaces, ok := h.hostAddresses(r.Id)
			mu.Lock()
			defer mu.Unlock()
			if !ok {
				silent = append(silent, r.Name)
				return
			}
			list[agentAddress{System: r.Id, Name: r.Name}] = interfaces
		})
	}
	wg.Wait()
	networks := networksOf(list)
	known := map[netip.Addr]bool{}
	for _, n := range networks {
		for _, a := range n.Agents {
			known[netip.MustParseAddr(a.Ip)] = true
		}
	}
	found, err := h.knownIn(e.Auth, func(netip.Addr) bool { return true })
	if err != nil {
		return err
	}
	for a := range found {
		known[a] = true
	}
	addrs := make([]netip.Addr, 0, len(known))
	for a := range known {
		addrs = append(addrs, a)
	}
	slices.Sort(silent)
	return e.JSON(http.StatusOK, map[string]any{"networks": countKnown(networks, addrs), "silent": silent})
}
