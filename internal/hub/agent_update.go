package hub

// Songololo fork: "Update agent" in a system's menu has the agent download this hub's
// agent binary and restart into it.

import (
	"net/http"
	"strings"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"github.com/henrygd/beszel"
	"github.com/henrygd/beszel/internal/entities/agentupdate"
)

// POST /api/beszel/agent/update?system=ID
func (h *Hub) updateAgent(e *core.RequestEvent) error {
	if e.Auth == nil || e.Auth.GetString("role") == "readonly" {
		return e.ForbiddenError("", nil)
	}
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
	req := agentupdate.Request{BaseURL: h.hubBaseURL(e), Sums: map[string]string{}, Version: beszel.Version}
	for _, p := range agentPlatforms {
		goos, arch, _ := strings.Cut(p, "/")
		if path, ok := h.findAgentBinary(goos, arch); ok {
			if sum, err := agentSha256(path); err == nil {
				req.Sums[p] = sum
			}
		}
	}
	if len(req.Sums) == 0 {
		return e.BadRequestError("This hub has no agent binaries to send; put them in "+h.agentBinDirs()[0], nil)
	}
	out, err := system.AgentUpdate(req)
	if err != nil {
		return agentError(e, err)
	}
	return e.JSON(http.StatusOK, map[string]any{"from": out.From, "to": out.To, "path": out.Path})
}
