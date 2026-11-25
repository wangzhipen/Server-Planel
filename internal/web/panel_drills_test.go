package web

import (
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/backupcenter"
	"github.com/dapenginfo/server-panel-v4/internal/notification"
)

func TestPanelDrillAlertsReachTheHubAsPanelAlerts(t *testing.T) {
	fired := panelDrillSignal(backupcenter.PanelDrillAlert{Key: backupcenter.PanelDrillAlertFailed + "offsite-1", Title: "drill failed", Text: "the copy does not decrypt"})
	if fired.Source != "panel" || fired.Resolved || fired.Kind != notification.EventTaskFailed || fired.Title != "drill failed" || !strings.HasPrefix(fired.Text, "the copy does not decrypt") || !fired.NoAI {
		t.Fatalf("fired %+v", fired)
	}
	resolved := panelDrillSignal(backupcenter.PanelDrillAlert{Key: backupcenter.PanelDrillAlertStale, Resolved: true})
	if !resolved.Resolved || resolved.Key != backupcenter.PanelDrillAlertStale || resolved.Title != "" {
		t.Fatalf("resolved %+v", resolved)
	}
}
