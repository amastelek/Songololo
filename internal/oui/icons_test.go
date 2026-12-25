package oui

import "testing"

func TestIconCodes(t *testing.T) {
	for _, c := range [][3]string{
		{"Ubiquiti Inc", "Ubiquiti", "ubi"}, {"Cisco Systems, Inc", "Cisco", "cis"}, {"Routerboard.com", "MikroTik", "rbd"},
		{"Hangzhou Hikvision Digital Technology Co.,Ltd.", "Hikvision", "hikvision"}, {"Zhejiang Uniview Technologies", "Uniview", ""}, {"Shenzhen Connection Technology", "x", ""},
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

func TestIconForOwnIcons(t *testing.T) {
	for _, c := range []struct{ mac, want string }{
		{"a4:14:37:00:00:01", "hikvision"},
		{"C0-56-E3-00-00-01", "hikvision"},
		{"00:0b:dc:12:34:56", "akcp"},
		{"08:ed:ed:1a:a0:4e", "dahua"},
		{"bc:32:5f:00:00:01", "dahua"},
		{"00:11:2d:ff:e2:b4", "ipulse"},
		{"00:02:99:00:00:01", "vertiv"},
		{"00:80:67:12:34:56", "apc"},
	} {
		if got := IconFor(c.mac, Org(c.mac), Vendor(c.mac)); got != c.want {
			t.Errorf("IconFor(%s) = %q, want %q (org %q)", c.mac, got, c.want, Org(c.mac))
		}
	}
	// other Hikvision and Dahua prefixes get the logo by name
	if got := IconCode("Hangzhou Hikvision Digital Technology Co.,Ltd.", "Hikvision"); got != "hikvision" {
		t.Errorf("by name: %q", got)
	}
	if got := IconCode("Zhejiang Dahua Technology Co., Ltd.", "Dahua"); got != "dahua" {
		t.Errorf("by name: %q", got)
	}
	// a name that only contains the letters isn't matched
	if got := IconCode("Shikvisionary Ltd", ""); got == "hikvision" {
		t.Errorf("matched inside a word")
	}
}

func TestSquareDIsAPC(t *testing.T) {
	for _, mac := range []string{"00:80:67:12:34:56", "00:c0:b7:12:34:56"} {
		if v := Vendor(mac); v != "APC" {
			t.Errorf("%s: %s", mac, v)
		}
		if c := IconFor(mac, Org(mac), Vendor(mac)); c != "apc" {
			t.Errorf("%s: icon %s", mac, c)
		}
	}
}
