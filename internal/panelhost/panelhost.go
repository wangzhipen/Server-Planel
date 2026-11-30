// Package panelhost registers the machine the panel runs on as a managed
// host, so the panel always monitors its own server (CPU, memory, disks,
// services ...) and the overview includes it without manual setup.
//
// The panel runs unprivileged and cannot install a root Agent itself. On
// start it makes sure a "面板主机" host exists and, while that host has no
// Agent, leaves a one-time registration request in
// <data>/local-agent/enroll.env. A root systemd path unit
// (server-panel-local-agent.path) notices the file, validates every field
// and runs the panel's own Linux Agent installer against the loopback
// address, then removes the file.
package panelhost

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// HostManager creates and reads hosts.
type HostManager interface {
	Create(ctx context.Context, host hosts.Host) (hosts.Host, error)
	Get(id string) (hosts.Host, error)
}

// Agents reads Agent registrations and issues host-bound tokens.
type Agents interface {
	ByHost(ctx context.Context, hostID string) (agent.Record, error)
	Issue(ctx context.Context, host hosts.Host, ttl time.Duration) (agent.Record, string, string, error)
}

const tokenTTL = 24 * time.Hour

// Ensure makes sure the panel host exists and asks for its Agent when it has
// none yet. panelURL is the loopback address of this panel.
func Ensure(ctx context.Context, manager HostManager, agents Agents, dataDir, panelURL string) error {
	if manager == nil || agents == nil || !strings.HasPrefix(panelURL, "http://127.0.0.1:") {
		return errors.New("panel host registration is not configured")
	}
	dir := filepath.Join(dataDir, "local-agent")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	idFile := filepath.Join(dir, "host-id")
	var host hosts.Host
	if raw, err := os.ReadFile(idFile); err == nil {
		if existing, err := manager.Get(strings.TrimSpace(string(raw))); err == nil {
			host = existing
		}
	}
	if host.ID == "" {
		name, _ := os.Hostname()
		created, err := manager.Create(ctx, hosts.Host{Name: "面板主机 (" + firstNonEmpty(name, "panel") + ")", Address: "127.0.0.1", ConnectionMode: "agent", OS: "linux"})
		if err != nil {
			return fmt.Errorf("create the panel host: %w", err)
		}
		host = created
		if err := os.WriteFile(idFile, []byte(host.ID+"\n"), 0o600); err != nil {
			return err
		}
		log.Printf("panel host registered as %s", host.ID)
	}
	// Left by panel-restore.sh on a new server: the Agent in the restored
	// database is the old server's.
	reissue := filepath.Join(dir, "reissue")
	_, err := os.Stat(reissue)
	moved := err == nil
	if _, err := agents.ByHost(ctx, host.ID); err == nil && !moved {
		return nil // already has an Agent
	}
	request := filepath.Join(dir, "enroll.env")
	if info, err := os.Stat(request); err == nil && time.Since(info.ModTime()) < tokenTTL-time.Hour && !moved {
		return nil // a request is still pending
	}
	_, agentID, token, err := agents.Issue(ctx, host, tokenTTL)
	if err != nil {
		return fmt.Errorf("issue the panel host token: %w", err)
	}
	// Plain KEY=value lines; the root side parses them strictly.
	body := "PANEL_URL=" + panelURL + "\nHOST_ID=" + host.ID + "\nAGENT_ID=" + agentID + "\nTOKEN=" + token + "\n"
	temp := request + ".tmp"
	if err := os.WriteFile(temp, []byte(body), 0o600); err != nil {
		return err
	}
	log.Printf("panel host %s is waiting for its local Agent", host.ID)
	if err := os.Rename(temp, request); err != nil {
		return err
	}
	if moved {
		return os.Remove(reissue)
	}
	return nil
}

// Start runs Ensure now and every 10 minutes, so a removed Agent or a
// pending request that expired is retried.
func Start(ctx context.Context, manager HostManager, agents Agents, dataDir, panelURL string) {
	go func() {
		for {
			if err := Ensure(ctx, manager, agents, dataDir, panelURL); err != nil {
				log.Printf("panel host: %v", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(10 * time.Minute):
			}
		}
	}()
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
