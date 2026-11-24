//go:build !linux

package agentclient

import "context"

// StartBlackbox does nothing outside Linux: the black box is Linux only.
func StartBlackbox(context.Context, Config, string) {}
