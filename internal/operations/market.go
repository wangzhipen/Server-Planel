package operations

import (
	"encoding/base64"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/market"
)

// The "market" area runs software-market jobs. Scripts are generated here
// from the validated app id, version and job id, so the Agent's root broker
// builds exactly the same script the panel would.

var marketReadActions = map[string]bool{"probe": true, "list": true, "status": true}
var marketMutations = map[string]bool{"install": true, "uninstall": true, "cancel": true}

// IsMarketRead reports read-only market actions that run without root.
func IsMarketRead(action string) bool {
	return marketReadActions[strings.ToLower(strings.TrimSpace(action))]
}

func validateMarketRequest(request protocol.OperationRequest) error {
	action := strings.ToLower(strings.TrimSpace(request.Action))
	if !marketReadActions[action] && !marketMutations[action] {
		return ErrInvalidRequest
	}
	if request.Offset < 0 || request.Port != 0 {
		return ErrInvalidRequest
	}
	switch action {
	case "install", "uninstall":
		if _, _, err := market.ValidateVersion(request.Name, request.Version); err != nil {
			return ErrInvalidRequest
		}
		if !market.ValidJob(request.Job) {
			return ErrInvalidRequest
		}
		if scope := strings.TrimSpace(request.Scope); scope != "" && scope != "purge" {
			return ErrInvalidRequest
		}
	case "status", "cancel":
		if !market.ValidJob(request.Job) {
			return ErrInvalidRequest
		}
	}
	return nil
}

// asRoot runs a script as root: directly for root, through sudo -n for other
// SSH accounts. The payload is base64 so no quoting reaches the shell.
func asRoot(script string) string {
	return `S=""; [ "$(id -u)" = 0 ] || S="sudo -n"; printf '%s' '` + base64.StdEncoding.EncodeToString([]byte(script)) + `' | base64 -d | $S sh`
}

func marketCommand(request protocol.OperationRequest) (string, error) {
	if err := validateMarketRequest(request); err != nil {
		return "", err
	}
	switch strings.ToLower(strings.TrimSpace(request.Action)) {
	case "probe":
		return market.ProbeScript(), nil
	case "list":
		return market.ListScript(), nil
	case "status":
		return market.StatusScript(request.Job, request.Offset)
	case "cancel":
		script, err := market.CancelScript(request.Job)
		if err != nil {
			return "", err
		}
		return asRoot(script), nil
	case "install", "uninstall":
		var script string
		var err error
		if strings.EqualFold(request.Action, "install") {
			script, err = market.InstallScript(request.Name, request.Version, request.Job)
		} else {
			script, err = market.UninstallScript(request.Name, request.Version, request.Job, strings.TrimSpace(request.Scope) == "purge")
		}
		if err != nil {
			return "", err
		}
		launch, err := market.LaunchCommand(script, request.Job)
		if err != nil {
			return "", err
		}
		return asRoot(launch), nil
	}
	return "", ErrInvalidRequest
}
