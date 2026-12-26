package snmppoll

import (
	"testing"

	"github.com/henrygd/beszel/internal/entities/snmp"
	"github.com/stretchr/testify/require"
)

func TestRouteIndexes(t *testing.T) {
	for index, want := range map[string][2]string{
		"1.4.10.2.0.0.16.2.0.0.1.4.10.1.0.254":                  {"10.2.0.0/16", "10.1.0.254"},
		"1.4.0.0.0.0.0.3.0.0.2.1.4.10.1.0.1":                    {"0.0.0.0/0", "10.1.0.1"},
		"1.4.10.1.0.0.24.2.0.0.0.0":                             {"10.1.0.0/24", "invalid IP"},
		"2.16.32.1.13.184.0.0.0.0.0.0.0.0.0.0.0.0.32.2.0.0.0.0": {"2001:db8::/32", "invalid IP"},
		"3.8.10.1.0.0.0.0.0.5.24.0.3.8.10.1.0.1.0.0.0.5":        {"10.1.0.0/24", "10.1.0.1"},
	} {
		dest, via, ok := parseInetIndex(index)
		require.True(t, ok, index)
		require.Equal(t, want, [2]string{dest.String(), via.String()}, index)
	}
	for _, index := range []string{"", "1", "1.4.10.2", "1.4.10.2.0.0.99.0.1.0", "1.4.10.2.0.0.16.9.0.0.1.4.1.1.1.1", "1.4.10.2.0.300.16.0.0.0", "x.y"} {
		_, _, ok := parseInetIndex(index)
		require.False(t, ok, index)
	}
	dest, via, ok := parseCidrIndex("10.2.0.0.255.255.0.0.0.10.1.0.254")
	require.True(t, ok)
	require.Equal(t, "10.2.0.0/16 10.1.0.254", dest.String()+" "+via.String())
	_, _, ok = parseCidrIndex("10.2.0.0.255.0.255.0.0.10.1.0.254")
	require.False(t, ok)
}

func TestSortRoutes(t *testing.T) {
	list := []snmp.Route{{Dest: "10.10.0.0/16"}, {Dest: "2001:db8::/32"}, {Dest: "10.2.0.0/24"}, {Dest: "10.2.0.0/16"}, {Dest: "0.0.0.0/0", Metric: 9}, {Dest: "0.0.0.0/0", Metric: 1}}
	sortRoutes(list)
	var got []string
	for _, r := range list {
		got = append(got, r.Dest)
	}
	require.Equal(t, []string{"0.0.0.0/0", "0.0.0.0/0", "10.2.0.0/16", "10.2.0.0/24", "10.10.0.0/16", "2001:db8::/32"}, got)
	require.Equal(t, int64(1), list[0].Metric)
}
