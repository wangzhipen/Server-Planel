package software

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/market"
)

// MarketExecutor runs software-market jobs (tasks whose software is
// "market:<id>"). Stage reports a workflow stage; the returned summary
// becomes the task message.
type MarketExecutor interface {
	ExecuteMarket(ctx context.Context, user hosts.User, host hosts.Host, task Task, log func(stream, message string) error, stage func(stage string) error) (string, error)
}

// IsMarketTask reports tasks that belong to the software market.
func IsMarketTask(softwareID string) bool {
	return strings.HasPrefix(softwareID, market.SoftwarePrefix)
}

var stageProgress = map[string]int{
	string(StagePreflight): 8, string(StageResolvingDependencies): 18, string(StageDownloading): 30,
	string(StageVerifyingArtifact): 45, string(StageInstalling): 55, string(StageConfiguring): 75,
	string(StageStarting): 82, string(StageHealthCheck): 88, string(StageVerifyingRuntime): 95,
}

func (s *Service) newMarketTask(user hosts.User, hostID, operation, softwareID, version string) (Task, error) {
	// "purge" is an uninstall that also deletes the app's data directory.
	if operation != "install" && operation != "uninstall" && operation != "purge" {
		return Task{}, ErrInvalidTask
	}
	appID := strings.TrimPrefix(softwareID, market.SoftwarePrefix)
	if _, _, err := market.ValidateVersion(appID, version); err != nil {
		if errors.Is(err, market.ErrUnknownApp) {
			return Task{}, ErrUnsupportedSoftware
		}
		return Task{}, ErrInvalidVersion
	}
	host, err := s.Hosts.AuthorizeHost(user, hostID)
	if err != nil {
		return Task{}, hosts.ErrDenied
	}
	if user.Role != "admin" {
		return Task{}, hosts.ErrDenied
	}
	if !host.Enabled || strings.Contains(strings.ToLower(host.OS), "windows") {
		return Task{}, fmt.Errorf("%w: the software market needs a Linux host", ErrUnavailable)
	}
	// A purge is stored as an uninstall whose target is the data root, which
	// keeps the task table's operation constraint unchanged.
	target := market.AppsRoot
	if operation == "purge" {
		operation, target = "uninstall", market.DataRoot
	}
	return Task{UserID: user.ID, HostID: host.ID, HostName: host.Name, HostAddress: host.Address, Operation: operation, Software: market.SoftwarePrefix + appID, Version: strings.TrimSpace(version), TargetDir: target, Status: Pending, Phase: "queued"}, nil
}

// executeMarket runs a market task and returns the completion summary.
func (s *Service) executeMarket(ctx context.Context, user hosts.User, host hosts.Host, task Task, appendLog func(stream, message string) error) (string, error) {
	if s.Market == nil {
		return "", fmt.Errorf("%w: software market executor is not configured", ErrUnavailable)
	}
	return s.Market.ExecuteMarket(ctx, user, host, task, appendLog, func(stage string) error {
		progress, ok := stageProgress[stage]
		if !ok {
			return nil
		}
		updated, err := s.Store.UpdateProgress(context.Background(), task.ID, stage, progress, s.now())
		if err != nil {
			return err
		}
		return s.syncLifecycle(context.Background(), updated)
	})
}
