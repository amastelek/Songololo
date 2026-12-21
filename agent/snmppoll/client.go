// Package snmppoll polls SNMP (and Modbus TCP) devices for the agent's SNMP nodes.
//
// It is a Go port of the NeDi envi.py collectors (APC/Schneider PDUs and
// distribution panels, Liebert, Carel pCOWeb/Airedale, MikroTik, Ubiquiti
// UniFi, Schneider PowerLogic over Modbus) plus generic system, interface,
// CPU, memory, temperature and PoE polling for any SNMP device.
package snmppoll

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gosnmp/gosnmp"
	"github.com/henrygd/beszel/internal/entities/snmp"
)

// session wraps a gosnmp connection with the helpers the collectors use.
type session struct {
	g *gosnmp.GoSNMP
}

// table is a walked column or subtree: OID suffix (index) -> value.
type table map[string]gosnmp.SnmpPDU

var authProtos = map[string]gosnmp.SnmpV3AuthProtocol{
	"":       gosnmp.NoAuth,
	"MD5":    gosnmp.MD5,
	"SHA":    gosnmp.SHA,
	"SHA224": gosnmp.SHA224,
	"SHA256": gosnmp.SHA256,
	"SHA384": gosnmp.SHA384,
	"SHA512": gosnmp.SHA512,
}

var privProtos = map[string]gosnmp.SnmpV3PrivProtocol{
	"":        gosnmp.NoPriv,
	"DES":     gosnmp.DES,
	"AES":     gosnmp.AES,
	"AES192":  gosnmp.AES192,
	"AES256":  gosnmp.AES256,
	"AES192C": gosnmp.AES192C,
	"AES256C": gosnmp.AES256C,
}

// dial opens an SNMP session for a target (UDP, so no packets are sent yet).
func dial(t snmp.Target) (*session, error) {
	port := t.Port
	if port == 0 {
		port = 161
	}
	timeout := time.Duration(t.Timeout) * time.Second
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	g := &gosnmp.GoSNMP{
		Target:             t.Host,
		Port:               port,
		Timeout:            timeout,
		Retries:            1,
		MaxOids:            gosnmp.MaxOids,
		MaxRepetitions:     25,
		ExponentialTimeout: false,
	}
	switch t.Version {
	case snmp.Version1:
		g.Version = gosnmp.Version1
		g.Community = t.Community
	case snmp.Version3:
		g.Version = gosnmp.Version3
		g.SecurityModel = gosnmp.UserSecurityModel
		g.ContextName = t.Context
		auth, ok := authProtos[strings.ToUpper(t.AuthProto)]
		if !ok {
			return nil, fmt.Errorf("unknown auth protocol %q", t.AuthProto)
		}
		priv, ok := privProtos[strings.ToUpper(t.PrivProto)]
		if !ok {
			return nil, fmt.Errorf("unknown privacy protocol %q", t.PrivProto)
		}
		switch {
		case auth != gosnmp.NoAuth && priv != gosnmp.NoPriv:
			g.MsgFlags = gosnmp.AuthPriv
		case auth != gosnmp.NoAuth:
			g.MsgFlags = gosnmp.AuthNoPriv
		default:
			g.MsgFlags = gosnmp.NoAuthNoPriv
		}
		g.SecurityParameters = &gosnmp.UsmSecurityParameters{
			UserName:                 t.User,
			AuthenticationProtocol:   auth,
			AuthenticationPassphrase: t.AuthPass,
			PrivacyProtocol:          priv,
			PrivacyPassphrase:        t.PrivPass,
		}
	default:
		g.Version = gosnmp.Version2c
		g.Community = t.Community
	}
	if g.Version != gosnmp.Version3 && g.Community == "" {
		g.Community = "public"
	}
	if err := g.Connect(); err != nil {
		return nil, err
	}
	return &session{g: g}, nil
}

func (s *session) close() {
	if s.g.Conn != nil {
		_ = s.g.Conn.Close()
	}
}

// get fetches scalar OIDs (without leading dot). Missing objects are left out.
func (s *session) get(oids ...string) (map[string]gosnmp.SnmpPDU, error) {
	out := make(map[string]gosnmp.SnmpPDU, len(oids))
	for i := 0; i < len(oids); i += s.g.MaxOids {
		chunk := oids[i:min(i+s.g.MaxOids, len(oids))]
		pkt, err := s.g.Get(chunk)
		if err != nil {
			return out, err
		}
		if pkt.Error != gosnmp.NoError && s.g.Version == gosnmp.Version1 && len(chunk) > 1 {
			// SNMPv1 fails the whole request when one OID is missing; ask one by one.
			for _, o := range chunk {
				if p, err := s.g.Get([]string{o}); err == nil && p.Error == gosnmp.NoError {
					for _, v := range p.Variables {
						if present(v) {
							out[strings.TrimPrefix(v.Name, ".")] = v
						}
					}
				}
			}
			continue
		}
		for _, v := range pkt.Variables {
			if present(v) {
				out[strings.TrimPrefix(v.Name, ".")] = v
			}
		}
	}
	return out, nil
}

