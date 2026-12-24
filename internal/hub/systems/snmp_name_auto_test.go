//go:build testing

package systems

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNameFollowsSysNameCases(t *testing.T) {
	for _, c := range []struct{ name, host, old, new, taken, want string }{
		{"Uninitialized-10.10.248.126", "10.10.248.126", "AHU8", "AHU8", "", "AHU8"}, // already missed the change
		{"Uninitialized-10.0.0.5-2", "10.0.0.5", "", "AHU9", "", "AHU9"},
		{"Uninitialized", "10.0.0.6", "AHU1", "AHU1", "", "AHU1"},
		{"Uninitialized-10.0.0.7", "10.0.0.7", "", "AHU8", "AHU8", "AHU8-10.0.0.7"}, // name in use
		{"AHU8-10.0.0.7", "10.0.0.7", "AHU8", "AHU8", "AHU8", "AHU8-10.0.0.7"},
		{"10", "10.0.0.8", "10.0.0.8", "10.0.0.8", "", "10.0.0.8"},
		{"10.0.0.9", "10.0.0.9", "", "sw9.corp", "", "sw9"},
		{"sw1", "10.0.0.1", "sw1.corp", "sw2.corp", "", "sw2"},
		{"Core switch", "10.0.0.1", "sw1", "sw2", "", "Core switch"},
		{"Core switch", "10.0.0.1", "", "sw2", "", "Core switch"},
		{"sw1", "10.0.0.1", "sw1", "", "", "sw1"},
	} {
		got, changed := nameFollowsSysName(c.name, c.host, c.old, c.new, func(s string) bool { return c.taken != "" && s == c.taken })
		require.Equal(t, c.want, got, "%+v", c)
		require.Equal(t, c.want != c.name, changed, "%+v", c)
	}
}
