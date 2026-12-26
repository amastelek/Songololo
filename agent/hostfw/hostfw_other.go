//go:build !linux && !windows

package hostfw

import (
	"context"

	"github.com/henrygd/beszel/internal/entities/sysinfo"
)

func Ensure(context.Context, int) {}

func Status(context.Context, int) *sysinfo.Firewall { return nil }
