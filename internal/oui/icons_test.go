package oui

import "testing"

func TestIconCodes(t *testing.T) {
	for _, c := range [][3]string{
		{"Ubiquiti Inc", "Ubiquiti", "ubi"}, {"Cisco Systems, Inc", "Cisco", "cis"}, {"Routerboard.com", "MikroTik", "rbd"},
		{"Hangzhou Hikvision Digital Technology Co.,Ltd.", "Hikvision", ""}, {"Shenzhen Connection Technology", "x", ""},
		{"NEC Corporation", "NEC", "nec"}, {"ASUSTek COMPUTER INC.", "ASUS", "asu"}, {"Hewlett Packard", "HP", "hp"},
		{"Intel Corporate", "Intel", "int"}, {"CANON INC.", "Canon", "can"}, {"American Power Conversion Corp", "APC", "apc"},
		{"Synology Incorporated", "Synology", "syn"}, {"Dell Inc.", "Dell", "dell"}, {"Super Micro Computer, Inc.", "Supermicro", "sum"},
		{"Aztec Systems", "Aztec", ""}, {"Apple, Inc.", "Apple", "apl"},
	} {
		if got := IconCode(c[0], c[1]); got != c[2] {
			t.Errorf("IconCode(%q) = %q, want %q", c[0], got, c[2])
		}
	}
}
