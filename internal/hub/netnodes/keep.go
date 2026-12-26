package netnodes

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"time"

	"github.com/henrygd/beszel/internal/entities/snmp"
	"github.com/henrygd/beszel/internal/hub/features"
)

// The agents read the tables every 10 minutes. They are kept in a file as well, so that after a
// restart of the hub the neighbours and wires are there at once (fork addition).

type keptTables struct {
	System    string       `json:"system"`
	Device    string       `json:"device"`
	Name      string       `json:"name"`
	Host      string       `json:"host,omitempty"`
	AgentHost bool         `json:"agentHost,omitempty"`
	Got       time.Time    `json:"got"`
	Tables    *snmp.Tables `json:"tables"`
}

// Keep sets the file for the tables, and takes what is in it. Call it before Start.
func (m *Manager) Keep(file string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.file = file
	raw, err := os.ReadFile(file)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			slog.Warn("Nodes tables not read", "err", err)
		}
		return
	}
	var list []keptTables
	if err := json.Unmarshal(raw, &list); err != nil {
		slog.Warn("Nodes tables not read", "err", err)
		return
	}
	now := time.Now()
	for _, k := range list {
		if k.Tables == nil || k.Device == "" || k.Got.After(now) || now.Sub(k.Got) > staleTables {
			continue
		}
		if !features.On(features.LLDP) {
			k.Tables.Links = nil
		}
		m.kept = true
		m.devs[k.Device] = &devTables{system: k.System, device: k.Device, name: k.Name, host: k.Host, agentHost: k.AgentHost, got: k.Got, t: k.Tables}
	}
}

// save writes the tables to the file, when there are new ones.
func (m *Manager) save() {
	m.mu.Lock()
	if m.file == "" || !m.unsaved {
		m.mu.Unlock()
		return
	}
	m.unsaved = false
	file := m.file
	list := make([]keptTables, 0, len(m.devs))
	for _, d := range m.devs {
		list = append(list, keptTables{System: d.system, Device: d.device, Name: d.name, Host: d.host, AgentHost: d.agentHost, Got: d.got, Tables: d.t})
	}
	m.mu.Unlock()
	raw, err := json.Marshal(list)
	if err == nil {
		if err = os.WriteFile(file+".new", raw, 0o600); err == nil {
			err = os.Rename(file+".new", file)
		}
	}
	if err != nil {
		slog.Warn("Nodes tables not saved", "err", err)
	}
}

// Fresh reports whether the hub started without any tables, so recently that some can still be
// on their way: the agents read them every 10 minutes.
func (m *Manager) Fresh() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return !m.kept && time.Since(m.started) < 11*time.Minute
}
