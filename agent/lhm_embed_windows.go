//go:build windows && !no_lhm

package agent

import "embed"

//go:embed all:lhm/bin/Release/net48
var lhmFs embed.FS

const hasLHM = true
