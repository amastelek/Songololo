//go:build windows

package selfupdate

import (
	"errors"
	"os"
	"path/filepath"
)

const exeSuffix = ".exe"

// AsService is set by the service: its recovery action starts the new version
// (songololo-agent service install).
var AsService bool

// supervised says why nothing would start the new version, if nothing would.
func supervised() error {
	if !AsService {
		return errors.New("the agent isn't run as the songololo-agent service, which starts the new version; update it the way it was installed")
	}
	return nil
}

// replace puts the new file in the place of the running program, which Windows lets one
// rename but not overwrite.
func replace(newFile, exe string) error {
	old := exe + ".old"
	_ = os.Remove(old)
	if err := os.Rename(exe, old); err != nil {
		return err
	}
	if err := os.Rename(newFile, exe); err != nil {
		_ = os.Rename(old, exe)
		return err
	}
	return nil
}

// Cleanup removes the program that the last update replaced.
func Cleanup() {
	exe, err := executable()
	if err != nil {
		return
	}
	_ = os.Remove(exe + ".old")
	left, _ := filepath.Glob(filepath.Join(filepath.Dir(exe), ".songololo-agent-update-*"))
	for _, f := range left {
		_ = os.Remove(f)
	}
}
