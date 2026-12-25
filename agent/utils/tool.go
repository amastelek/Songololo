package utils

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// FindTool returns the path of a program the agent runs, or "" (fork addition). On Windows
// the installer puts those that the hub has next to the agent; others are looked for in the
// PATH and then at the given places.
func FindTool(name string, places ...string) string {
	if runtime.GOOS == "windows" {
		if exe, err := os.Executable(); err == nil {
			places = append([]string{filepath.Join(filepath.Dir(exe), name+".exe")}, places...)
			if isFile(places[0]) {
				return places[0]
			}
		}
	}
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	for _, p := range places {
		if isFile(p) {
			return p
		}
	}
	return ""
}

func isFile(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}
