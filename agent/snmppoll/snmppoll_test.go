package snmppoll

import (
	"slices"

	"github.com/gosnmp/gosnmp"
	"github.com/henrygd/beszel/internal/oui"
	"testing"
)

func TestExpandRanges(t *testing.T) {
	cases := []struct {
		in   []string
		max  int
		want []string
	}{
		{[]string{"10.0.0.5"}, 10, []string{"10.0.0.5"}},
		{[]string{"10.0.0.0/30"}, 10, []string{"10.0.0.1", "10.0.0.2"}},
		{[]string{"10.0.0.8/31"}, 10, []string{"10.0.0.8", "10.0.0.9"}},
		{[]string{"10.0.0.10-12"}, 10, []string{"10.0.0.10", "10.0.0.11", "10.0.0.12"}},
		{[]string{"10.0.0.254-10.0.1.1"}, 10, []string{"10.0.0.254", "10.0.0.255", "10.0.1.0", "10.0.1.1"}},
		{[]string{"10.0.0.1", "10.0.0.1"}, 10, []string{"10.0.0.1"}},
		{[]string{"10.0.0.0/24"}, 3, []string{"10.0.0.1", "10.0.0.2", "10.0.0.3"}},
	}
	for _, c := range cases {
		got, err := ExpandRanges(c.in, c.max)
		if err != nil {
			t.Fatalf("%v: %v", c.in, err)
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%v: got %v want %v", c.in, got, c.want)
		}
	}
	for _, bad := range []string{"10.0.0.9-10.0.0.1", "nonsense range!", "10.0.0.0/33"} {
		if _, err := ExpandRanges([]string{bad}, 10); err == nil {
			t.Errorf("%q: expected an error", bad)
		}
	}
}

func TestDecodeInt64(t *testing.T) {
	// 89551842 Wh = 0x0556_73E2, big endian word order
	v, ok := decodeInt64([]uint16{0, 0, 0x0556, 0x73E2})
	if !ok || v != 89551842 {
		t.Fatalf("big endian: got %d %v", v, ok)
	}
	// same value with the low dword first
	v, ok = decodeInt64([]uint16{0x0556, 0x73E2, 0, 0})
	if !ok || v != 89551842 {
		t.Fatalf("swapped: got %d %v", v, ok)
	}
	if _, ok := decodeInt64([]uint16{0x8000, 0, 0, 0}); ok {
		t.Fatal("invalid marker accepted")
	}
	if _, ok := decodeInt64([]uint16{1, 2}); ok {
		t.Fatal("short read accepted")
	}
}

func TestVendorName(t *testing.T) {
	if v := vendorName("1.3.6.1.4.1.4413", "USW-24-POE, 6.5.59.14777, Linux 3.6.5", nil); v != "Ubiquiti" {
		t.Errorf("UniFi switch: %q", v)
	}
	if v := vendorName("1.3.6.1.4.1.8072.3.2.10", "Linux fileserver 6.1.0", nil); v == "Ubiquiti" {
		t.Errorf("plain Linux reported as %q", v)
	}
	if v := vendorName("1.3.6.1.4.1.14988.1", "RouterOS CCR2004", []string{"mikrotik"}); v != "MikroTik" {
		t.Errorf("MikroTik: %q", v)
	}
}

func TestIdentifyHelpers(t *testing.T) {
	for in, want := range map[string]string{
		"Ubiquiti Inc": "Ubiquiti", "Cisco Systems, Inc": "Cisco", "Hangzhou Hikvision Digital Technology Co.,Ltd.": "Hikvision",
		"Routerboard.com": "MikroTik", "Intel Corporate": "Intel", "Synology Incorporated": "Synology",
		"Acme Widgets GmbH": "Acme Widgets", "Foo Bar Co., Ltd.": "Foo Bar",
	} {
		if got := oui.ShortOrg(in); got != want {
			t.Errorf("shortOrg(%q) = %q, want %q", in, got, want)
		}
	}
	// UniFi returns the engine ID as hex text
	ent, m := parseEngineID(engineBytes(gosnmp.SnmpPDU{Type: gosnmp.OctetString, Value: []byte("80006a920358d61f9b5011")}))
	if ent != 27282 || m != "58:d6:1f:9b:50:11" {
		t.Errorf("parseEngineID = %d %q", ent, m)
	}
	if got := oui.Lookup("58:d6:1f:9b:50:11"); got != "Ubiquiti" {
		t.Errorf("ouiLookup = %q", got)
	}
	if usableMac("02:00:00:00:00:01") || usableMac("00:00:00:00:00:00") || !usableMac("3c:fd:fe:11:22:33") {
		t.Error("usableMac")
	}
	if !oui.ChipMaker(oui.Lookup("3c:fd:fe:11:22:33")) || oui.ChipMaker("Ubiquiti") {
		t.Error("chipMaker")
	}
	if !genericEnterprise("1.3.6.1.4.1.8072.3.2.10") || genericEnterprise("1.3.6.1.4.1.9.1.1208") {
		t.Error("genericEnterprise")
	}
}
