// Package oui names the maker of a MAC address from the IEEE registry (MA-L).
//
// The registry is built in (oui.tsv.gz, made by tools/gen-oui.py). A newer copy on
// the host is read too: /usr/share/hwdata/oui.txt (openSUSE, Fedora: hwdata),
// /usr/share/ieee-data/oui.txt (Debian, Ubuntu: ieee-data), or SONGOLOLO_OUI_FILE.
package oui

import (
	"bufio"
	"bytes"
	"compress/gzip"
	_ "embed"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

//go:embed oui.tsv.gz
var ouiEmbedded []byte

// System copies of the IEEE registry, newer than the embedded one after distribution updates
// (openSUSE/Fedora hwdata, Debian/Ubuntu ieee-data). SONGOLOLO_OUI_FILE names another.
var ouiSystemFiles = []string{"/usr/share/hwdata/oui.txt", "/usr/share/ieee-data/oui.txt", "/var/lib/ieee-data/oui.txt", "/usr/share/misc/oui.txt"}

var (
	ouiOnce  sync.Once
	ouiTable map[string]string // "58D61F" -> organisation as registered
)

func loadOUI() {
	ouiTable = make(map[string]string, 40000)
	if zr, err := gzip.NewReader(bytes.NewReader(ouiEmbedded)); err == nil {
		sc := bufio.NewScanner(zr)
		for sc.Scan() {
			if k, v, ok := strings.Cut(sc.Text(), "\t"); ok {
				ouiTable[k] = v
			}
		}
	}
	files := ouiSystemFiles
	if f := os.Getenv("SONGOLOLO_OUI_FILE"); f != "" {
		files = append(files, f)
	}
	for _, f := range files {
		readOUIFile(f)
	}
}

var reOUILine = regexp.MustCompile(`^([0-9A-Fa-f]{2})[-:]?([0-9A-Fa-f]{2})[-:]?([0-9A-Fa-f]{2})\s+(?:\(hex\)\s+)?(.+?)\s*$`)

// readOUIFile adds an IEEE oui.txt ("58-D6-1F   (hex)		Ubiquiti Inc") or a plain
// "58:D6:1F<tab>Name" list. Only prefixes the embedded table lacks or names differently are kept.
func readOUIFile(path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		t := sc.Text()
		if strings.Contains(t, "(base 16)") || strings.HasPrefix(t, "#") {
			continue
		}
		if m := reOUILine.FindStringSubmatch(t); m != nil {
			ouiTable[strings.ToUpper(m[1]+m[2]+m[3])] = m[4]
		}
	}
}

// Org returns the organisation a MAC prefix is registered to, as registered, or "".
func Org(m string) string {
	ouiOnce.Do(loadOUI)
	k := strings.ToUpper(strings.NewReplacer(":", "", "-", "", ".", "").Replace(m))
	if len(k) < 6 {
		return ""
	}
	return ouiTable[k[:6]]
}

// Lookup returns the short organisation name for a MAC, or "".
func Lookup(m string) string {
	ouiOnce.Do(loadOUI)
	k := strings.ToUpper(strings.NewReplacer(":", "", "-", "", ".", "").Replace(m))
	if len(k) < 6 {
		return ""
	}
	if name := cameraPrefixes[k[:6]]; name != "" {
		return name
	}
	return ShortOrg(ouiTable[k[:6]])
}

