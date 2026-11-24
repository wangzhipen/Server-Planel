//go:build !linux && !windows

package agentclient

import "context"

// StartBlackbox does nothing on unsupported operating systems.
func StartBlackbox(context.Context, Config, string) {}
