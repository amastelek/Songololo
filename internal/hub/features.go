package hub

import (
	"encoding/json"
	"net/http"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"github.com/henrygd/beszel/internal/hub/features"
)

// Feature switches (fork addition): stored as one songololo_settings record.
const featuresKey = "features"

// loadFeatures reads the stored switches into the features package.
func (h *Hub) loadFeatures() {
	states := map[string]bool{}
	if rec, err := h.FindFirstRecordByData(settingsCol, "key", featuresKey); err == nil {
		_ = json.Unmarshal([]byte(rec.GetString("value")), &states)
	}
	features.Set(states)
}

func (h *Hub) saveFeatures(states map[string]bool) error {
	col, err := h.FindCachedCollectionByNameOrId(settingsCol)
	if err != nil {
		return err
	}
	rec, err := h.FindFirstRecordByData(settingsCol, "key", featuresKey)
	if err != nil {
		rec = core.NewRecord(col)
		rec.Set("key", featuresKey)
	}
	rec.Set("value", states)
	if err := h.SaveNoValidate(rec); err != nil {
		return err
	}
	features.Set(states)
	return nil
}

// featuresRoute handles GET and PUT /api/beszel/features. A PUT body holds the
// switches to change, e.g. {"energy": false}; read-only users can't change them.
func (h *Hub) featuresRoute(e *core.RequestEvent) error {
	canEdit := e.Auth != nil && e.Auth.GetString("role") != "readonly"
	if e.Request.Method == http.MethodPut {
		if !canEdit {
			return e.ForbiddenError("Read-only users can't change this", nil)
		}
		var body map[string]bool
		if err := e.BindBody(&body); err != nil {
			return e.BadRequestError("bad body", err)
		}
		before := features.States()
		states := features.States()
		for _, n := range features.All {
			if v, ok := body[n]; ok {
				states[n] = v
			}
		}
		if err := h.saveFeatures(states); err != nil {
			return err
		}
		h.applyFeatureChange(before, states)
	}
	return e.JSON(http.StatusOK, map[string]any{"features": features.States(), "canEdit": canEdit})
}

// applyFeatureChange starts or stops the work behind switches that changed.
func (h *Hub) applyFeatureChange(before, after map[string]bool) {
	if before[features.SNMP] != after[features.SNMP] {
		// the agents get an empty target list when SNMP is off, their devices when on
		var ids []string
		_ = h.DB().NewQuery("SELECT id FROM systems").Column(&ids)
		for _, id := range ids {
			h.sm.MarkSnmpChanged(id)
		}
	}
	if (after[features.Nodes] && !before[features.Nodes]) || (after[features.LLDP] && !before[features.LLDP]) {
		go h.pollHostNeighbours()
	}
}