// orgAliases give the usual short names of registry organisations; checked by substring.
var orgAliases = []struct{ match, name string }{
	{"ubiquiti", "Ubiquiti"}, {"routerboard", "MikroTik"}, {"mikrotik", "MikroTik"}, {"cisco", "Cisco"},
	{"meraki", "Meraki"}, {"juniper", "Juniper"}, {"arista", "Arista"}, {"aruba", "Aruba"},
	{"hewlett packard enterprise", "HPE"}, {"hewlett packard", "HP"}, {"hewlett-packard", "HP"},
	{"huawei", "Huawei"}, {"h3c", "H3C"}, {"zte corp", "ZTE"}, {"tp-link", "TP-Link"}, {"tp link", "TP-Link"},
	{"netgear", "Netgear"}, {"d-link", "D-Link"}, {"zyxel", "Zyxel"}, {"draytek", "DrayTek"},
	{"fortinet", "Fortinet"}, {"palo alto", "Palo Alto"}, {"sonicwall", "SonicWall"}, {"watchguard", "WatchGuard"},
	{"sophos", "Sophos"}, {"check point", "Check Point"}, {"extreme networks", "Extreme"}, {"ruckus", "Ruckus"},
	{"cambium", "Cambium"}, {"mimosa", "Mimosa"}, {"teltonika", "Teltonika"}, {"peplink", "Peplink"},
	{"pismo labs", "Peplink"}, {"synology", "Synology"}, {"qnap", "QNAP"}, {"super micro", "Supermicro"},
	{"supermicro", "Supermicro"}, {"dell", "Dell"}, {"lenovo", "Lenovo"}, {"raspberry pi", "Raspberry Pi"},
	{"american power conversion", "APC"},
	{"schneider", "Schneider Electric"}, {"liebert", "Vertiv"}, {"vertiv", "Vertiv"}, {"eaton", "Eaton"},
	{"raritan", "Raritan"}, {"server technology", "Server Technology"}, {"rittal", "Rittal"}, {"cyberpower", "CyberPower"},
	{"allied telesis", "Allied Telesis"}, {"edgecore", "Edgecore"}, {"accton", "Accton"}, {"mellanox", "Mellanox"},
	{"nvidia", "NVIDIA"}, {"intel corp", "Intel"}, {"realtek", "Realtek"}, {"broadcom", "Broadcom"},
	{"marvell", "Marvell"}, {"qualcomm", "Qualcomm"}, {"atheros", "Qualcomm Atheros"}, {"mediatek", "MediaTek"},
	{"asustek", "ASUS"}, {"giga-byte", "Gigabyte"}, {"micro-star", "MSI"}, {"asrock", "ASRock"},
	{"vmware", "VMware"}, {"microsoft", "Microsoft"}, {"apple", "Apple"}, {"samsung", "Samsung"},
	{"espressif", "Espressif"}, {"texas instruments", "Texas Instruments"}, {"canon", "Canon"},
	{"square d", "APC"}, {"phoenix contact", "Phoenix Contact"}, {"siemens", "Siemens"},
	{"honeywell", "Honeywell"}, {"ricoh", "Ricoh"}, {"kyocera", "Kyocera"}, {"xerox", "Xerox"},
	{"brother industries", "Brother"}, {"lexmark", "Lexmark"}, {"seiko epson", "Epson"},
	{"konica minolta", "Konica Minolta"}, {"sharp corp", "Sharp"}, {"polycom", "Poly"}, {"yealink", "Yealink"},
	{"grandstream", "Grandstream"}, {"avaya", "Avaya"}, {"mitel", "Mitel"}, {"snom", "Snom"},
	{"google", "Google"}, {"amazon technologies", "Amazon"}, {"sonos", "Sonos"}, {"xiaomi", "Xiaomi"},
}

// Chip and board makers name a NIC or mainboard, not the device that runs the agent.
var chipMakers = map[string]bool{
	"Intel": true, "Realtek": true, "Broadcom": true, "Marvell": true, "Qualcomm": true, "Qualcomm Atheros": true,
	"MediaTek": true, "Mellanox": true, "NVIDIA": true, "VMware": true, "Microsoft": true, "ASUS": true,
	"Gigabyte": true, "MSI": true, "ASRock": true, "Texas Instruments": true, "Espressif": true,
}

var reChipOrg = regexp.MustCompile(`(?i)semiconductor|azurewave|wistron|hon hai|foxconn|quanta|inventec|pegatron|murata|xensource|parallels|liteon|lite-on|universal global|compal`)

func ChipMaker(org string) bool { return chipMakers[org] || reChipOrg.MatchString(org) }

var reOrgSuffix = regexp.MustCompile(`(?i)[\s,.]+(inc|incorporated|corp|corporate|corporation|co|company|ltd|limited|llc|l\.l\.c|gmbh|ag|s\.?a|b\.?v|ab|oy|plc|pty|pte|srl|s\.r\.l|s\.p\.a|spa|kg|kk|k\.k|as|a/s|sas|sarl|ltda|bhd|sdn)\.?$`)

// ShortOrg turns "Ubiquiti Inc" into "Ubiquiti" and "Hangzhou Hikvision Digital Technology Co.,Ltd." into "Hikvision".
func ShortOrg(org string) string {
	org = strings.TrimSpace(org)
	if org == "" {
		return ""
	}
	l := " " + strings.ToLower(org)
	for _, a := range cameraMakers {
		if strings.Contains(l, " "+a.match) {
			return a.name
		}
	}
	for _, a := range orgAliases {
		if strings.Contains(l, " "+a.match) { // match at the start of a word
			return a.name
		}
	}
	for {
		s := strings.TrimSpace(reOrgSuffix.ReplaceAllString(org, ""))
		if s == org || s == "" {
			break
		}
		org = s
	}
	return titleShouting(strings.TrimRight(org, ",. "))
}

// titleShouting writes all-capital words longer than four letters in title case
// ("SQUARE D" -> "Square D") and keeps acronyms (APC, QNAP, ZTE) as they are.
func titleShouting(s string) string {
	words := strings.Fields(s)
	for i, w := range words {
		if len(w) > 4 && w == strings.ToUpper(w) && strings.ToLower(w) != w {
			words[i] = w[:1] + strings.ToLower(w[1:])
		}
	}
	return strings.Join(words, " ")
}

// Random reports whether a MAC is locally administered (randomised by phones and
// laptops for privacy, or assigned to virtual machines and containers).
func Random(mac string) bool {
	if len(mac) < 2 {
		return false
	}
	b, err := strconv.ParseUint(mac[:2], 16, 8)
	return err == nil && b&0x02 != 0
}

// Vendor is the name to show for a MAC: its maker, "Private (random)" for locally
// administered addresses, or "Unknown".
func Vendor(mac string) string {
	if v := Lookup(mac); v != "" {
		return v
	}
	if Random(mac) {
		return "Private (random)"
	}
	return "Unknown"
}
