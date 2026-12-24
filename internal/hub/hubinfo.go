package hub

import (
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

// Hub info (fork addition): the hub process's own running time and the hub host's system
// uptime, shown next to the logo. Host uptime comes from /proc/uptime (Linux); where that
// isn't available the field is simply omitted.

// hubStart is set at process start, so now-hubStart is how long the hub has been running.
var hubStart = time.Now()

// hostUptimeSeconds reads the host's uptime from /proc/uptime, or returns 0 if unavailable.
func hostUptimeSeconds() int64 {
	b, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0
	}
	fields := strings.Fields(string(b))
	if len(fields) == 0 {
		return 0
	}
	secs, err := strconv.ParseFloat(fields[0], 64)
	if err != nil {
		return 0
	}
	return int64(secs)
}

// hubInfoRoute answers GET /api/beszel/hubinfo.
func (h *Hub) hubInfoRoute(e *core.RequestEvent) error {
	return e.JSON(http.StatusOK, map[string]any{
		"hubUptime":  int64(time.Since(hubStart).Seconds()),
		"hostUptime": hostUptimeSeconds(),
	})
}