// walk returns a subtree keyed by the OID suffix below base.
func (s *session) walk(base string) table {
	var pdus []gosnmp.SnmpPDU
	var err error
	if s.g.Version == gosnmp.Version1 {
		pdus, err = s.g.WalkAll(base)
	} else {
		pdus, err = s.g.BulkWalkAll(base)
	}
	out := make(table, len(pdus))
	if err != nil && len(pdus) == 0 {
		return out
	}
	prefix := base + "."
	for _, p := range pdus {
		name := strings.TrimPrefix(p.Name, ".")
		if strings.HasPrefix(name, prefix) && present(p) {
			out[name[len(prefix):]] = p
		}
	}
	return out
}

func present(p gosnmp.SnmpPDU) bool {
	switch p.Type {
	case gosnmp.NoSuchObject, gosnmp.NoSuchInstance, gosnmp.EndOfMibView, gosnmp.Null:
		return false
	}
	return true
}

// errNoResponse marks a device that didn't answer the system group.
var errNoResponse = errors.New("no response")

// ---------------------------------------------------------------- value helpers

// num returns a PDU as a number. Octet strings that hold a number are parsed too.
func num(p gosnmp.SnmpPDU) (float64, bool) {
	switch v := p.Value.(type) {
	case int:
		return float64(v), true
	case int64:
		return float64(v), true
	case uint:
		return float64(v), true
	case uint32:
		return float64(v), true
	case uint64:
		return float64(v), true
	case float32:
		return float64(v), true
	case float64:
		return v, true
	case *big.Int:
		f, _ := new(big.Float).SetInt(v).Float64()
		return f, true
	case []byte:
		t := strings.TrimSpace(clean(string(v)))
		if f, err := strconv.ParseFloat(t, 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
			return f, true
		}
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
			return f, true
		}
	}
	return 0, false
}

// u64 returns a counter value.
func u64(p gosnmp.SnmpPDU) (uint64, bool) {
	switch v := p.Value.(type) {
	case uint:
		return uint64(v), true
	case uint32:
		return uint64(v), true
	case uint64:
		return v, true
	case int:
		if v >= 0 {
			return uint64(v), true
		}
	case *big.Int:
		return v.Uint64(), true
	}
	return 0, false
}

// str returns a PDU as printable text.
func str(p gosnmp.SnmpPDU) string {
	switch v := p.Value.(type) {
	case []byte:
		return clean(string(v))
	case string:
		if p.Type == gosnmp.ObjectIdentifier {
			return strings.TrimPrefix(v, ".")
		}
		return clean(v)
	case nil:
		return ""
	default:
		if f, ok := num(p); ok {
			return strconv.FormatFloat(f, 'f', -1, 64)
		}
		return clean(fmt.Sprint(v))
	}
}

// clean keeps printable ASCII and drops the degree sign and quotes around values.
func clean(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= 0x20 && r <= 0x7e {
			b.WriteRune(r)
		}
	}
	return strings.TrimSpace(strings.Trim(strings.TrimSpace(b.String()), `"`))
}

// mac formats raw bytes as a MAC address.
func mac(p gosnmp.SnmpPDU) string {
	b, ok := p.Value.([]byte)
	if !ok || len(b) != 6 {
		return ""
	}
	return fmt.Sprintf("%02x:%02x:%02x:%02x:%02x:%02x", b[0], b[1], b[2], b[3], b[4], b[5])
}

// ptr returns the number in t[idx] times scale, or nil.
func (t table) num(idx string, scale float64) *float64 {
	p, ok := t[idx]
	if !ok {
		return nil
	}
	f, ok := num(p)
	if !ok {
		return nil
	}
	return snmp.F(f * scale)
}

// pos is like num but treats negative values (APC's -1 "not supported") as missing.
func (t table) pos(idx string, scale float64) *float64 {
	v := t.num(idx, scale)
	if v == nil || *v < 0 {
		return nil
	}
	return v
}

func (t table) str(idx string) string {
	if p, ok := t[idx]; ok {
		return str(p)
	}
	return ""
}

// keys returns the table's indexes in numeric OID order.
func (t table) keys() []string {
	out := make([]string, 0, len(t))
	for k := range t {
		out = append(out, k)
	}
	sortIndexes(out)
	return out
}

func sortIndexes(idx []string) {
	sort.Slice(idx, func(i, j int) bool { return cmpIndex(idx[i], idx[j]) < 0 })
}

func cmpIndex(a, b string) int {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(pa) && i < len(pb); i++ {
		na, ea := strconv.Atoi(pa[i])
		nb, eb := strconv.Atoi(pb[i])
		if ea == nil && eb == nil {
			if na != nb {
				return na - nb
			}
			continue
		}
		if c := strings.Compare(pa[i], pb[i]); c != 0 {
			return c
		}
	}
	return len(pa) - len(pb)
}

// union returns the sorted union of several tables' indexes.
func union(ts ...table) []string {
	seen := map[string]bool{}
	var out []string
	for _, t := range ts {
		for k := range t {
			if !seen[k] {
				seen[k] = true
				out = append(out, k)
			}
		}
	}
	sortIndexes(out)
	return out
}

func scalar(m map[string]gosnmp.SnmpPDU, oid string, scale float64) *float64 {
	p, ok := m[oid]
	if !ok {
		return nil
	}
	f, ok := num(p)
	if !ok {
		return nil
	}
	return snmp.F(f * scale)
}

func scalarStr(m map[string]gosnmp.SnmpPDU, oid string) string {
	if p, ok := m[oid]; ok {
		return str(p)
	}
	return ""
}
