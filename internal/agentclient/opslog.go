package agentclient

import (
	"context"
	"errors"
	"log"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/logship"
)

// opsSources is the panel's latest list of operational log sources for this
// host; every reply from /agent/v8/oplogs replaces it.
var opsSources atomic.Pointer[[]protocol.OpsLogSource]

// StartOpsLogShipping ships the operational logs the panel asks for (log
// audit LA3): systemd units, log files, containers and access logs. It has
// its own state and a smaller buffer beside the audit shipper's, so audit
// events never wait behind application logs.
func StartOpsLogShipping(ctx context.Context, config Config, configPath string) {
	run := logship.RunFunc(nil)
	if runtime.GOOS == "linux" {
		run = runLogCommand
	}
	shipper := &logship.Shipper{
		Dir:        filepath.Join(filepath.Dir(logShipDir(configPath)), "oplogs"),
		MaxBuffer:  logship.OpsMaxBuffer,
		CycleLimit: logship.OpsCycleLimit,
		Quiet:      true,
		Configure: func() []logship.Collector {
			sources := opsSources.Load()
			if sources == nil {
				return nil
			}
			return logship.OpsCollectors(*sources, runtime.GOOS, run, containerLog)
		},
		Send: func(ctx context.Context, sources []protocol.LogSourceState, events []protocol.LogEvent) (map[string]int64, error) {
			client, err := NewHTTPClient(config)
			if err != nil {
				return nil, err
			}
			defer client.CloseIdleConnections()
			sendCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			accepted, collect, err := OpsLogs(sendCtx, client, config, sources, events)
			if err == nil {
				opsSources.Store(&collect)
			}
			return accepted, err
		},
	}
	var lastReport time.Time
	go shipper.Run(ctx, "", func(err error) {
		if time.Since(lastReport) > 10*time.Minute {
			lastReport = time.Now()
			log.Printf("operational log shipping: %v", err)
		}
	})
}

// containerLog reads a container's timestamped log lines in a time window
// through the same path as the panel's Docker requests.
func containerLog(ctx context.Context, container string, since, until int64) (string, error) {
	response := runDockerRequest(ctx, protocol.DockerRequest{Action: "logs", ContainerID: container, Tail: 5000, EventsSince: since, EventsUntil: until})
	if !response.Success {
		if response.Error == "" {
			return "", errors.New("docker logs failed")
		}
		return "", errString(response.Error)
	}
	return strings.Join(response.Logs, "\n"), nil
}
