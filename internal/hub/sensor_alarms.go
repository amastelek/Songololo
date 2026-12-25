package hub

import (
	"log/slog"

	"github.com/henrygd/beszel/internal/alerts"
)

// sendSensorAlarm notifies everyone who has the system (fork addition). SendAlert leaves out
// users without access to it, and those in their quiet hours.
func (h *Hub) sendSensorAlarm(systemId, title, message string) {
	var users []string
	if err := h.DB().Select("user").From("user_settings").Column(&users); err != nil {
		slog.Error("Sensor alarm", "err", err)
		return
	}
	for _, user := range users {
		if err := h.SendAlert(alerts.AlertMessageData{UserID: user, SystemID: systemId, Title: title, Message: message,
			Link: h.MakeLink("snmp"), LinkText: "View SNMP nodes"}); err != nil {
			slog.Error("Sensor alarm not sent", "user", user, "err", err)
		}
	}
}
