package dockerbroker

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	dockerpolicy "github.com/dapenginfo/server-panel-v4/internal/docker"
)

// daemonConfigPath is a variable so tests can point it at a temporary file.
var daemonConfigPath = dockerpolicy.DaemonConfigPath

func (h *handler) pullImage(ctx context.Context, ref string) protocol.DockerResponse {
	ref, err := dockerpolicy.ValidPullReference(ref)
	if err != nil {
		return protocol.DockerResponse{Error: "image reference is invalid"}
	}
	output, err := h.runner.Run(ctx, "pull", ref)
	if err != nil {
		version, _ := h.runner.Run(context.Background(), "version", "--format", "{{.Server.Version}}")
		failure := dockerpolicy.PullFailure(output, version)
		fmt.Fprintf(os.Stderr, "Docker broker image pull %s failed: %s\n", ref, failure)
		return protocol.DockerResponse{Error: failure}
	}
	return protocol.DockerResponse{Success: true, Output: boundBrokerOutput(output)}
}

func (h *handler) registryMirrors(ctx context.Context) protocol.DockerResponse {
	content, err := os.ReadFile(daemonConfigPath)
	if err != nil && !os.IsNotExist(err) {
		return protocol.DockerResponse{Error: "Docker daemon configuration is unreadable"}
	}
	active, _ := h.runner.Run(ctx, "info", "--format", "{{json .RegistryConfig.Mirrors}}")
	response := protocol.DockerResponse{Success: true, Mirrors: dockerpolicy.ConfiguredMirrors(content), ActiveMirrors: dockerpolicy.ParseActiveMirrors(active)}
	if flagsConfigureMirrors() {
		response.Output = "registry mirrors are also passed as daemon flags (/etc/sysconfig/docker); daemon.json mirrors conflict with them"
	}
	response.RestartRequired = !dockerpolicy.SameMirrors(response.Mirrors, response.ActiveMirrors)
	return response
}

func flagsConfigureMirrors() bool {
	for _, path := range []string{"/etc/sysconfig/docker", "/etc/default/docker"} {
		if content, err := os.ReadFile(path); err == nil && strings.Contains(string(content), "--registry-mirror") {
			return true
		}
	}
	return false
}

// setRegistryMirrors rewrites only the registry-mirrors key of daemon.json
// (keeping a timestamped backup), reloads the daemon and, when asked or when
// the reload did not apply the change, restarts it.
func (h *handler) setRegistryMirrors(ctx context.Context, mirrors []string, restart bool) protocol.DockerResponse {
	mirrors, err := dockerpolicy.NormalizeMirrors(mirrors)
	if err != nil {
		return protocol.DockerResponse{Error: err.Error()}
	}
	if flagsConfigureMirrors() {
		return protocol.DockerResponse{Error: "registry mirrors are configured as daemon flags in /etc/sysconfig/docker; remove --registry-mirror there first, otherwise the daemon refuses to start"}
	}
	current, err := os.ReadFile(daemonConfigPath)
	if err != nil && !os.IsNotExist(err) {
		return protocol.DockerResponse{Error: "Docker daemon configuration is unreadable"}
	}
	content, err := dockerpolicy.MergeRegistryMirrors(current, mirrors)
	if err != nil {
		return protocol.DockerResponse{Error: err.Error()}
	}
	if err = os.MkdirAll(filepath.Dir(daemonConfigPath), 0o755); err != nil {
		return protocol.DockerResponse{Error: "cannot create the Docker configuration directory"}
	}
	if len(current) > 0 {
		backup := daemonConfigPath + ".panel-" + time.Now().UTC().Format("20060102150405") + ".bak"
		if err = os.WriteFile(backup, current, 0o644); err != nil {
			return protocol.DockerResponse{Error: "cannot back up the Docker daemon configuration"}
		}
	}
	tmpFile, err := os.CreateTemp(filepath.Dir(daemonConfigPath), ".daemon-panel-*")
	if err != nil {
		return protocol.DockerResponse{Error: "cannot write the Docker daemon configuration"}
	}
	temporary := tmpFile.Name()
	if _, err = tmpFile.Write(content); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(temporary)
		return protocol.DockerResponse{Error: "cannot write the Docker daemon configuration"}
	}
	if err = tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(temporary)
		return protocol.DockerResponse{Error: "cannot write the Docker daemon configuration"}
	}
	if err = tmpFile.Close(); err != nil {
		_ = os.Remove(temporary)
		return protocol.DockerResponse{Error: "cannot write the Docker daemon configuration"}
	}
	_ = os.Chmod(temporary, 0o644)
	if err = os.Rename(temporary, daemonConfigPath); err != nil {
		_ = os.Remove(temporary)
		return protocol.DockerResponse{Error: "cannot replace the Docker daemon configuration"}
	}
	if restart {
		// The broker unit Requires docker.service, so restarting Docker also
		// restarts this process: queue the restart and report back at once.
		if output, restartErr := exec.CommandContext(ctx, "systemctl", "--no-block", "restart", "docker").CombinedOutput(); restartErr != nil {
			return protocol.DockerResponse{Error: "Docker restart failed: " + strings.TrimSpace(string(output))}
		}
		return protocol.DockerResponse{Success: true, Mirrors: mirrors, RestartRequired: false, Output: "daemon.json updated; Docker restart queued. Containers without a restart policy stay stopped after the restart."}
	} else if reloadErr := exec.CommandContext(ctx, "systemctl", "reload", "docker").Run(); reloadErr != nil {
		_ = exec.CommandContext(ctx, "sh", "-c", "kill -HUP $(pidof dockerd dockerd-current)").Run()
	}
	var response protocol.DockerResponse
	for attempt := 0; attempt < 15; attempt++ {
		select {
		case <-ctx.Done():
			return protocol.DockerResponse{Error: "Docker did not come back after applying registry mirrors"}
		case <-time.After(2 * time.Second):
		}
		response = h.registryMirrors(ctx)
		if response.Success && !response.RestartRequired {
			break
		}
	}
	response.Output = strings.TrimSpace("daemon.json updated; " + map[bool]string{true: "daemon restarted", false: "daemon reloaded"}[restart] + ". " + response.Output)
	return response
}
