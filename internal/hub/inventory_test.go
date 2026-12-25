//go:build testing

package hub

import (
	"fmt"
	"testing"

	"ganigeorgiev.com/pocketbase/dbx"
	"github.com/stretchr/testify/require"
)

func TestTopVendors(t *testing.T) {
	app, ins := pingApp(t)
	n := 0
	add := func(vendor, icon string, count int) {
		for range count {
			n++
			ins("network_nodes", dbx.Params{"id": fmt.Sprint("n", n), "system": "sys000000000001", "mac": fmt.Sprintf("00:00:00:00:00:%02x", n), "vendor": vendor, "icon": icon})
		}
	}
	add("Private (random)", "", 9)
	add("Unknown", "", 8)
	add("Cisco", "cis", 4)
	add("Ubiquiti", "", 1)
	add("Ubiquiti", "ubi", 5)
	add("Apple", "", 1)
	require.Equal(t, []vendorCount{{"Ubiquiti", "ubi", 6}, {"Cisco", "cis", 4}}, topVendors(app, 2))
}
