package software

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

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
	Direct  *remote.DirectResolver
	SSH     *remote.SSHClient
	HostKey ssh.HostKeyCallback
}

func (e *DirectExecutor) Validate(host hosts.Host, _ string, version, targetDir string) error {
	if strings.Contains(strings.ToLower(host.OS), "windows") || host.ConnectionMode != "direct" {
		return ErrUnavailable
	}
	if version != "system" {
		return ErrInvalidVersion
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
	Sessions *agentsession.Manager
	Tunnel   *agenttunnel.Manager
}

func (e *AgentExecutor) Validate(host hosts.Host, softwareID, version, targetDir string) error {
	if host.ConnectionMode != "agent" || version != "system" {
		return ErrInvalidVersion
	}
	if targetDir != DefaultTargetDir {
		return ErrUnsupportedTarget
	}
	if strings.Contains(strings.ToLower(host.OS), "windows") {
		allowed := map[string]struct{}{"java": {}, "python": {}, "nodejs": {}, "nginx": {}, "mysql": {}, "postgresql": {}, "redis": {}, "docker": {}}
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
	items := make([]Installation, 0, len(ListCatalog()))
	for _, item := range ListCatalog() {
		if err := e.Validate(host, item.ID, "system", DefaultTargetDir); err != nil {
			items = append(items, inventoryEntry(item, "agent", false, false, ""))
			continue
		}
		payload, _ := json.Marshal(protocol.SoftwareRequest{Operation: "inventory", Software: item.ID, Version: "system", TargetDir: DefaultTargetDir})
		if err := channel.Send(protocol.TunnelFrame{Type: "data", SessionID: session.ID, Purpose: string(agentsession.Software), Payload: payload}); err != nil {
			return nil, err
		}
		response, responseErr := receiveInventoryResponse(ctx, channel, session.ID, item.ID)
		if responseErr != nil {
			return nil, responseErr
		}
		items = append(items, inventoryEntry(item, "agent", true, response.Installed, response.Version))
	}
	return items, nil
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
	if task.Version != "system" {
		return fmt.Errorf("version %s requires a verified installer source", task.Version)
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
	command, err := packageCommand(task.Operation, task.Software)
	if err != nil {
		return err
	}
	if log != nil {
		_ = log("system", "已生成受控包管理器计划")
	}
	output, err := client.Run(ctx, command)
	if log != nil && output != "" {
		_ = log("stdout", output)
	}
	return err
}

func (e *AgentExecutor) Execute(ctx context.Context, user hosts.User, host hosts.Host, task Task, log func(string, string) error) error {
	if e == nil || e.Sessions == nil || e.Tunnel == nil || host.ConnectionMode != "agent" {
		return ErrUnavailable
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
	packages := map[string]string{
		"apache":        "apache2",
		"php":           "php",
		"java":          "openjdk",
		"python":        "python3",
		"nodejs":        "nodejs",
		"nginx":         "nginx",
		"tomcat":        "tomcat",
		"mysql":         "mysql-server",
		"postgresql":    "postgresql",
		"mongodb":       "mongodb",
		"redis":         "redis-server",
		"memcached":     "memcached",
		"rabbitmq":      "rabbitmq-server",
		"kafka":         "kafka",
		"zookeeper":     "zookeeper",
		"elasticsearch": "elasticsearch",
		"docker":        "docker.io",
	}
	packageName := packages[strings.TrimSpace(softwareID)]
	if packageName == "" {
		return "", ErrUnsupportedSoftware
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
		return fmt.Sprintf("%s if command -v apt-get >/dev/null 2>&1; then DEBIAN_FRONTEND=noninteractive $root_cmd apt-get update && DEBIAN_FRONTEND=noninteractive $root_cmd apt-get install -y -- %s; elif command -v dnf >/dev/null 2>&1; then $root_cmd dnf install -y -- %s; elif command -v yum >/dev/null 2>&1; then %s install -y -- %s; elif command -v apk >/dev/null 2>&1; then $root_cmd apk add --no-cache %s; else echo 'supported package manager not found' >&2; exit 127; fi", rootPrefix, packageName, packageName, yumPrefix, packageName, packageName), nil
	case "upgrade":
		return fmt.Sprintf("%s if command -v apt-get >/dev/null 2>&1; then DEBIAN_FRONTEND=noninteractive $root_cmd apt-get update && DEBIAN_FRONTEND=noninteractive $root_cmd apt-get install --only-upgrade -y -- %s; elif command -v dnf >/dev/null 2>&1; then $root_cmd dnf upgrade -y -- %s; elif command -v yum >/dev/null 2>&1; then %s update -y -- %s; elif command -v apk >/dev/null 2>&1; then $root_cmd apk upgrade --no-cache %s; else echo 'supported package manager not found' >&2; exit 127; fi", rootPrefix, packageName, packageName, yumPrefix, packageName, packageName), nil
	case "uninstall":
		return fmt.Sprintf("%s if command -v apt-get >/dev/null 2>&1; then DEBIAN_FRONTEND=noninteractive $root_cmd apt-get remove -y -- %s; elif command -v dnf >/dev/null 2>&1; then $root_cmd dnf remove -y -- %s; elif command -v yum >/dev/null 2>&1; then %s remove -y -- %s; elif command -v apk >/dev/null 2>&1; then $root_cmd apk del %s; else echo 'supported package manager not found' >&2; exit 127; fi", rootPrefix, packageName, packageName, yumPrefix, packageName, packageName), nil
	default:
		return "", ErrInvalidTask
	}
}

func directInventoryCommand(softwareID string) (string, error) {
	packages, ok := directInventoryPackages[strings.TrimSpace(softwareID)]
	if !ok {
		return "", ErrUnsupportedSoftware
	}
	return directInventoryScript(packages), nil
}

type directInventoryPackageSet struct {
	Debian []string
	RPM    []string
	Alpine []string
}

var directInventoryPackages = map[string]directInventoryPackageSet{
	"apache":        {Debian: []string{"apache2"}, RPM: []string{"httpd"}, Alpine: []string{"apache2"}},
	"php":           {Debian: []string{"php", "php-fpm"}, RPM: []string{"php", "php-fpm"}, Alpine: []string{"php", "php-fpm"}},
	"java":          {Debian: []string{"default-jre", "openjdk-21-jre", "openjdk-17-jre", "openjdk-11-jre", "openjdk-8-jre"}, RPM: []string{"java-21-openjdk", "java-17-openjdk", "java-11-openjdk", "java-1.8.0-openjdk"}, Alpine: []string{"openjdk21-jre", "openjdk17-jre", "openjdk11-jre", "openjdk8-jre"}},
	"python":        {Debian: []string{"python3"}, RPM: []string{"python3"}, Alpine: []string{"python3"}},
	"nodejs":        {Debian: []string{"nodejs"}, RPM: []string{"nodejs"}, Alpine: []string{"nodejs"}},
	"nginx":         {Debian: []string{"nginx"}, RPM: []string{"nginx"}, Alpine: []string{"nginx"}},
	"tomcat":        {Debian: []string{"tomcat10", "tomcat9", "tomcat"}, RPM: []string{"tomcat"}, Alpine: []string{"tomcat"}},
	"mysql":         {Debian: []string{"mysql-server", "mysql-community-server", "mariadb-server"}, RPM: []string{"mysql-community-server", "mysql-server", "mariadb-server"}, Alpine: []string{"mysql", "mariadb"}},
	"postgresql":    {Debian: []string{"postgresql"}, RPM: []string{"postgresql-server", "postgresql"}, Alpine: []string{"postgresql"}},
	"mongodb":       {Debian: []string{"mongodb-org", "mongodb"}, RPM: []string{"mongodb-org", "mongodb"}, Alpine: []string{"mongodb"}},
	"redis":         {Debian: []string{"redis-server"}, RPM: []string{"redis"}, Alpine: []string{"redis"}},
	"memcached":     {Debian: []string{"memcached"}, RPM: []string{"memcached"}, Alpine: []string{"memcached"}},
	"rabbitmq":      {Debian: []string{"rabbitmq-server"}, RPM: []string{"rabbitmq-server"}, Alpine: []string{"rabbitmq-server"}},
	"kafka":         {Debian: []string{"kafka"}, RPM: []string{"kafka"}, Alpine: []string{"kafka"}},
	"zookeeper":     {Debian: []string{"zookeeper"}, RPM: []string{"zookeeper"}, Alpine: []string{"zookeeper"}},
	"elasticsearch": {Debian: []string{"elasticsearch"}, RPM: []string{"elasticsearch"}, Alpine: []string{"elasticsearch"}},
	"docker":        {Debian: []string{"docker.io", "docker-ce", "docker-ce-cli"}, RPM: []string{"docker-ce", "moby-engine", "docker"}, Alpine: []string{"docker"}},
}

func directInventoryScript(packages directInventoryPackageSet) string {
	return "if command -v dpkg-query >/dev/null 2>&1; then for pkg in " + strings.Join(packages.Debian, " ") + "; do version=$(dpkg-query -W -f='${Version}' -- \"$pkg\" 2>/dev/null) && { printf 'installed\\t%s\\n' \"$version\"; exit 0; }; done; elif command -v rpm >/dev/null 2>&1; then for pkg in " + strings.Join(packages.RPM, " ") + "; do version=$(rpm -q --qf '%{VERSION}-%{RELEASE}' -- \"$pkg\" 2>/dev/null) && { printf 'installed\\t%s\\n' \"$version\"; exit 0; }; done; elif command -v apk >/dev/null 2>&1; then for pkg in " + strings.Join(packages.Alpine, " ") + "; do version=$(apk info -e -v -- \"$pkg\" 2>/dev/null) && { printf 'installed\\t%s\\n' \"$version\"; exit 0; }; done; fi; printf 'absent\\t\\n'"
}
