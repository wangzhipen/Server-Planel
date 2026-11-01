package software

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/dapenginfo/server-panel-v4/internal/hostlimit"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent"
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/agentsession"
	"github.com/dapenginfo/server-panel-v4/internal/agenttunnel"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
	"golang.org/x/crypto/ssh"
)

// DirectExecutor runs only catalog-derived package-manager commands. It does
// not accept command, script, shell, or installer fields from the request.
type DirectExecutor struct {
	Direct        *remote.DirectResolver
	SSH           remote.Connector
	HostKey       ssh.HostKeyCallback
	Artifacts     ArtifactResolver
	ArtifactCache *ArtifactManager
}

const directPlatformProbeCommand = `LC_ALL=C; id=$(awk -F= '$1 == "ID" {gsub(/^"|"$/, "", $2); print $2; exit}' /etc/os-release 2>/dev/null || true); version=$(awk -F= '$1 == "VERSION_ID" {gsub(/^"|"$/, "", $2); print $2; exit}' /etc/os-release 2>/dev/null || true); arch=$(uname -m 2>/dev/null || true); kernel=$(uname -r 2>/dev/null || true); manager=unknown; if command -v apt-get >/dev/null 2>&1; then manager=apt; elif command -v dnf >/dev/null 2>&1; then manager=dnf; elif command -v yum >/dev/null 2>&1; then manager=yum; elif command -v apk >/dev/null 2>&1; then manager=apk; fi; init=unknown; if command -v systemctl >/dev/null 2>&1; then init=systemd; fi; printf 'SP_PLATFORM\t%s\t%s\t%s\t%s\t%s\t%s\n' "$id" "$version" "$arch" "$kernel" "$manager" "$init"`

func (e *DirectExecutor) ResolvePlatform(ctx context.Context, user hosts.User, host hosts.Host) (Platform, error) {
	if e == nil || e.Direct == nil || e.SSH == nil || e.HostKey == nil || host.ConnectionMode != "direct" {
		return Platform{}, ErrUnavailable
	}
	connection, err := e.Direct.Resolve(ctx, user, host.ID)
	if err != nil {
		return Platform{}, err
	}
	client, err := e.SSH.Connect(ctx, connection, e.HostKey)
	if err != nil {
		return Platform{}, err
	}
	defer client.Close()
	probeCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	output, err := client.Run(probeCtx, directPlatformProbeCommand)
	if err != nil {
		return Platform{}, err
	}
	return parseDirectPlatformProbe(output, host)
}

func (e *DirectExecutor) Validate(host hosts.Host, softwareID, version, targetDir string) error {
	if strings.Contains(strings.ToLower(host.OS), "windows") || host.ConnectionMode != "direct" {
		return ErrUnavailable
	}
	if softwareID == brokerSoftwareID && version != "system" {
		return ErrInvalidVersion
	}
	if version != "system" {
		if err := validateCatalogVersion(host.OS, softwareID, version, e.Artifacts); err != nil {
			return err
		}
	}
	if targetDir != DefaultTargetDir {
		return ErrUnsupportedTarget
	}
	return nil
}

func (e *DirectExecutor) Preflight(ctx context.Context, user hosts.User, host hosts.Host, softwareID, version, targetDir string) error {
	if err := e.Validate(host, softwareID, version, targetDir); err != nil {
		return err
	}
	if e == nil || e.Direct == nil || e.SSH == nil || e.HostKey == nil {
		return ErrUnavailable
	}
	connection, err := e.Direct.Resolve(ctx, user, host.ID)
	if err != nil {
		return err
	}
	client, err := e.SSH.Connect(ctx, connection, e.HostKey)
	if err != nil {
		return err
	}
	defer client.Close()
	if softwareID == brokerSoftwareID {
		if connection.Username == "root" || !brokerAccountPattern.MatchString(connection.Username) {
			return fmt.Errorf("%w: broker requires a non-root SSH account", ErrUnsupportedTarget)
		}
		if _, _, err := readBrokerBundle(ctx); err != nil {
			return err
		}
		_, err = client.Run(ctx, `test "$(uname -m)" = x86_64 && command -v systemctl >/dev/null && sudo -n true && case " $(id -nG) " in *" docker "*) exit 1;; esac`)
		return err
	}
	if version != "system" {
		item, _ := GetSoftware(softwareID)
		if _, ok := item.Artifacts[version]; ok {
			arch, archErr := client.Run(ctx, "uname -m")
			if archErr != nil {
				return fmt.Errorf("%w: unable to determine host architecture: %v", ErrUnavailable, archErr)
			}
			resolved, compatibilityErr := e.Artifacts.CheckCompatibility(ctx, host.OS, strings.TrimSpace(arch), softwareID, version)
			if compatibilityErr != nil {
				return compatibilityErr
			}
			_, preflightErr := client.Run(ctx, artifactPreflightCommand(resolved))
			return preflightErr
		}
		_, preflightErr := client.Run(ctx, "command -v apt-get >/dev/null 2>&1 || command -v dnf >/dev/null 2>&1 || command -v yum >/dev/null 2>&1 || command -v apk >/dev/null 2>&1")
		return preflightErr
	}
	_, err = client.Run(ctx, "command -v apt-get >/dev/null 2>&1 || command -v dnf >/dev/null 2>&1 || command -v yum >/dev/null 2>&1 || command -v apk >/dev/null 2>&1")
	return err
}

