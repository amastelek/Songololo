// Package field scans for Modbus TCP power meters and BACnet/IP controllers and reads
// them (fork addition). Scans run in the background; the hub starts one, asks for its
// state until done, and later asks for readings of what was found ("check").
package field

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/henrygd/beszel/internal/entities/field"
)

const (
	maxHosts       = 4096 // addresses one scan looks at
	maxLocalPerIf  = 1024 // from each local subnet
	modbusWorkers  = 64
	describeWorker = 8
	scanTimeout    = 10 * time.Minute
)

type Manager struct {
	mu     sync.Mutex
	states map[string]*field.State
	cancel map[string]context.CancelFunc
}

func NewManager() *Manager {
	return &Manager{states: map[string]*field.State{}, cancel: map[string]context.CancelFunc{}}
}

func (m *Manager) Handle(ctx context.Context, req field.Request) (field.State, error) {
	if req.Protocol != field.Modbus && req.Protocol != field.BACnet {
		return field.State{}, errors.New("protocol must be modbus or bacnet")
	}
	switch req.Op {
	case "state":
		return m.state(req.Protocol), nil
	case "scan":
		m.mu.Lock()
		if st := m.states[req.Protocol]; st != nil && st.Running {
			out := *st
			m.mu.Unlock()
			return out, nil
		}
		hosts := Hosts(req.IPs, req.LocalSubnets)
		st := &field.State{Protocol: req.Protocol, Running: true, Started: time.Now().UnixMilli(), Total: len(hosts)}
		m.states[req.Protocol] = st
		c, cancel := context.WithTimeout(context.Background(), scanTimeout)
		m.cancel[req.Protocol] = cancel
		m.mu.Unlock()
		go m.run(c, cancel, req.Protocol, hosts)
		return m.state(req.Protocol), nil
	case "check":
		devs := Check(ctx, req.Protocol, req.Devices)
		return field.State{Protocol: req.Protocol, Found: devs, Finished: time.Now().UnixMilli()}, nil
	case "identify":
		if req.Protocol != field.Modbus || len(req.Devices) != 1 {
			return field.State{}, errors.New("identify takes one Modbus device")
		}
		lines, err := Identify(ctx, req.Devices[0])
		st := field.State{Protocol: req.Protocol, Identity: lines, Finished: time.Now().UnixMilli()}
		if err != nil {
			st.Error = modbusWhy(err)
		}
		return st, nil
	case "registers":
		if req.Protocol != field.Modbus || len(req.Devices) != 1 {
			return field.State{}, errors.New("registers takes one Modbus device")
		}
		regs, err := ReadRegisters(ctx, req.Devices[0], req.Function, req.Register, req.Count)
		st := field.State{Protocol: req.Protocol, Registers: regs, Finished: time.Now().UnixMilli()}
		if err != nil {
			st.Error = modbusWhy(err)
			if len(regs) > 0 {
				st.Error = err.Error() // a partial answer: the wording says so already
			}
		}
		return st, nil
	}
	return field.State{}, errors.New("unknown op")
}

func (m *Manager) state(proto string) field.State {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.states[proto]
	if st == nil {
		return field.State{Protocol: proto}
	}
	out := *st
	out.Found = append([]field.Device(nil), st.Found...)
	return out
}

func (m *Manager) progress(proto string, scanned int) {
	m.mu.Lock()
	if st := m.states[proto]; st != nil {
		st.Scanned = scanned
	}
	m.mu.Unlock()
}

func (m *Manager) run(ctx context.Context, cancel context.CancelFunc, proto string, hosts []string) {
	defer cancel()
	var found []field.Device
	var err error
	if proto == field.Modbus {
		found = scanModbus(ctx, hosts, func(n int) { m.progress(proto, n) })
	} else {
		found, err = scanBACnet(ctx, hosts, func(n int) { m.progress(proto, n) })
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.states[proto]
	st.Running, st.Finished, st.Found, st.Scanned = false, time.Now().UnixMilli(), found, st.Total
	if err != nil {
		st.Error = err.Error()
	}
}

// Hosts is the scan list: the given IPv4 addresses and, with local, the addresses of
// the agent host's own IPv4 subnets (up to maxLocalPerIf each), without the host's own.
func Hosts(ips []string, local bool) []string {
	seen := map[netip.Addr]bool{}
	var out []netip.Addr
	add := func(a netip.Addr) {
		a = a.Unmap()
		if !a.Is4() || a.IsLoopback() || a.IsMulticast() || a.IsUnspecified() || a.IsLinkLocalUnicast() || seen[a] || len(out) >= maxHosts {
			return
		}
		seen[a] = true
		out = append(out, a)
	}
	own := map[netip.Addr]bool{}
	var subnets []netip.Prefix
	if ifs, err := net.Interfaces(); err == nil {
		for _, i := range ifs {
			if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagLoopback != 0 {
				continue
			}
			addrs, _ := i.Addrs()
			for _, a := range addrs {
				p, err := netip.ParsePrefix(a.String())
				if err != nil || !p.Addr().Is4() {
					continue
				}
				own[p.Addr()] = true
				if p.Bits() >= 22 && p.Bits() < 31 { // /22 to /30: up to 1024 addresses
					subnets = append(subnets, p.Masked())
				}
			}
		}
	}
	for _, s := range ips {
		if a, err := netip.ParseAddr(s); err == nil && !own[a.Unmap()] {
			add(a)
		}
	}
	if local {
		for _, p := range subnets {
			n := 0
			last := broadcastOf(p)
			for a := p.Addr().Next(); a.IsValid() && a.Less(last) && n < maxLocalPerIf; a = a.Next() {
				if !own[a] {
					add(a)
				}
				n++
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Less(out[j]) })
	list := make([]string, len(out))
	for i, a := range out {
		list[i] = a.String()
	}
	return list
}

func broadcastOf(p netip.Prefix) netip.Addr {
	b := p.Masked().Addr().As4()
	host := uint32(1)<<(32-p.Bits()) - 1
	v := uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3]) | host
	return netip.AddrFrom4([4]byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)})
}

