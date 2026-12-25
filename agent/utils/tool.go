package utils

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// FindTool returns the path of a program the agent runs, or "" (fork addition). Those
// that come from the hub are next to the agent; others are looked for in the PATH and then at
// the given places.
func FindTool(name string, places ...string) string {
	if exe, err := os.Executable(); err == nil {
		ext := ""
		if runtime.GOOS == "windows" {
			ext = ".exe"
		}
		if p := filepath.Join(filepath.Dir(exe), name+ext); isFile(p) {
			return p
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
