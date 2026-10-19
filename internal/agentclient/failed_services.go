package agentclient

import "strings"

// parseFailedServices reads `systemctl list-units --type=service --all
// --plain --no-legend` and returns services that have failed or sit in a
// restart loop (Restart=always units that keep crashing show "auto-restart").
// The panel's own one-shot job units are left out: the panel tracks those
// jobs itself.
func parseFailedServices(output string) []string {
	failed := []string{}
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(strings.TrimPrefix(strings.TrimSpace(line), "●"))
		if len(fields) < 4 || !strings.HasSuffix(fields[0], ".service") {
			continue
		}
		unit, active, sub := fields[0], fields[2], fields[3]
		if strings.HasPrefix(unit, "server-panel-agent-upgrade-") || strings.HasPrefix(unit, "sp-market-") {
			continue
		}
		if active == "failed" || sub == "auto-restart" {
			failed = append(failed, strings.TrimSuffix(unit, ".service"))
			if len(failed) == 32 {
				break
			}
		}
	}
	return failed
}