func localBroadcasts() []netip.Addr {
	var out []netip.Addr
	ifs, err := net.Interfaces()
	if err != nil {
		return out
	}
	for _, i := range ifs {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagBroadcast == 0 || i.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			if p, err := netip.ParsePrefix(a.String()); err == nil && p.Addr().Is4() && p.Bits() < 31 {
				out = append(out, broadcastOf(p))
			}
		}
	}
	return out
}

func scanModbus(ctx context.Context, hosts []string, progress func(int)) []field.Device {
	var (
		mu    sync.Mutex
		found []field.Device
		done  int
		wg    sync.WaitGroup
	)
	work := make(chan string)
	for range modbusWorkers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ip := range work {
				d := probeModbus(ctx, ip, nil)
				var behind []field.Device
				if d != nil {
					// every Modbus device may be a gateway with meters behind it
					if k := probeBehind(ctx, d); k != behindNone {
						behind = probeGateway(ctx, d, k)
					}
				}
				mu.Lock()
				if d != nil {
					found = append(found, *d)
				}
				found = append(found, behind...)
				done++
				n := done
				mu.Unlock()
				if n%32 == 0 {
					progress(n)
				}
			}
		}()
	}
	for _, h := range hosts {
		if ctx.Err() != nil {
			break
		}
		work <- h
	}
	close(work)
	wg.Wait()
	sortDevices(found)
	return found
}

func scanBACnet(ctx context.Context, hosts []string, progress func(int)) ([]field.Device, error) {
	c, err := newBacnetClient()
	if err != nil {
		return nil, err
	}
	defer c.Close()

	// broadcasts on each local subnet, then unicast Who-Is and wildcard reads to the rest
	for _, b := range append(localBroadcasts(), netip.IPv4Unspecified()) {
		if b == netip.IPv4Unspecified() {
			b = netip.AddrFrom4([4]byte{255, 255, 255, 255})
		}
		c.sendWhoIs(netip.AddrPortFrom(b, bacnetPort), true)
	}
	addrs := make([]netip.AddrPort, 0, len(hosts))
	for _, h := range hosts {
		if a, err := netip.ParseAddr(h); err == nil {
			addrs = append(addrs, netip.AddrPortFrom(a, bacnetPort))
		}
	}
	for i, a := range addrs {
		c.sendWhoIs(a, false)
		if i%100 == 0 {
			time.Sleep(5 * time.Millisecond)
		}
	}
	progress(len(addrs) / 2)
	wild := c.probeWildcard(ctx, addrs)
	progress(len(addrs))
	// late I-Am replies
	time.Sleep(time.Second)

	type key struct {
		addr netip.AddrPort
		inst uint32
	}
	seen := map[key]iAm{}
	collect := func(a iAm) {
		k := key{a.addr, a.instance}
		if old, ok := seen[k]; !ok || old.vendorID == 0 {
			seen[k] = a
		}
	}
	for _, a := range wild {
		collect(a)
	}
drain:
	for {
		select {
		case a := <-c.iams:
			collect(a)
		default:
			break drain
		}
	}
	var (
		mu    sync.Mutex
		found []field.Device
		wg    sync.WaitGroup
	)
	work := make(chan iAm)
	for range describeWorker {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for a := range work {
				d := c.describe(ctx, a.addr, a.instance, a.vendorID)
				mu.Lock()
				found = append(found, *d)
				mu.Unlock()
			}
		}()
	}
	for _, a := range seen {
		if ctx.Err() != nil {
			break
		}
		work <- a
	}
	close(work)
	wg.Wait()
	sortDevices(found)
	return found, nil
}

