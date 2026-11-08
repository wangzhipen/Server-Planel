package web

import (
	"context"
	"log"
	"time"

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
