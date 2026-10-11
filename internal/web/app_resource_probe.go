package web

import (
	"context"
	"errors"
	"path"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/deployment"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
)

// Capacity comes from the existing authorized collector, not a new shell or
// cached identity. The filesystem must contain the real managed project root.
func applicationResourceProbe(collector monitoringCollector, workspace *deployment.RoutedFileWorkspace) func(context.Context, hosts.User, hosts.Host) (int64, int64, error) {
	return func(ctx context.Context, actor hosts.User, host hosts.Host) (int64, int64, error) {
		if collector == nil {
			return 0, 0, errors.New("authorized resource collector unavailable")
		}
		root := "/var/lib/server-panel-docker-broker"
		if strings.EqualFold(host.ConnectionMode, "direct") {
			if workspace == nil {
				return 0, 0, errors.New("managed storage resolver unavailable")
			}
			roots, err := workspace.ManagedRoots(ctx, actor, host.ID)
			if err != nil {
				return 0, 0, err
			}
			root = roots.Applications
		}
		sample, err := collector.Collect(ctx, actor, host.ID)
		if err != nil {
			return 0, 0, err
		}
		return applicationSampleCapacity(sample, root, time.Now())
	}
}

func applicationSampleCapacity(sample monitoring.Sample, root string, now time.Time) (int64, int64, error) {
	if sample.CapturedAt.IsZero() || now.Sub(sample.CapturedAt) > 30*time.Second || sample.CapturedAt.After(now.Add(5*time.Second)) || sample.Memory.AvailableBytes < 0 || strings.EqualFold(sample.ConnectionStatus, "offline") {
		return 0, 0, errors.New("resource sample is missing, stale or disconnected")
	}
	root = path.Clean(root)
	if !strings.HasPrefix(root, "/") {
		return 0, 0, errors.New("managed storage root is invalid")
	}
	bestMount := ""
	free := int64(0)
	for _, disk := range sample.Disk {
		mount := path.Clean(disk.Mount)
		if !strings.HasPrefix(mount, "/") || disk.FreeBytes < 0 {
			continue
		}
		if (mount == "/" || root == mount || strings.HasPrefix(root, mount+"/")) && len(mount) > len(bestMount) {
			bestMount = mount
			free = disk.FreeBytes
		}
	}
	if bestMount == "" {
		return 0, 0, errors.New("managed filesystem capacity unavailable")
	}
	return free, sample.Memory.AvailableBytes, nil
}
