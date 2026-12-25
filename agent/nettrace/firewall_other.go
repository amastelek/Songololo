//go:build !windows

package nettrace

import "context"

func allowReplies(context.Context) {}

// AllowReplies is only needed on Windows.
func AllowReplies(context.Context) error { return nil }

// ForbidReplies takes back AllowReplies.
func ForbidReplies(context.Context) {}
