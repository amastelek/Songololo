package oui

import (
	"slices"
	"testing"
)

func TestCameraMakers(t *testing.T) {
	makers := CameraMakers()
	for mac, want := range map[string]string{
		"00:40:8c:00:00:01": "Axis", "00:09:18:00:00:01": "Hanwha", "e4:30:22:00:00:01": "Hanwha",
		"48:ea:63:00:00:01": "Uniview", "00:04:63:00:00:01": "Bosch Security", "00:02:d1:00:00:01": "Vivotek",
		"00:18:85:00:00:01": "Avigilon", "00:04:7d:00:00:01": "Pelco", "20:bb:bc:00:00:01": "Ezviz",
		"a8:31:62:00:00:01": "Imou", "1c:c3:16:00:00:01": "Milesight", "d4:2d:c5:00:00:01": "i-PRO",
	} {
		if v := Vendor(mac); v != want || !slices.Contains(makers, v) {
			t.Errorf("%s: %s, want %s", mac, v, want)
		}
	}
	// every maker is in the registry, under a name that isn't spelled wrong here
	found := map[string]bool{}
	for prefix := range ouiTable {
		found[Lookup(prefix)] = true
	}
	for _, m := range makers {
		if !found[m] {
			t.Errorf("%s: no MAC prefix", m)
		}
	}
	// their other products
	for _, org := range []string{"Samsung Electronics Co.,Ltd", "Robert Bosch GmbH", "Ubiquiti Inc", "Motorola Solutions Inc.", "Sony Corporation"} {
		if slices.Contains(makers, ShortOrg(org)) {
			t.Errorf("%s isn't a camera maker", org)
		}
	}
}

// The logo is the maker's own, or none.
func TestCameraIcons(t *testing.T) {
	Org("000000")
	own := map[string]string{"Hikvision": "hikvision", "Dahua": "dahua", "Axis": "axis", "Vivotek": "viv", "Mobotix": "mob", "March Networks": "mar"}
	makers := CameraMakers()
	for prefix, org := range ouiTable {
		if v := Lookup(prefix); slices.Contains(makers, v) && IconFor(prefix, org, v) != own[v] {
			t.Errorf("%s %s: icon %q", prefix, org, IconFor(prefix, org, v))
		}
	}
}