func sortDevices(d []field.Device) {
	sort.Slice(d, func(i, j int) bool {
		a, _ := netip.ParseAddr(d[i].IP)
		b, _ := netip.ParseAddr(d[j].IP)
		if a != b {
			return a.Less(b)
		}
		if d[i].Unit != d[j].Unit {
			return d[i].Unit < d[j].Unit
		}
		return d[i].Instance < d[j].Instance
	})
}

// Check reads the given devices now; a device that doesn't answer comes back offline.
func Check(ctx context.Context, proto string, devs []field.Device) []field.Device {
	out := make([]field.Device, len(devs))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 16)
	var bc *bacnetClient
	if proto == field.BACnet {
		var err error
		if bc, err = newBacnetClient(); err != nil {
			for i, d := range devs {
				d.Status, d.Error = field.StatusOffline, err.Error()
				out[i] = d
			}
			return out
		}
		defer bc.Close()
	}
	// one device at a time per address, over one connection: the units behind a gateway
	// share its few TCP connections (and its serial bus)
	type ipState struct {
		mu   sync.Mutex
		sess *mbSession
	}
	perIP := map[string]*ipState{}
	for _, d := range devs {
		if perIP[d.IP] == nil {
			port := d.Port
			if port == 0 {
				port = modbusPort
			}
			perIP[d.IP] = &ipState{sess: &mbSession{ctx: ctx, ip: d.IP, port: port}}
		}
	}
	defer func() {
		for _, st := range perIP {
			st.sess.Close()
		}
	}()
	for i, d := range devs {
		wg.Add(1)
		go func(i int, d field.Device) {
			defer wg.Done()
			ip := perIP[d.IP]
			ip.mu.Lock()
			defer ip.mu.Unlock()
			sem <- struct{}{}
			defer func() { <-sem }()
			d.Error = ""
			if proto == field.Modbus {
				read := func() (*field.Device, error) {
					if d.Model != "" || d.Vendor != "" {
						return readKnown(ip.sess, &d)
					}
					return probeModbusWhy(ctx, d.IP, &d)
				}
				got, why := read()
				if got == nil && ctx.Err() == nil && unitTimeout(d.Unit) == modbusTimeout {
					// once more, after a pause: a meter busy with another client can miss one
					// (behind a gateway the longer wait already allows for a slow bus)
					time.Sleep(3 * time.Second)
					got, why = read()
				}
				if got != nil {
					got.Vendor, got.Model, got.Firmware = firstSet(got.Vendor, d.Vendor), firstSet(got.Model, d.Model), firstSet(got.Firmware, d.Firmware)
					out[i] = *got
					return
				}
				d.Status, d.Readings = field.StatusOffline, nil
				if why != nil {
					d.Error = modbusWhy(why)
				}
				out[i] = d
				return
			}
			a, err := netip.ParseAddr(d.IP)
			if err != nil {
				d.Status = field.StatusOffline
				out[i] = d
				return
			}
			port := d.Port
			if port == 0 {
				port = bacnetPort
			}
			to := netip.AddrPortFrom(a, port)
			if len(d.Objects) > 0 {
				bc.readPoints(ctx, to, &d, false)
			}
			if d.Status != field.StatusReading {
				// no points answered: is the device there at all?
				if bc.readString(ctx, to, objDevice, d.Instance, propObjectName) == "" {
					if _, err := bc.readProperty(ctx, to, objDevice, d.Instance, propObjectID, -1); err != nil {
						d.Status, d.Readings = field.StatusOffline, nil
						out[i] = d
						return
					}
				}
				d.Status = field.StatusOnline
			}
			out[i] = d
		}(i, d)
	}
	wg.Wait()
	return out
}

func firstSet(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// modbusWhy words a Modbus check failure for the device list.
func modbusWhy(err error) string {
	msg := err.Error()
	switch {
	case errors.Is(err, errEcho):
		return msg
	case strings.Contains(msg, "connection refused"):
		return "connection refused: Modbus TCP is off on the device, or all its connections are in use (another BMS or SCADA client)"
	case strings.Contains(msg, "no route to host"), strings.Contains(msg, "host is down"):
		return "no route to the meter (it's off the network, or a firewall blocks it)"
	case strings.Contains(msg, "can't connect") && strings.Contains(msg, "timeout"):
		return "no answer on port 502 (the meter is off, unreachable, or a firewall drops Modbus)"
	case strings.Contains(msg, "timeout"):
		return "connected, but the meter didn't answer in time (busy with other clients?)"
	case strings.Contains(msg, "connection reset"), strings.Contains(msg, "EOF"), strings.Contains(msg, "broken pipe"):
		return "the meter closed the connection (its connection limit may be reached)"
	}
	return msg
}
