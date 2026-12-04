package web

import (
	"context"
	"log"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/dockerops"
	"github.com/dapenginfo/server-panel-v4/internal/fileops"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// runTrashPurge empties expired recycle bin entries every hour and drops
// the records of hosts that were removed.
func runTrashPurge(files *fileops.Service, resolver *hosts.AccessResolver) {
	system := hosts.User{ID: "system", Role: "admin"}
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		if resolver != nil {
			if items, err := resolver.ManagedHosts(system); err == nil && len(items) > 0 {
				keep := map[string]bool{}
				for _, host := range items {
					keep[host.ID] = true
				}
				files.Forget(ctx, keep)
			}
		}
		if n := files.PurgeExpired(ctx, system, time.Now()); n > 0 {
			log.Printf("recycle bin: purged %d expired entries", n)
		}
		cancel()
		<-ticker.C
	}
}

// newDockerOps runs the docker CLI on Linux hosts; each change is audited.
func newDockerOps(services Services) *dockerops.Service {
	return &dockerops.Service{Exec: services.HostExec.RunRoot, Hosts: services.Hosts, ScanStore: dockerScanStore(services), Record: func(user hosts.User, hostID, action, target string, err error) {
		outcome, message := "success", ""
		if err != nil {
			outcome, message = "failed", err.Error()
		}
		audit.RecordBestEffort(context.Background(), services.Audit, audit.Event{UserID: user.ID, Role: user.Role, Action: action, HostID: hostID, Target: target, Outcome: outcome, Message: message})
	}}
}

// dockerScanStore keeps image scan results in the panel settings.
func dockerScanStore(services Services) dockerops.ScanStore {
	if services.Settings == nil || services.Settings.Store == nil {
		return nil
	}
	return services.Settings.Store
}
