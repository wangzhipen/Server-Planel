package web

import (
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/probe"
)

func TestAlertsOfDeletedAndPausedProbesClose(t *testing.T) {
	firing := probeAlertFiring([]probe.Check{{ID: "pc-1", Enabled: true}, {ID: "pc-2"}})
	for key, want := range map[string]bool{"pc-1:down": true, "pc-2:down": false, "pc-3:cert": false, "general": true} {
		if firing(key) != want {
			t.Errorf("%s: %v", key, !want)
		}
	}
}
