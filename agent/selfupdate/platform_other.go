//go:build !windows

package selfupdate

import (
	"errors"
	"os"
	"runtime"
)

const exeSuffix = ""

// supervised says why nothing would start the new version, if nothing would.
func supervised() error {
	if runtime.GOOS != "linux" {
		return errors.New("the agent updates itself only on Linux and Windows")
	}
	if os.Getenv("INVOCATION_ID") == "" {
		return errors.New("the agent isn't run by systemd, which starts the new version; update it the way it was installed")
	}
	return nil
}

func replace(newFile, exe string) error { return os.Rename(newFile, exe) }

// Cleanup removes what an update left behind.
func Cleanup() {}
