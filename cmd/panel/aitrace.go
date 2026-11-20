package main

import (
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
)

// aiTraceSlowMS is how long one stage may take before it is worth a log line.
const aiTraceSlowMS = 15000

// aiTraceWorthLogging keeps the panel log for what someone would look for:
// errors, retries, fallbacks and degraded steps, and stages that were slow.
// Every stage of every request used to be logged, about nine lines in ten of
// the whole log (O-01).
func aiTraceWorthLogging(event ai.TraceEvent) bool {
	if event.ElapsedMS >= aiTraceSlowMS {
		return true
	}
	stage := event.Stage
	for _, mark := range []string{"error", "fail", "retry", "fallback", "degraded", "unknown"} {
		if strings.Contains(stage, mark) {
			return true
		}
	}
	return false
}
