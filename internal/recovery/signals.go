package recovery

import "github.com/dapenginfo/server-panel-v4/internal/healthwatch"

type healthSignal = healthwatch.Signal

// serviceSignals watches the service a restored point belongs to: Nginx
// for site and Nginx configs, the unit itself, Docker for containers.
func serviceSignals(point Point) []healthSignal {
	out := []healthSignal{}
	seen := map[string]bool{}
	add := func(unit string) {
		if unit != "" && !seen[unit] {
			seen[unit] = true
			out = append(out, healthwatch.ServiceActive(unit))
		}
	}
	if point.Meta["after"] == "nginx" {
		add("nginx")
	}
	add(point.Meta["service"])
	return out
}
