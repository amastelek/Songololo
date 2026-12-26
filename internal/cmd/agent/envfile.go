package main

import (
	"os"
	"strings"
)

// Songololo fork: the Windows service has its settings in a file like the systemd unit's
// EnvironmentFile: NAME="value" lines, with # for comments.

type setting struct{ name, value string }

func parseSettings(text string) []setting {
	var out []setting
	for line := range strings.Lines(strings.TrimPrefix(text, "\ufeff")) {
		line = strings.TrimSpace(line)
		name, value, ok := strings.Cut(line, "=")
		name, value = strings.TrimSpace(name), strings.TrimSpace(value)
		if !ok || name == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if len(value) >= 2 && value[0] == '"' && value[len(value)-1] == '"' {
			value = value[1 : len(value)-1]
		}
		out = append(out, setting{name, value})
	}
	return out
}

// writeSettings has the new settings, and those of the old text that aren't among them.
func writeSettings(old string, set []setting) string {
	var b strings.Builder
	b.WriteString("# Songololo agent settings. Restart the songololo-agent service after a change.\r\n")
	known := map[string]bool{}
	line := func(s setting) { b.WriteString(s.name + `="` + s.value + "\"\r\n") }
	for _, s := range set {
		known[s.name] = true
		if s.value != "" {
			line(s)
		}
	}
	for _, s := range parseSettings(old) {
		if !known[s.name] {
			known[s.name] = true
			line(s)
		}
	}
	return b.String()
}

func loadSettings(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	for _, s := range parseSettings(string(data)) {
		if err := os.Setenv(s.name, s.value); err != nil {
			return err
		}
	}
	return nil
}

// settingOf returns a setting from the text of the file, "" when it isn't there.
func settingOf(text, name string) string {
	for _, s := range parseSettings(text) {
		if s.name == name {
			return s.value
		}
	}
	return ""
}
