package agentclient

import (
	"bytes"
	"context"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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

// execRepeats outlives the collectors, which are rebuilt every cycle.
var execRepeats = &logship.ExecRepeats{}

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
// directory under the Agent's state directory (see logShipDir).
func StartLogShipping(ctx context.Context, config Config, configPath, version string) {
	shipper := &logship.Shipper{
		Dir:        logShipDir(configPath),
		Collectors: logCollectors(),
		// Rebuilt every cycle: a host that becomes a k3s server (or gets
		// Docker) later starts shipping that source without a restart.
		Configure: logCollectors,
		Send: func(ctx context.Context, sources []protocol.LogSourceState, events []protocol.LogEvent) (map[string]int64, error) {
			client, err := NewHTTPClient(config)
			if err != nil {
				return nil, err
			}
			defer client.CloseIdleConnections()
			sendCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			return Logs(sendCtx, client, config, sources, events)
		},
	}
	// The command ledger (LA2) sits beside the log shipping state; the
	// agent_start event tells the panel to expect one from now on.
	if err := openCommandBook(filepath.Join(filepath.Dir(shipper.Dir), "ledger"), config.Credential, shipper); err != nil {
		log.Printf("command ledger: %v", err)
	} else {
		shipper.StartFields = map[string]string{"ledger": "1"}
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

// logShipDir is where log shipping keeps its cursors and offline buffer: the
// state directory the Linux installer gives the Agent (its configuration
// directory is root-owned and read-only to the Agent account), otherwise a
// folder next to the configuration, as on Windows.
func logShipDir(configPath string) string {
	if dir := strings.TrimSpace(os.Getenv("SERVER_PANEL_AGENT_STATE_DIR")); dir != "" && filepath.IsAbs(dir) {
		return filepath.Join(dir, "logship")
	}
	return filepath.Join(filepath.Dir(configPath), "logship")
}
