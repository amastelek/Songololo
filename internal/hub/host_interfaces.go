package hub

import (
	"net/http"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

// getHostInterfaces handles GET /api/beszel/system-interfaces?system=ID: the network
// interfaces of a system's own host, read live by its agent (fork addition).
func (h *Hub) getHostInterfaces(e *core.RequestEvent) error {
	systemId := e.Request.URL.Query().Get("system")
	if systemId == "" {
		return e.BadRequestError("system is required", nil)
	}
	system, err := h.sm.GetSystem(systemId)
	if err != nil || !system.HasUser(e.App, e.Auth) {
		return e.NotFoundError("", nil)
	}
	if system.GetStatus() != "up" {
		return e.BadRequestError("The system is not connected", nil)
	}
	out, err := system.HostInterfaces(e.Request.URL.Query().Get("modules") != "0")
	if err != nil {
		return agentError(e, err)
	}
	return e.JSON(http.StatusOK, out)
}
