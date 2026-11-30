package web

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/alerthub"
	"github.com/dapenginfo/server-panel-v4/internal/backupcenter"
	"github.com/dapenginfo/server-panel-v4/internal/notification"
	"github.com/dapenginfo/server-panel-v4/internal/panelbackup"
)

// newPanelDrills sets up the weekly restore drill of the panel's own
// off-site bundles: the newest copy on each target that takes them is
// fetched back, checked and trial-restored next to the live database, and
// the alert hub hears when a drill fails, when none has passed for a while
// and when no target takes the bundles at all.
func newPanelDrills(services Services, offsite *backupcenter.Offsite) *backupcenter.PanelDrills {
	dataDir := strings.TrimSpace(os.Getenv("PANEL_DATA_DIR"))
	if dataDir == "" {
		dataDir = "data"
	}
	drills := &backupcenter.PanelDrills{
		Offsite: offsite,
		Store:   backupcenter.NewSQLPanelDrillStore(services.Database),
		DSN:     strings.TrimSpace(os.Getenv("PANEL_DATABASE_URL")),
		Tools:   panelbackup.RestoreTools(),
		WorkDir: filepath.Join(dataDir, "panel-drills"),
	}
	if services.Settings != nil && services.Settings.Store != nil {
		drills.Settings = services.Settings.Store
		drills.Computers = (&panelbackup.Copies{KV: services.Settings.Store}).Covered
	}
	if hub := services.AlertHub; hub != nil {
		drills.Alert = func(ctx context.Context, alert backupcenter.PanelDrillAlert) {
			hub.Fire(ctx, panelDrillSignal(alert))
		}
	}
	return drills
}

func panelDrillSignal(alert backupcenter.PanelDrillAlert) alerthub.Signal {
	signal := alerthub.Signal{Source: "panel", Key: alert.Key, Level: "warning", NoAI: true, Resolved: alert.Resolved}
	if !alert.Resolved {
		signal.Kind, signal.Title, signal.Text = notification.EventTaskFailed, alert.Title, stamped(alert.Text)
	}
	return signal
}
