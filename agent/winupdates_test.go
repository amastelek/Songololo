//go:build testing

package agent

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseWindowsUpdates(t *testing.T) {
	r, err := parseWindowsUpdates("{\"updates\":[{\"title\":\"2026-12 Cumulative Update for Windows Server 2022 (KB5070884)\",\"kb\":\"KB5070884\",\"security\":true},{\"title\":\"Aktualisierung für .NET\",\"kb\":\"\",\"security\":false}]}\r\n")
	require.NoError(t, err)
	require.Equal(t, []uint16{2, 1}, r.counts)
	require.Equal(t, "KB5070884", r.packages[0].Available)
	r, err = parseWindowsUpdates(`{"updates":[]}`)
	require.NoError(t, err)
	require.Equal(t, []uint16{0, 0}, r.counts)
	_, err = parseWindowsUpdates("")
	require.Error(t, err)
}
