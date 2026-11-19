package api

import (
	"errors"

	"github.com/dapenginfo/server-panel-v4/internal/agentsession"
	"github.com/dapenginfo/server-panel-v4/internal/agenttunnel"
)

// agentOfflineMessage is what pages show while a host's Agent is away: it
// reconnects on its own, so the page says so instead of "unavailable".
const agentOfflineMessage = "host agent is offline; the page works again once it reconnects"

func agentOffline(err error) bool {
	return errors.Is(err, agentsession.ErrOffline) || errors.Is(err, agenttunnel.ErrOffline) || errors.Is(err, agenttunnel.ErrSession)
}

func nonEmptyParam(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
