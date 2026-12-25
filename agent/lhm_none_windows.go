//go:build windows && no_lhm

package agent

import "embed"

// Built without the LibreHardwareMonitor helper: it needs the .NET SDK (fork addition).
var lhmFs embed.FS

const hasLHM = false
