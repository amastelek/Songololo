package snmppoll

import (
	"encoding/hex"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/gosnmp/gosnmp"
	"github.com/henrygd/beszel/internal/entities/snmp"
	"github.com/henrygd/beszel/internal/oui"
)

// Many devices run the stock Net-SNMP agent (UniFi switches and gateways, NAS boxes,
// OpenWrt routers, appliances on embedded Linux) and report the generic Net-SNMP
// sysObjectID, so the enterprise number names no vendor. identify looks for other
// evidence, most specific first:
//
//  1. a vendor enterprise MIB the device implements (first subtree under 1.3.6.1.4.1
//     other than UCD/Net-SNMP),
//  2. signatures in the SNMP configuration, such as UniFi's "UBNT_public" VACM group,
//  3. the enterprise number in the SNMP engine ID,
//  4. the maker of the device's MAC address (bridge address, engine ID, ports),
//     looked up in the IEEE registry.
//
// Makers of network chips (Intel, Realtek, Broadcom...) identify a NIC, not the
// device, so they are recorded but not used as the vendor.

// identity is what identify found. How says where Vendor came from, for the node sheet.
type identity struct {
	Vendor     string
	How        string
	Mac        string // MAC the OUI lookup used
	MacOrg     string // its organisation, also when it was a chip maker
	Enterprise int    // vendor enterprise MIB found, 0 if none
}

// genericEnterprise reports whether a sysObjectID names no device vendor.
func genericEnterprise(sysObjectID string) bool {
	if sysObjectID == "" || genericSysObjectIDs[sysObjectID] {
		return true
	}
	switch enterpriseOf(sysObjectID) {
	case 0, 8072, 2021, 4413: // Net-SNMP, UCD, Broadcom reference platforms
		return true
	}
	return false
}

// mibSkip are enterprise subtrees that every Net-SNMP agent carries.
var mibSkip = map[int]bool{2021: true, 8072: true, 4413: true}

func identify(s *session, n *snmp.Node) identity {
	var id identity
	// 1. vendor enterprise MIB
	cur := "1.3.6.1.4.1"
	for range 8 {
		name, ok := s.next(cur)
		if !ok {
			break
		}
		e := enterpriseOf(name)
		if e == 0 {
			break // past the enterprises subtree
		}
		if mibSkip[e] {
			cur = fmt.Sprintf("1.3.6.1.4.1.%d", e+1)
			continue
		}
		id.Enterprise = e
		if v := enterprises[e]; v != "" {
			id.Vendor, id.How = v, fmt.Sprintf("enterprise MIB %d", e)
		}
		break
	}
	// 2. UniFi switches and gateways name their VACM group UBNT_public
	if id.Vendor == "" {
		for _, p := range s.walk("1.3.6.1.6.3.16.1.2.1.3") { // vacmGroupName
			if strings.Contains(strings.ToUpper(str(p)), "UBNT") {
				id.Vendor, id.How = "Ubiquiti", "SNMP group "+str(p)
				break
			}
		}
	}
	// 3. and 4. engine ID and MAC addresses
	v, _ := s.get("1.3.6.1.6.3.10.2.1.1.0", "1.3.6.1.2.1.17.1.1.0") // snmpEngineID, dot1dBaseBridgeAddress
	eng := engineBytes(v["1.3.6.1.6.3.10.2.1.1.0"])
	engEnt, engMac := parseEngineID(eng)
	if id.Vendor == "" && engEnt != 0 && !mibSkip[engEnt] && enterprises[engEnt] != "" {
		id.Vendor, id.How = enterprises[engEnt], fmt.Sprintf("SNMP engine ID (enterprise %d)", engEnt)
	}
	macs := []string{}
	if p, ok := v["1.3.6.1.2.1.17.1.1.0"]; ok {
		macs = append(macs, mac(p))
	}
	macs = append(macs, engMac)
	if !hasUsableMac(macs) {
		ift := s.walk("1.3.6.1.2.1.2.2.1.6") // ifPhysAddress
		for _, i := range ift.keys() {
			macs = append(macs, mac(ift[i]))
		}
	}
	for _, m := range macs {
		if !usableMac(m) {
			continue
		}
		if org := oui.Lookup(m); org != "" {
			id.Mac, id.MacOrg = m, org
			break
		}
	}
	if id.Vendor == "" && id.MacOrg != "" && !oui.ChipMaker(id.MacOrg) {
		id.Vendor, id.How = id.MacOrg, "MAC "+id.Mac[:8]
	}
	return id
}

// next returns the name of the first object after oid.
func (s *session) next(oid string) (string, bool) {
	pkt, err := s.g.GetNext([]string{oid})
	if err != nil || pkt == nil || pkt.Error != gosnmp.NoError || len(pkt.Variables) == 0 {
		return "", false
	}
	p := pkt.Variables[0]
	if p.Type == gosnmp.EndOfMibView || p.Type == gosnmp.NoSuchObject || p.Type == gosnmp.NoSuchInstance {
		return "", false
	}
	return strings.TrimPrefix(p.Name, "."), true
}

var reHexString = regexp.MustCompile(`^[0-9a-fA-F]{10,64}$`)

// engineBytes returns the engine ID bytes. Some agents (UniFi) return it as hex text.
func engineBytes(p gosnmp.SnmpPDU) []byte {
	b, ok := p.Value.([]byte)
	if !ok {
		return nil
	}
	t := strings.Trim(string(b), `" `)
	if len(t)%2 == 0 && reHexString.MatchString(t) {
		if d, err := hex.DecodeString(t); err == nil {
			return d
		}
	}
	return b
}

// parseEngineID returns the enterprise number and, for MAC-format IDs, the MAC (RFC 3411).
func parseEngineID(b []byte) (int, string) {
	if len(b) < 5 || b[0]&0x80 == 0 {
		return 0, ""
	}
	ent := int(b[0]&0x7f)<<24 | int(b[1])<<16 | int(b[2])<<8 | int(b[3])
	if b[4] == 3 && len(b) >= 11 {
		m := b[5:11]
		return ent, fmt.Sprintf("%02x:%02x:%02x:%02x:%02x:%02x", m[0], m[1], m[2], m[3], m[4], m[5])
	}
	return ent, ""
}

// usableMac is a factory-assigned unicast MAC (not zero, broadcast, multicast or locally administered).
func usableMac(m string) bool {
	if len(m) != 17 || m == "00:00:00:00:00:00" || strings.EqualFold(m, "ff:ff:ff:ff:ff:ff") {
		return false
	}
	b, err := strconv.ParseUint(m[:2], 16, 8)
	return err == nil && b&0x03 == 0
}

func hasUsableMac(ms []string) bool {
	for _, m := range ms {
		if usableMac(m) {
			return true
		}
	}
	return false
}