func (e *DirectExecutor) Inventory(ctx context.Context, user hosts.User, host hosts.Host) ([]Installation, error) {
	if e == nil || e.Direct == nil || e.SSH == nil || e.HostKey == nil || host.ConnectionMode != "direct" || strings.Contains(strings.ToLower(host.OS), "windows") {
		return nil, ErrUnavailable
	}
	connection, err := e.Direct.Resolve(ctx, user, host.ID)
	if err != nil {
		return nil, err
	}
	client, err := e.SSH.Connect(ctx, connection, e.HostKey)
	if err != nil {
		return nil, err
	}
	defer client.Close()
	items := make([]Installation, 0, len(ListCatalog()))
	for _, item := range ListCatalog() {
		if item.ID == brokerSoftwareID {
			entry, err := brokerInventory(ctx, client)
			if err != nil {
				return nil, err
			}
			items = append(items, entry)
			continue
		}
		command, commandErr := directInventoryCommand(item.ID)
		if commandErr != nil {
			items = append(items, inventoryEntry(item, "direct", false, false, ""))
			continue
		}
		output, runErr := client.Run(ctx, command)
		if runErr != nil {
			return nil, runErr
		}
		installed, version, parseErr := parseInventoryOutput(output)
		if parseErr != nil {
			return nil, parseErr
		}
		items = append(items, inventoryEntry(item, "direct", true, installed, version))
	}
	return items, nil
}

// AgentExecutor sends a catalog-derived request over a purpose-bound Agent
// session. It cannot address arbitrary ports or submit shell text.
type AgentExecutor struct {
	Sessions      *agentsession.Manager
	Tunnel        *agenttunnel.Manager
	Artifacts     ArtifactResolver
	ArtifactCache *ArtifactManager
	ArtifactFiles ArtifactStager
}

func (e *AgentExecutor) Validate(host hosts.Host, softwareID, version, targetDir string) error {
	if softwareID == brokerSoftwareID {
		return ErrUnavailable
	}
	if host.ConnectionMode != "agent" {
		return ErrInvalidVersion
	}
	if version != "system" {
		if err := validateCatalogVersion(host.OS, softwareID, version, e.Artifacts); err != nil {
			return err
		}
	}
	if targetDir != DefaultTargetDir {
		return ErrUnsupportedTarget
	}
	if strings.Contains(strings.ToLower(host.OS), "windows") {
		allowed := map[string]struct{}{"java": {}, "python": {}, "nodejs": {}, "nginx": {}, "openresty": {}, "mysql": {}, "mariadb": {}, "postgresql": {}, "redis": {}, "docker": {}, "go": {}, "git": {}, "docker-compose": {}, "supervisor": {}, "pm2": {}, "node-exporter": {}, "prometheus": {}, "grafana": {}}
		if _, ok := allowed[softwareID]; !ok {
			return ErrUnsupportedSoftware
		}
	}
	return nil
}

func (e *AgentExecutor) Preflight(ctx context.Context, user hosts.User, host hosts.Host, softwareID, version, targetDir string) error {
	if err := e.Validate(host, softwareID, version, targetDir); err != nil {
		return err
	}
	return e.Execute(ctx, user, host, Task{Operation: "preflight", Software: softwareID, Version: version, TargetDir: targetDir}, nil)
}

