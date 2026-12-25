//go:build !windows

package main

import "errors"

func handleService([]string) error {
	return errors.New("the service command is for Windows; on Linux the install script sets up a systemd service")
}
