package agentclient

import (
	"bytes"
	"context"
	"log"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/logship"
)

// maxLogCommandOutput bounds what one log command may return.
const maxLogCommandOutput = 8 << 20

type boundedBuffer struct {
	bytes.Buffer
	limit int
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	if room := b.limit - b.Len(); room > 0 {
		if len(p) > room {
			b.Buffer.Write(p[:room])
		} else {
			b.Buffer.Write(p)
		}
	}
	return len(p), nil
}

// runLogCommand runs a read-only log command with a bounded output and time.
func runLogCommand(ctx context.Context, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, name, args...)
	output := &boundedBuffer{limit: maxLogCommandOutput}
	command.Stdout, command.Stderr = output, output
	hideLogCommandWindow(command)
	err := command.Run()
	return output.String(), err
}

// dockerEvents reads Docker events through the same path as the panel's
// Docker requests (the restricted broker on Linux).
func dockerEvents(ctx context.Context, since, until int64) (string, error) {
	response := runDockerRequest(ctx, protocol.DockerRequest{Action: "events", EventsSince: since, EventsUntil: until})
	if !response.Success {
		return "", errString(response.Error)
	}
	return response.Output, nil
}

type errString string

func (e errString) Error() string { return string(e) }

// StartLogShipping ships this host's security events to the panel (log
// audit LA1) until ctx ends. Its state and buffer live in a "logship"
// directory next to the Agent configuration.
func StartLogShipping(ctx context.Context, config Config, configPath, version string) {
	shipper := &logship.Shipper{
		Dir:        filepath.Join(filepath.Dir(configPath), "logship"),
		Collectors: logCollectors(),
		Send: func(ctx context.Context, sources []protocol.LogSourceState, events []protocol.LogEvent) (map[string]int64, error) {
			client, err := NewHTTPClient(config)
			if err != nil {
				return nil, err
			}
			sendCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			return Logs(sendCtx, client, config, sources, events)
		},
	}
	var lastReport time.Time
	go shipper.Run(ctx, version, func(err error) {
		// One line every ten minutes is enough while the panel is away.
		if time.Since(lastReport) > 10*time.Minute {
			lastReport = time.Now()
			log.Printf("log shipping: %v", err)
		}
	})
}