func (e *AgentExecutor) Inventory(ctx context.Context, user hosts.User, host hosts.Host) ([]Installation, error) {
	if e == nil || e.Sessions == nil || e.Tunnel == nil || host.ConnectionMode != "agent" {
		return nil, ErrUnavailable
	}
	session, err := e.Sessions.Open(ctx, user, host.ID, agentsession.Software)
	if err != nil {
		return nil, err
	}
	defer e.Sessions.Close(session.ID)
	channel, err := e.Tunnel.Open(session)
	if err != nil {
		return nil, err
	}
	defer e.Tunnel.Close(session.ID)
	catalogItems := ListCatalog()
	items := make([]Installation, len(catalogItems))
	asked := make([]int, 0, len(catalogItems))
	for index, item := range catalogItems {
		if err := e.Validate(host, item.ID, "system", DefaultTargetDir); err != nil {
			items[index] = inventoryEntry(item, "agent", false, false, "")
			continue
		}
		asked = append(asked, index)
	}
	err = pipelineInventory(asked, func(index int) error {
		payload, _ := json.Marshal(protocol.SoftwareRequest{Operation: "inventory", Software: catalogItems[index].ID, Version: "system", TargetDir: DefaultTargetDir})
		return channel.Send(protocol.TunnelFrame{Type: "data", SessionID: session.ID, Purpose: string(agentsession.Software), Payload: payload})
	}, func(index int) error {
		response, responseErr := receiveInventoryResponse(ctx, channel, session.ID, catalogItems[index].ID)
		if responseErr != nil {
			return responseErr
		}
		items[index] = inventoryEntry(catalogItems[index], "agent", true, response.Installed, response.Version)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return items, nil
}

// inventoryWindow stays below the Agent's software queue (16 frames), which
// refuses a frame when it is full.
const inventoryWindow = 8

// pipelineInventory keeps several requests in flight. The Agent answers a
// session's frames in order, and asking one at a time cost a full round trip
// per catalog item: 20 seconds on a remote host, longer than the page waits.
func pipelineInventory(asked []int, send, receive func(int) error) error {
	sent := 0
	for received := range asked {
		for sent < len(asked) && sent-received < inventoryWindow {
			if err := send(asked[sent]); err != nil {
				return err
			}
			sent++
		}
		if err := receive(asked[received]); err != nil {
			return err
		}
	}
	return nil
}

func receiveInventoryResponse(ctx context.Context, channel *agenttunnel.Channel, sessionID, softwareID string) (protocol.SoftwareResponse, error) {
	for {
		frame, err := channel.Receive(ctx)
		if err != nil {
			return protocol.SoftwareResponse{}, err
		}
		if frame.Type == "error" {
			return protocol.SoftwareResponse{}, errors.New(frame.Error)
		}
		if frame.Type != "data" || frame.SessionID != sessionID || frame.Purpose != string(agentsession.Software) {
			continue
		}
		return validateInventoryResponse(frame.Payload, softwareID)
	}
}

func validateInventoryResponse(payload []byte, softwareID string) (protocol.SoftwareResponse, error) {
	var response protocol.SoftwareResponse
	if err := json.Unmarshal(payload, &response); err != nil {
		return protocol.SoftwareResponse{}, ErrUnavailable
	}
	if response.Operation != "inventory" || response.Software != softwareID || !response.Success {
		if response.Error != "" {
			return protocol.SoftwareResponse{}, errors.New(response.Error)
		}
		return protocol.SoftwareResponse{}, ErrUnavailable
	}
	return response, nil
}

// RouterExecutor selects the transport from the authorized Host model.
type RouterExecutor struct {
	Direct *DirectExecutor
	Agent  *AgentExecutor
	// Agents supplies the identity each Agent reports on connect, so an Agent
	// host resolves its platform without the operator typing an OS string.
	Agents interface {
		ByHost(context.Context, string) (agent.Record, error)
	}
}

func (e *RouterExecutor) ResolvePlatform(ctx context.Context, user hosts.User, host hosts.Host) (Platform, error) {
	if strings.EqualFold(host.ConnectionMode, "agent") {
		if e != nil && e.Agents != nil {
			if record, err := e.Agents.ByHost(ctx, host.ID); err == nil && strings.TrimSpace(record.Identity.OS) != "" {
				return DetectPlatformFromFacts(host, PlatformFacts{OS: record.Identity.OS, OSVersion: record.Identity.OSVersion, Architecture: record.Identity.Architecture, Kernel: record.Identity.Kernel}, "agent"), nil
			}
		}
		return DetectPlatform(host), nil
	}
	if e == nil || e.Direct == nil {
		return Platform{}, ErrUnavailable
	}
	return e.Direct.ResolvePlatform(ctx, user, host)
}

func (e *RouterExecutor) Validate(host hosts.Host, softwareID, version, targetDir string) error {
	if host.ConnectionMode == "agent" {
		if e == nil || e.Agent == nil {
			return ErrUnavailable
		}
		return e.Agent.Validate(host, softwareID, version, targetDir)
	}
	if e == nil || e.Direct == nil {
		return ErrUnavailable
	}
	return e.Direct.Validate(host, softwareID, version, targetDir)
}

func (e *RouterExecutor) Preflight(ctx context.Context, user hosts.User, host hosts.Host, softwareID, version, targetDir string) error {
	if host.ConnectionMode == "agent" {
		if e == nil || e.Agent == nil {
			return ErrUnavailable
		}
		return e.Agent.Preflight(ctx, user, host, softwareID, version, targetDir)
	}
	if e == nil || e.Direct == nil {
		return ErrUnavailable
	}
	return e.Direct.Preflight(ctx, user, host, softwareID, version, targetDir)
}

func (e *RouterExecutor) Inventory(ctx context.Context, user hosts.User, host hosts.Host) ([]Installation, error) {
	if host.ConnectionMode == "agent" {
		if e == nil || e.Agent == nil {
			return nil, ErrUnavailable
		}
		return e.Agent.Inventory(ctx, user, host)
	}
	if e == nil || e.Direct == nil {
		return nil, ErrUnavailable
	}
	return e.Direct.Inventory(ctx, user, host)
}

func (e *RouterExecutor) Execute(ctx context.Context, user hosts.User, host hosts.Host, task Task, log func(string, string) error) error {
	if host.ConnectionMode == "agent" {
		if e == nil || e.Agent == nil {
			return ErrUnavailable
		}
		return e.Agent.Execute(ctx, user, host, task, log)
	}
	if e == nil || e.Direct == nil {
		return ErrUnavailable
	}
	return e.Direct.Execute(ctx, user, host, task, log)
}

func (e *DirectExecutor) Execute(ctx context.Context, user hosts.User, host hosts.Host, task Task, log func(string, string) error) error {
	if e == nil || e.Direct == nil || e.SSH == nil || e.HostKey == nil {
		return ErrUnavailable
	}
	if host.ConnectionMode != "direct" {
		return errors.New("Agent software executor is not configured")
	}
	connection, err := e.Direct.Resolve(ctx, user, host.ID)
	if err != nil {
		return err
	}
	client, err := e.SSH.Connect(ctx, connection, e.HostKey)
	if err != nil {
		return err
	}
	defer client.Close()
	if task.Software == brokerSoftwareID {
		if err = reportArtifactProgress(ctx, artifactProgress{Stage: string(StageInstalling)}); err != nil {
			return err
		}
		return executeBrokerInstall(ctx, client, connection.Username, task, log)
	}
	command := ""
	if task.Version == "system" {
		command, err = packageCommand(task.Operation, task.Software)
	} else {
		item, itemOK := GetSoftware(task.Software)
		if !itemOK {
			return ErrUnsupportedSoftware
		}
		if _, artifactOK := item.Artifacts[task.Version]; artifactOK {
			arch, archErr := client.Run(ctx, "uname -m")
			if archErr != nil {
				return fmt.Errorf("%w: unable to determine host architecture: %v", ErrUnavailable, archErr)
			}
			resolved, compatibilityErr := e.Artifacts.CheckCompatibility(ctx, host.OS, strings.TrimSpace(arch), task.Software, task.Version)
			if compatibilityErr != nil {
				return compatibilityErr
			}
			if task.Operation != "uninstall" {
				if log != nil {
					_ = log("system", "正在由面板下载并校验固定版本 Artifact")
				}
				if _, err = stageDirectArtifact(ctx, client, e.ArtifactCache, task.ID, task.Software, task.Version, resolved); err != nil {
					return err
				}
				if log != nil {
					_ = log("system", "Artifact 已通过目标端 SHA256 校验")
				}
			}
			command, err = artifactCommand(task.Operation, task.Software, task.Version, resolved)
		} else {
			command, err = packageCommandVersion(task.Operation, task.Software, task.Version)
		}
	}
	if err != nil {
		return err
	}
	if log != nil {
		_ = log("system", "已生成受控包管理器计划")
	}
	if err = reportArtifactProgress(ctx, artifactProgress{Stage: string(StageInstalling)}); err != nil {
		return err
	}
	output, err := client.Run(ctx, command)
	if log != nil && output != "" {
		_ = log("stdout", output)
	}
	return err
}

func artifactPreflightCommand(artifact Artifact) string {
	if artifact.InstallMethod == "verified-binary" {
		return managedComposePreflight()
	}
	return "set -eu; command -v curl >/dev/null 2>&1; command -v tar >/dev/null 2>&1; command -v sha256sum >/dev/null 2>&1; command -v gcc >/dev/null 2>&1; command -v make >/dev/null 2>&1; command -v systemctl >/dev/null 2>&1; command -v ss >/dev/null 2>&1"
}

// ArtifactPreflightCommand exposes the fixed capability probe to the Agent
// helper without exposing a shell-input seam.
func ArtifactPreflightCommand(artifact Artifact) string { return artifactPreflightCommand(artifact) }

// artifactCommand is assembled only from catalog metadata that has already
// passed ArtifactResolver validation. It never accepts shell text from a
// request. The source installer is intentionally narrow: a catalog source
// artifact is built into its managed prefix and its service/health checks are
// verified before the task can be marked successful.
func artifactCommand(operation, softwareID, version string, artifact Artifact) (string, error) {
	if artifact.InstallMethod == "verified-binary" {
		return managedComposeCommand(operation, softwareID, version, artifact)
	}
	if artifact.InstallMethod != "source-tarball" || !catalogVersionPattern.MatchString(softwareID) || !catalogVersionPattern.MatchString(version) {
		return "", ErrArtifactUnavailable
	}
	if err := ValidateArtifact(artifact); err != nil {
		return "", err
	}
	archivePath, err := ArtifactRemotePath(artifact.SHA256)
	if err != nil {
		return "", err
	}
	if !catalogVersionPattern.MatchString(artifact.ServiceName) || !catalogVersionPattern.MatchString(artifact.BinaryPath) || !catalogVersionPattern.MatchString(artifact.SourceDirectory) {
		return "", ErrArtifactInvalid
	}
	archCheck, err := artifactArchitectureCheck(artifact.SupportedArch)
	if err != nil {
		return "", err
	}
	prefix := path.Join(DefaultTargetDir, softwareID, version)
	unitPath := "/etc/systemd/system/" + artifact.ServiceName + ".service"
	binary := path.Join(prefix, "sbin", artifact.BinaryPath)
	marker := "# server-panel-managed " + softwareID + " " + version
	if operation == "uninstall" {
		return "set -eu; if [ ! -f " + shellQuote(unitPath) + " ] || ! grep -F -- " + shellQuote(marker) + " " + shellQuote(unitPath) + " >/dev/null 2>&1; then echo 'managed software service was not found' >&2; exit 1; fi; systemctl disable --now " + shellQuote(artifact.ServiceName) + " >/dev/null 2>&1 || true; rm -rf -- " + shellQuote(prefix) + "; rm -f -- " + shellQuote(unitPath) + "; systemctl daemon-reload", nil
	}
	if operation == "repair" {
		operation = "install"
	}
	if operation != "install" && operation != "upgrade" {
		return "", ErrInvalidTask
	}
	unit := marker + `
[Unit]
Description=Server Panel managed software
After=network-online.target
Wants=network-online.target
[Service]
Type=forking
ExecStart=` + binary + ` -c ` + artifact.ConfigPath + `
ExecReload=` + binary + ` -s reload
ExecStop=` + binary + ` -s quit
Restart=on-failure
[Install]
WantedBy=multi-user.target
`
	ports := ""
	portVerify := ""
	for _, port := range artifact.Ports {
		if port < 1 || port > 65535 {
			continue
		}
		portText := strconv.Itoa(port)
		ports += "if ss -ltnH | awk '$4 ~ /:" + portText + "$/ {found=1} END {exit found ? 0 : 1}'; then echo 'port " + portText + " is already in use; refusing to stop an unknown process' >&2; exit 42; fi; "
		portVerify += "ss -ltnH | awk '$4 ~ /:" + portText + "$/ {found=1} END {exit found ? 0 : 1}'; "
		if port == 80 {
			portVerify += "curl --fail --max-time 10 http://127.0.0.1/ >/dev/null; "
		}
	}
	configure := "./configure"
	for _, flag := range artifact.ConfigureFlags {
		configure += " " + shellQuote(flag)
	}
	configWrite := ""
	if strings.TrimSpace(artifact.DefaultConfig) != "" && strings.TrimSpace(artifact.ConfigPath) != "" {
		configWrite = "if [ ! -f " + shellQuote(artifact.ConfigPath) + " ]; then mkdir -p -- " + shellQuote(path.Dir(artifact.ConfigPath)) + "; printf '%s' " + shellQuote(artifact.DefaultConfig) + " > " + shellQuote(artifact.ConfigPath) + "; fi; "
	}
	configTest := ""
	if artifact.ConfigTest {
		configTest = binary + " -t -q -c " + shellQuote(artifact.ConfigPath) + "; "
	}
	// A listener on port 80 is never killed or adopted. The operation fails
	// before download/build and asks the caller to resolve the conflict.
	return "set -eu; if [ \"$(id -u)\" -ne 0 ]; then echo 'root privileges are required for verified artifacts' >&2; exit 1; fi; " + archCheck + ports + "archive=" + shellQuote(archivePath) + "; test -f \"$archive\"; " + checksumCommand(archivePath, artifact.SHA256) + "; work=$(mktemp -d /tmp/server-panel-artifact.XXXXXX); trap 'rm -rf -- \"$work\"' EXIT; tar -tzf \"$archive\" >/dev/null; tar -xzf \"$archive\" -C \"$work\"; src=\"$work/" + artifact.SourceDirectory + "\"; test -d \"$src\"; command -v gcc >/dev/null 2>&1; command -v make >/dev/null 2>&1; mkdir -p -- " + shellQuote(prefix) + " " + shellQuote(path.Dir(artifact.ConfigPath)) + " " + shellQuote(artifact.LogPath) + "; cd \"$src\"; " + configure + "; make -j1; make install; " + configWrite + "printf '%s' " + shellQuote(unit) + " > " + shellQuote(unitPath) + "; systemctl daemon-reload; " + configTest + "systemctl enable --now " + shellQuote(artifact.ServiceName) + "; systemctl is-active --quiet " + shellQuote(artifact.ServiceName) + "; " + binary + " -v 2>&1 | grep -F -- " + shellQuote(version) + "; " + portVerify + "true", nil
}

// ArtifactCommand returns the catalog-derived installer used by the direct
// executor and the privileged Agent helper.
func ArtifactCommand(operation, softwareID, version string, artifact Artifact) (string, error) {
	return artifactCommand(operation, softwareID, version, artifact)
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'"
}

func (e *AgentExecutor) Execute(ctx context.Context, user hosts.User, host hosts.Host, task Task, log func(string, string) error) error {
	if e == nil || e.Sessions == nil || e.Tunnel == nil || host.ConnectionMode != "agent" {
		return ErrUnavailable
	}
	if task.Version != "system" && task.Operation != "uninstall" && task.Operation != "preflight" {
		item, found := GetSoftware(task.Software)
		_, artifactOK := item.Artifacts[task.Version]
		if found && artifactOK {
			resolved, resolveErr := e.Artifacts.ResolveForHost(ctx, host.OS, task.Software, task.Version)
			if resolveErr != nil {
				return resolveErr
			}
			if log != nil {
				_ = log("system", "正在由面板下载并校验固定版本 Artifact")
			}
			if err := stageAgentArtifact(ctx, e.ArtifactFiles, e.ArtifactCache, user, host.ID, task.ID, task.Software, task.Version, resolved); err != nil {
				return err
			}
			if log != nil {
				_ = log("system", "Artifact 已通过 Agent 传输校验并进入目标端 SHA256 校验")
			}
		}
	}
	if err := reportArtifactProgress(ctx, artifactProgress{Stage: string(StageInstalling)}); err != nil {
		return err
	}
	session, err := e.Sessions.Open(ctx, user, host.ID, agentsession.Software)
	if err != nil {
		return err
	}
	defer e.Sessions.Close(session.ID)
	channel, err := e.Tunnel.Open(session)
	if err != nil {
		return err
	}
	defer e.Tunnel.Close(session.ID)
	payload, _ := json.Marshal(protocol.SoftwareRequest{Operation: task.Operation, Software: task.Software, Version: task.Version, TargetDir: task.TargetDir})
	if err := channel.Send(protocol.TunnelFrame{Type: "data", SessionID: session.ID, Purpose: string(agentsession.Software), Payload: payload}); err != nil {
		return err
	}
	for {
		frame, receiveErr := channel.Receive(ctx)
		if receiveErr != nil {
			return receiveErr
		}
		if frame.Type == "error" {
			return errors.New(frame.Error)
		}
		if frame.Type != "data" {
			continue
		}
		var response protocol.SoftwareResponse
		if err := json.Unmarshal(frame.Payload, &response); err != nil {
			return ErrUnavailable
		}
		if response.Output != "" && log != nil {
			_ = log("stdout", response.Output)
		}
		if !response.Success {
			if response.Error == "" {
				return ErrUnavailable
			}
			return errors.New(response.Error)
		}
		return nil
	}
}

func packageCommand(operation, softwareID string) (string, error) {
	return packageCommandVersion(operation, softwareID, "system")
}

var catalogVersionPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.+_-]{0,31}$`)

func packageCommandVersion(operation, softwareID, version string) (string, error) {
	if operation == "repair" {
		// Repair is deliberately idempotent: the adapter re-runs the allowlisted
		// package install and the normal inventory/health verification follows.
		operation = "install"
	}
	packages := map[string]string{
		"apache":         "apache2",
		"openresty":      "openresty",
		"php":            "php",
		"java":           "openjdk",
		"python":         "python3",
		"nodejs":         "nodejs",
		"nginx":          "nginx",
		"tomcat":         "tomcat",
		"mysql":          "mysql-server",
		"postgresql":     "postgresql",
		"mongodb":        "mongodb",
		"redis":          "redis-server",
		"memcached":      "memcached",
		"rabbitmq":       "rabbitmq-server",
		"kafka":          "kafka",
		"zookeeper":      "zookeeper",
		"elasticsearch":  "elasticsearch",
		"docker":         "docker.io",
		"mariadb":        "mariadb-server",
		"go":             "golang",
		"bun":            "bun",
		"git":            "git",
		"acl":            "acl",
		"docker-compose": "docker-compose-plugin",
		"supervisor":     "supervisor",
		"pm2":            "pm2",
		"node-exporter":  "golang-github-prometheus-node-exporter",
		"prometheus":     "golang-github-prometheus",
		"grafana":        "grafana",
	}
	packageName := packages[strings.TrimSpace(softwareID)]
	if packageName == "" {
		return "", ErrUnsupportedSoftware
	}
	if version != "system" && !catalogVersionPattern.MatchString(version) {
		return "", ErrInvalidVersion
	}
	aptPackage, rpmPackage, apkPackage := packageName, packageName, packageName
	composeSystemPackage := softwareID == "docker-compose" && version == "system"
	if composeSystemPackage {
		// Docker Compose's distro package name differs from Docker's own APT
		// repository package. Prefer the installed/repository-native V2 package
		// on Ubuntu/Debian, falling back only to package names that actually
		// exist in the configured official repositories.
		aptPackage = ""
		apkPackage = "docker-cli-compose"
	}
	// PostgreSQL uses a split server/client package on RPM based systems.
	// Installing the client package alone makes inventory report a false
	// positive while leaving the database service unavailable (the CentOS 7
	// acceptance host exposed this exact failure). Keep Debian/Alpine on their
	// distro-native package name and select the server package for RPM.
	if softwareID == "postgresql" {
		rpmPackage = "postgresql-server"
	}
	if version != "system" {
		aptPackage, rpmPackage, apkPackage = packageName+"="+version, packageName+"-"+version, packageName+"="+version
	}
	// Direct SSH credentials commonly belong to a non-root operator. Keep the
	// package vocabulary fixed, but elevate only the server-owned package
	// manager invocation when sudo is available; root credentials continue to
	// work without requiring sudo to be installed.
	rootPrefix := "if [ \"$(id -u)\" -eq 0 ]; then root_cmd=; elif command -v sudo >/dev/null 2>&1; then root_cmd='sudo -n'; else echo 'superuser privileges are required' >&2; exit 1; fi;"
	// Third-party yum repositories may be temporarily unreachable.  Skipping
	// only unavailable metadata lets allowlisted packages use healthy mirrors.
	yumPrefix := "$root_cmd yum --setopt=skip_if_unavailable=true"
	switch operation {
	case "install":
		postInstall := ""
		aptInstall := fmt.Sprintf("DEBIAN_FRONTEND=noninteractive $root_cmd apt-get update && DEBIAN_FRONTEND=noninteractive $root_cmd apt-get install -y -- %s", aptPackage)
		if composeSystemPackage {
			aptInstall = "DEBIAN_FRONTEND=noninteractive $root_cmd apt-get update && selected=''; for candidate in docker-compose-plugin docker-compose-v2 docker-compose; do if apt-cache show \"$candidate\" >/dev/null 2>&1; then selected=$candidate; break; fi; done; if [ -z \"$selected\" ]; then echo 'Docker Compose package is unavailable in configured repositories' >&2; exit 1; fi; DEBIAN_FRONTEND=noninteractive $root_cmd apt-get install -y -- \"$selected\""
		}
		rpmInstall := fmt.Sprintf("%s install -y -- %s", yumPrefix, rpmPackage)
		if softwareID == "prometheus" {
			// CentOS 7 EPEL's Prometheus RPM declares systemd-sysusers as a
			// file dependency even though its pre-install script tolerates that
			// helper being absent. Download the catalog-selected RPM and install
			// it without dependency resolution only after the normal yum path
			// fails; the package name remains fixed by the catalog and the
			// service is still verified by the post-install hook below.
			rpmInstall = fmt.Sprintf("if %s; then :; else work=$(mktemp -d /tmp/server-panel-prometheus.XXXXXX); trap 'rm -rf -- \"$work\"' EXIT; yumdownloader --destdir=\"$work\" %s; rpm -Uvh --replacepkgs --nodeps \"$work\"/%s-*.rpm; fi", rpmInstall, rpmPackage, rpmPackage)
		}
		if softwareID == "postgresql" {
			// RPM PostgreSQL packages ship an uninitialized data directory. Make
			// the first install verifiable by initializing it idempotently and
			// starting the catalog service; Debian packages already perform their
			// own cluster initialization and do not expose postgresql-setup.
			postInstall = "; if command -v postgresql-setup >/dev/null 2>&1; then if [ ! -f /var/lib/pgsql/data/PG_VERSION ]; then postgresql-setup initdb; fi; systemctl enable --now postgresql; fi"
		} else if softwareID == "node-exporter" {
			// Package names and unit names differ across distributions. Start the
			// first matching catalog unit when the package provides one, while
			// keeping the operation idempotent on systems without systemd.
			postInstall = "; if command -v systemctl >/dev/null 2>&1; then if systemctl cat node_exporter.service >/dev/null 2>&1; then systemctl enable --now node_exporter; elif systemctl cat prometheus-node-exporter.service >/dev/null 2>&1; then systemctl enable --now prometheus-node-exporter; fi; fi"
		} else if softwareID == "prometheus" {
			postInstall = "; if command -v systemctl >/dev/null 2>&1 && systemctl cat prometheus.service >/dev/null 2>&1; then if ! id prometheus >/dev/null 2>&1; then useradd --system --no-create-home --shell /sbin/nologin prometheus; fi; mkdir -p /var/lib/prometheus; chown -R prometheus:prometheus /var/lib/prometheus /etc/prometheus; systemctl enable --now prometheus; fi"
		}
		return hostlimit.Wrap(fmt.Sprintf("%s if command -v apt-get >/dev/null 2>&1; then %s; elif command -v dnf >/dev/null 2>&1; then $root_cmd dnf install -y -- %s; elif command -v yum >/dev/null 2>&1; then %s; elif command -v apk >/dev/null 2>&1; then $root_cmd apk add --no-cache %s; else echo 'supported package manager not found' >&2; exit 127; fi%s", rootPrefix, aptInstall, rpmPackage, rpmInstall, apkPackage, postInstall)), nil
	case "upgrade":
		aptUpgrade := fmt.Sprintf("DEBIAN_FRONTEND=noninteractive $root_cmd apt-get install --only-upgrade -y -- %s", aptPackage)
		if composeSystemPackage {
			aptUpgrade = "selected=''; for candidate in docker-compose-plugin docker-compose-v2 docker-compose; do status=$(dpkg-query -W -f='${db:Status-Abbrev}' -- \"$candidate\" 2>/dev/null || true); case \"${status#?}\" in i*) selected=$candidate; break;; esac; done; if [ -z \"$selected\" ]; then echo 'Docker Compose is not installed' >&2; exit 1; fi; DEBIAN_FRONTEND=noninteractive $root_cmd apt-get install --only-upgrade -y -- \"$selected\""
		}
		return hostlimit.Wrap(fmt.Sprintf("%s if command -v apt-get >/dev/null 2>&1; then %s; elif command -v dnf >/dev/null 2>&1; then $root_cmd dnf upgrade -y -- %s; elif command -v yum >/dev/null 2>&1; then %s update -y -- %s; elif command -v apk >/dev/null 2>&1; then $root_cmd apk upgrade --no-cache %s; else echo 'supported package manager not found' >&2; exit 127; fi", rootPrefix, aptUpgrade, rpmPackage, yumPrefix, rpmPackage, apkPackage)), nil
	case "uninstall":
		aptRemove := fmt.Sprintf("DEBIAN_FRONTEND=noninteractive $root_cmd apt-get remove -y -- %s", aptPackage)
		if composeSystemPackage {
			aptRemove = "selected=''; for candidate in docker-compose-plugin docker-compose-v2 docker-compose; do status=$(dpkg-query -W -f='${db:Status-Abbrev}' -- \"$candidate\" 2>/dev/null || true); case \"${status#?}\" in i*) selected=$candidate; break;; esac; done; if [ -z \"$selected\" ]; then echo 'Docker Compose is not installed' >&2; exit 1; fi; DEBIAN_FRONTEND=noninteractive $root_cmd apt-get remove -y -- \"$selected\""
		}
		return hostlimit.Wrap(fmt.Sprintf("%s if command -v apt-get >/dev/null 2>&1; then %s; elif command -v dnf >/dev/null 2>&1; then $root_cmd dnf remove -y -- %s; elif command -v yum >/dev/null 2>&1; then %s remove -y -- %s; elif command -v apk >/dev/null 2>&1; then $root_cmd apk del %s; else echo 'supported package manager not found' >&2; exit 127; fi", rootPrefix, aptRemove, rpmPackage, yumPrefix, rpmPackage, apkPackage)), nil
	default:
		return "", ErrInvalidTask
	}
}

func directInventoryCommand(softwareID string) (string, error) {
	packages, ok := directInventoryPackages[strings.TrimSpace(softwareID)]
	if !ok {
		return "", ErrUnsupportedSoftware
	}
	prefix := ""
	if softwareID == "docker-compose" {
		prefix = ManagedComposeInventoryProbe()
	}
	script := directInventoryScript(packages)
	if binaries := directInventoryBinaries[strings.TrimSpace(softwareID)]; len(binaries) > 0 {
		script = strings.TrimSuffix(script, directInventoryAbsent) + directBinaryFallback(binaries) + directInventoryAbsent
	}
	return prefix + script, nil
}

// directInventoryAbsent is the closing line of directInventoryScript.
const directInventoryAbsent = `printf 'absent\t\n'`

// directInventoryBinaries detects source/tarball installs (e.g. MySQL under
// /usr/local/mysql) that no package manager knows about.
var directInventoryBinaries = map[string][]string{
	"mysql":         {"mysqld"},
	"mariadb":       {"mariadbd"},
	"nginx":         {"nginx"},
	"openresty":     {"openresty"},
	"redis":         {"redis-server"},
	"postgresql":    {"postgres"},
	"memcached":     {"memcached"},
	"mongodb":       {"mongod"},
	"php":           {"php-fpm", "php"},
	"elasticsearch": {"elasticsearch"},
}

func directBinaryFallback(binaries []string) string {
	script := ""
	for _, name := range binaries {
		script += `bin=$(command -v ` + shellQuote(name) + ` 2>/dev/null || ls -1 /usr/local/*/bin/` + name + ` /usr/local/*/sbin/` + name + ` /opt/*/bin/` + name + ` /opt/*/sbin/` + name + ` 2>/dev/null | head -n 1); ` +
			`if [ -n "$bin" ] && [ -x "$bin" ]; then version=$("$bin" --version 2>&1 || "$bin" -v 2>&1); ` +
			`version=$(printf '%s' "$version" | grep -o '[0-9][0-9]*\.[0-9][0-9]*\(\.[0-9][0-9]*\)\{0,1\}' | head -n 1); ` +
			`printf 'installed\t%s\n' "$version"; exit 0; fi; `
	}
	return script
}

type directInventoryPackageSet struct {
	Debian []string
	RPM    []string
	Alpine []string
}

var directInventoryPackages = map[string]directInventoryPackageSet{
	"acl":            {Debian: []string{"acl"}, RPM: []string{"acl"}, Alpine: []string{"acl"}},
	"apache":         {Debian: []string{"apache2"}, RPM: []string{"httpd"}, Alpine: []string{"apache2"}},
	"openresty":      {Debian: []string{"openresty"}, RPM: []string{"openresty"}, Alpine: []string{"openresty"}},
	"php":            {Debian: []string{"php", "php-fpm"}, RPM: []string{"php", "php-fpm"}, Alpine: []string{"php", "php-fpm"}},
	"java":           {Debian: []string{"default-jre", "openjdk-21-jre", "openjdk-17-jre", "openjdk-11-jre", "openjdk-8-jre"}, RPM: []string{"java-21-openjdk", "java-17-openjdk", "java-11-openjdk", "java-1.8.0-openjdk"}, Alpine: []string{"openjdk21-jre", "openjdk17-jre", "openjdk11-jre", "openjdk8-jre"}},
	"python":         {Debian: []string{"python3"}, RPM: []string{"python3"}, Alpine: []string{"python3"}},
	"nodejs":         {Debian: []string{"nodejs"}, RPM: []string{"nodejs"}, Alpine: []string{"nodejs"}},
	"nginx":          {Debian: []string{"nginx"}, RPM: []string{"nginx"}, Alpine: []string{"nginx"}},
	"tomcat":         {Debian: []string{"tomcat10", "tomcat9", "tomcat"}, RPM: []string{"tomcat"}, Alpine: []string{"tomcat"}},
	"mysql":          {Debian: []string{"mysql-server", "mysql-community-server", "mariadb-server"}, RPM: []string{"mysql-community-server", "mysql-server", "mariadb-server"}, Alpine: []string{"mysql", "mariadb"}},
	"mariadb":        {Debian: []string{"mariadb-server"}, RPM: []string{"mariadb-server"}, Alpine: []string{"mariadb"}},
	"postgresql":     {Debian: []string{"postgresql"}, RPM: []string{"postgresql-server", "postgresql"}, Alpine: []string{"postgresql"}},
	"mongodb":        {Debian: []string{"mongodb-org", "mongodb"}, RPM: []string{"mongodb-org", "mongodb"}, Alpine: []string{"mongodb"}},
	"redis":          {Debian: []string{"redis-server"}, RPM: []string{"redis"}, Alpine: []string{"redis"}},
	"memcached":      {Debian: []string{"memcached"}, RPM: []string{"memcached"}, Alpine: []string{"memcached"}},
	"rabbitmq":       {Debian: []string{"rabbitmq-server"}, RPM: []string{"rabbitmq-server"}, Alpine: []string{"rabbitmq-server"}},
	"kafka":          {Debian: []string{"kafka"}, RPM: []string{"kafka"}, Alpine: []string{"kafka"}},
	"zookeeper":      {Debian: []string{"zookeeper"}, RPM: []string{"zookeeper"}, Alpine: []string{"zookeeper"}},
	"elasticsearch":  {Debian: []string{"elasticsearch"}, RPM: []string{"elasticsearch"}, Alpine: []string{"elasticsearch"}},
	"docker":         {Debian: []string{"docker.io", "docker-ce", "docker-ce-cli"}, RPM: []string{"docker-ce", "moby-engine", "docker"}, Alpine: []string{"docker"}},
	"go":             {Debian: []string{"golang"}, RPM: []string{"golang"}, Alpine: []string{"go"}},
	"bun":            {Debian: []string{"bun"}, RPM: []string{"bun"}, Alpine: []string{"bun"}},
	"git":            {Debian: []string{"git"}, RPM: []string{"git"}, Alpine: []string{"git"}},
	"docker-compose": {Debian: []string{"docker-compose-plugin", "docker-compose-v2", "docker-compose"}, RPM: []string{"docker-compose-plugin", "docker-compose"}, Alpine: []string{"docker-cli-compose"}},
	"supervisor":     {Debian: []string{"supervisor"}, RPM: []string{"supervisor"}, Alpine: []string{"supervisor"}},
	"pm2":            {Debian: []string{"pm2"}, RPM: []string{"pm2"}, Alpine: []string{"pm2"}},
	"node-exporter":  {Debian: []string{"prometheus-node-exporter"}, RPM: []string{"golang-github-prometheus-node-exporter", "node_exporter"}, Alpine: []string{"node-exporter"}},
	"prometheus":     {Debian: []string{"prometheus"}, RPM: []string{"golang-github-prometheus", "prometheus"}, Alpine: []string{"prometheus"}},
	"grafana":        {Debian: []string{"grafana"}, RPM: []string{"grafana"}, Alpine: []string{"grafana"}},
}

func directInventoryScript(packages directInventoryPackageSet) string {
	return "if command -v dpkg-query >/dev/null 2>&1; then for pkg in " + strings.Join(packages.Debian, " ") + "; do status=$(dpkg-query -W -f='${db:Status-Abbrev}' -- \"$pkg\" 2>/dev/null) || continue; case \"${status#?}\" in i*) version=$(dpkg-query -W -f='${Version}' -- \"$pkg\" 2>/dev/null) && { printf 'installed\\t%s\\n' \"$version\"; exit 0; } ;; esac; done; elif command -v rpm >/dev/null 2>&1; then for pkg in " + strings.Join(packages.RPM, " ") + "; do version=$(rpm -q --qf '%{VERSION}-%{RELEASE}' -- \"$pkg\" 2>/dev/null) && { printf 'installed\\t%s\\n' \"$version\"; exit 0; }; done; elif command -v apk >/dev/null 2>&1; then for pkg in " + strings.Join(packages.Alpine, " ") + "; do version=$(apk info -e -v -- \"$pkg\" 2>/dev/null) && { printf 'installed\\t%s\\n' \"$version\"; exit 0; }; done; fi; printf 'absent\\t\\n'"
}
