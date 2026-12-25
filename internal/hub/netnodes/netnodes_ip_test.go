//go:build testing

package netnodes

import (
	"fmt"
	"testing"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"github.com/stretchr/testify/require"
)

func TestIPv4First(t *testing.T) {
	rec := core.NewRecord(core.NewBaseCollection("x"))
	fresh := []IP{{IP: "10.10.1.5", Seen: 1}} // seen longest ago
	for i := range 12 {
		fresh = append(fresh, IP{IP: fmt.Sprintf("2001:db8::%d", i+1), Seen: int64(100 + i)})
	}
	list := mergeIPs(rec, fresh, 0)
	require.Len(t, list, maxIPs)
	require.Equal(t, "10.10.1.5", primaryIP(list))
	require.Equal(t, "2001:db8::12", list[0].IP) // still newest first
	require.Equal(t, "10.0.0.1", primaryIP([]IP{{IP: "fe80::1"}, {IP: "169.254.3.4"}, {IP: "10.0.0.1"}}))
	require.Equal(t, "169.254.3.4", primaryIP([]IP{{IP: "2001:db8::1"}, {IP: "169.254.3.4"}}))
	require.Equal(t, "2001:db8::1", primaryIP([]IP{{IP: "fe80::1"}, {IP: "2001:db8::1"}}))
	require.Equal(t, "", primaryIP(nil))
}
