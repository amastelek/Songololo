//go:build testing

package systems

import "testing"

func TestNameFollowsSysName(t *testing.T) {
	cases := []struct {
		name, dev, oldSys, newSys, want string
		changed                         bool
	}{
		// discovered device whose hostname changed on the device: follow it
		{"hostname changed", "sw01", "sw01", "sw99", "sw99", true},
		{"fqdn first label", "sw01", "sw01.corp", "sw99.corp.net", "sw99", true},
		// no change in sysName: nothing to do
		{"unchanged", "sw01", "sw01", "sw01", "sw01", false},
		// operator typed a custom name: leave it alone
		{"custom name", "Core-SW-1", "sw01", "sw99", "Core-SW-1", false},
		// a device named after its IP/host, not the hostname: leave it alone
		{"host named", "10.0.0.5", "sw01", "sw99", "10.0.0.5", false},
		// empty stored name adopts the hostname
		{"empty name", "", "", "sw99", "sw99", true},
		// no sysName reported: keep the stored name
		{"no sysname", "sw01", "sw01", "", "sw01", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, changed := nameFollowsSysName(c.dev, c.oldSys, c.newSys)
			if got != c.want || changed != c.changed {
				t.Fatalf("nameFollowsSysName(%q,%q,%q) = (%q,%v), want (%q,%v)",
					c.dev, c.oldSys, c.newSys, got, changed, c.want, c.changed)
			}
		})
	}
}
