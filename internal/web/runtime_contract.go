package web

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/feature"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	runtimecontract "github.com/dapenginfo/server-panel-v4/internal/runtimecontract"
	"github.com/google/uuid"
)

func (s *Server) setRuntimeHeaders(writer http.ResponseWriter) {
	requestID := strings.TrimSpace(writer.Header().Get("X-Request-ID"))
	if requestID == "" {
		requestID = uuid.NewString()
	}
	writer.Header().Set("X-Request-ID", requestID)
	writer.Header().Set("X-ServerPanel-Version", s.runtimeMeta.ServerVersion)
	writer.Header().Set("X-ServerPanel-Commit", s.runtimeMeta.BuildCommit)
	writer.Header().Set("X-API-Contract", s.runtimeMeta.APIContractHash)
	writer.Header().Set("X-API-Version", s.runtimeMeta.APIVersion)
	writer.Header().Set("X-API-Version-Hash", s.runtimeMeta.APIVersionHash)
	writer.Header().Set("X-Schema-Hash", s.runtimeMeta.SchemaHash)
	writer.Header().Set("X-Plugin-Hash", s.runtimeMeta.PluginHash)
	writer.Header().Set("X-V8-Contract-Hash", s.runtimeMeta.V8ContractHash)
	writer.Header().Set("X-MCP-Contract", s.currentMCPContractHash())
	writer.Header().Set("X-Provider-Capability-Contract", s.currentProviderCapabilityHash())
}

func (s *Server) runtimeAPI(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writeAPIError(writer, http.StatusMethodNotAllowed, "runtime metadata is read-only")
		return
	}
	runtime := s.currentRuntimeMetadata()
	manifest := runtime.Manifest()
	// Keep the V7.2 nested Metadata response while exposing the V7.3 flat
	// manifest fields. This makes the new endpoint safe for old clients and
	// gives bootstrap code one canonical shape to validate.
	manifest["mcpContractHash"] = s.currentMCPContractHash()
	writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "runtime": runtime, "manifest": manifest, "version": manifest["version"], "commit": manifest["commit"], "buildTime": manifest["buildTime"], "apiContractHash": manifest["apiContractHash"], "frontendHash": manifest["frontendHash"], "featureManifestHash": manifest["featureManifestHash"], "mcpContractHash": manifest["mcpContractHash"], "providerCapabilityHash": manifest["providerCapabilityHash"], "apiVersionHash": manifest["apiVersionHash"], "schemaHash": manifest["schemaHash"], "pluginHash": manifest["pluginHash"], "v8ContractHash": manifest["v8ContractHash"], "schemaVersion": manifest["schemaVersion"], "agentProtocolVersion": manifest["agentProtocolVersion"], "featureManifest": manifest["featureManifest"]})
}

func (s *Server) featuresAPI(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writeAPIError(writer, http.StatusMethodNotAllowed, "feature manifest is read-only")
		return
	}
	if s.services.Auth == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "feature manifest unavailable")
		return
	}
	cookie, err := request.Cookie(sessionCookie)
	if err != nil {
		writeAPIError(writer, http.StatusUnauthorized, "authentication required")
		return
	}
	user, err := s.services.Auth.CurrentUser(request.Context(), cookie.Value)
	if err != nil {
		writeAPIError(writer, http.StatusUnauthorized, "authentication required")
		return
	}
	manifest := feature.Manifest()
	if user.Role != "admin" {
		for name, item := range manifest {
			if item.Permission == "admin" {
				item.Enabled = false
				manifest[name] = item
			}
		}
	}
	writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "version": s.runtimeMeta.ServerVersion, "hash": s.runtimeMeta.FeatureManifestHash, "features": manifest})
}

func (s *Server) hostCapabilitiesAPI(writer http.ResponseWriter, request *http.Request) {
	if strings.Contains(strings.TrimPrefix(request.URL.Path, "/api/v7/hosts/"), "/apps/") {
		if strings.HasSuffix(request.URL.Path, "/protection") {
			s.appProtectionAPI(writer, request)
		} else {
			s.appLifecycleAPI(writer, request)
		}
		return
	}
	if strings.HasSuffix(strings.TrimSpace(request.URL.Path), "/workspace") {
		s.hostWorkspaceAPI(writer, request)
		return
	}
	if request.Method != http.MethodGet || s.services.Hosts == nil || s.services.Auth == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "host capability manifest unavailable")
		return
	}
	cookie, err := request.Cookie(sessionCookie)
	if err != nil {
		writeAPIError(writer, http.StatusUnauthorized, "authentication required")
		return
	}
	user, err := s.services.Auth.CurrentUser(request.Context(), cookie.Value)
	if err != nil {
		writeAPIError(writer, http.StatusUnauthorized, "authentication required")
		return
	}
	path := strings.TrimPrefix(request.URL.Path, "/api/v7/hosts/")
	if !strings.HasSuffix(path, "/capabilities") {
		writeAPIError(writer, http.StatusBadRequest, "invalid capability path")
		return
	}
	hostID := strings.TrimSuffix(path, "/capabilities")
	hostID = strings.Trim(hostID, "/")
	if hostID == "" || strings.Contains(hostID, "/") {
		writeAPIError(writer, http.StatusBadRequest, "invalid host")
		return
	}
	host, err := s.services.Hosts.AuthorizeHost(hosts.User{ID: user.ID, Role: user.Role}, hostID)
	if err != nil {
		writeAPIError(writer, http.StatusForbidden, "host access denied")
		return
	}
	capabilities := defaultHostCapabilities(host)
	status, agentVersion, protocolVersion := "offline", "", ""
	if s.services.Agents != nil {
		if record, agentErr := s.services.Agents.ByHost(request.Context(), hostID); agentErr == nil {
			status, agentVersion, protocolVersion = record.Status, record.Version, "v4"
			if len(record.Identity.Capabilities) > 0 {
				capabilities = append([]string(nil), record.Identity.Capabilities...)
			}
		}
	}
	sort.Strings(capabilities)
	compatible := host.ConnectionMode != "agent" || agentVersion == "" || agentVersionCompatible(agentVersion)
	writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "hostId": hostID, "accessMode": normalizedAccessMode(host.ConnectionMode), "capabilities": uniqueStrings(capabilities), "agentStatus": status, "agentVersion": agentVersion, "protocolVersion": protocolVersion, "protocolCompatible": compatible, "minAgentVersion": runtimecontract.MinAgentVersion})
}

func defaultHostCapabilities(host hosts.Host) []string {
	if !strings.EqualFold(host.OS, "linux") && !strings.Contains(strings.ToLower(host.OS), "unix") {
		return []string{"monitoring", "terminal", "files", "software", "services", "processes", "network", "database", "website"}
	}
	return []string{"monitoring", "terminal", "files", "software", "services", "processes", "cron", "network", "docker", "database", "website"}
}

func normalizedAccessMode(mode string) string {
	if strings.EqualFold(strings.TrimSpace(mode), "agent") {
		return "agent"
	}
	return "direct"
}

func uniqueStrings(values []string) []string {
	seen := map[string]struct{}{}
	result := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	sort.Strings(result)
	return result
}

func agentVersionCompatible(value string) bool {
	value = strings.TrimSpace(strings.TrimPrefix(value, "v"))
	minimum := strings.TrimPrefix(runtimecontract.MinAgentVersion, "v")
	parse := func(input string) [3]int {
		var result [3]int
		parts := strings.Split(input, ".")
		for index := 0; index < len(parts) && index < len(result); index++ {
			result[index], _ = strconv.Atoi(parts[index])
		}
		return result
	}
	got, want := parse(value), parse(minimum)
	for index := range got {
		if got[index] != want[index] {
			return got[index] > want[index]
		}
	}
	return true
}

func validateFrontendManifest(filesystem fs.FS, meta runtimecontract.Metadata) bool {
	if filesystem == nil {
		return false
	}
	data, err := fs.ReadFile(filesystem, "frontend-manifest.json")
	if err != nil {
		return false
	}
	var manifest struct {
		FrontendVersion     string `json:"frontendVersion"`
		APIContractHash     string `json:"apiContractHash"`
		FeatureManifestHash string `json:"featureManifestHash"`
		AssetHash           string `json:"assetHash"`
		APIVersionHash      string `json:"apiVersionHash"`
		SchemaHash          string `json:"schemaHash"`
		PluginHash          string `json:"pluginHash"`
		V8ContractHash      string `json:"v8ContractHash"`
	}
	if json.Unmarshal(data, &manifest) != nil {
		return false
	}
	return manifest.FrontendVersion == meta.FrontendVersion && manifest.APIContractHash == meta.APIContractHash && manifest.FeatureManifestHash == meta.FeatureManifestHash && manifest.AssetHash == meta.FrontendHash && manifest.APIVersionHash == meta.APIVersionHash && manifest.SchemaHash == meta.SchemaHash && manifest.PluginHash == meta.PluginHash && manifest.V8ContractHash == meta.V8ContractHash
}

func (s *Server) runtimeEventsAPI(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writeAPIError(writer, http.StatusMethodNotAllowed, "runtime events are read-only")
		return
	}
	flusher, ok := writer.(http.Flusher)
	if !ok {
		writeAPIError(writer, http.StatusInternalServerError, "streaming is unavailable")
		return
	}
	writer.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	writer.Header().Set("Cache-Control", "no-cache, no-transform")
	writer.Header().Set("Connection", "keep-alive")
	writer.WriteHeader(http.StatusOK)
	channel, cancel := s.runtimeEvents.Subscribe()
	defer cancel()
	write := func(event runtimecontract.Event) bool {
		if _, err := fmt.Fprintf(writer, "event: %s\ndata: %s\n\n", event.Type, runtimecontract.EncodeEvent(event)); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}
	if !write(runtimecontract.Event{Type: runtimecontract.RuntimeEventKeepalive, Timestamp: time.Now().UTC().Format(time.RFC3339Nano), Meta: s.currentRuntimeMetadata()}) {
		return
	}
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-request.Context().Done():
			return
		case <-s.runtimeShutdown:
			return
		case event, open := <-channel:
			if !open || !write(event) {
				return
			}
		case <-ticker.C:
			if !write(runtimecontract.Event{Type: runtimecontract.RuntimeEventKeepalive, Timestamp: time.Now().UTC().Format(time.RFC3339Nano), Meta: s.currentRuntimeMetadata()}) {
				return
			}
		}
	}
}

// ShutdownRuntimeEvents closes long-lived browser streams before the process
// asks net/http to drain active connections. This keeps systemd upgrades from
// leaving EventSource with an incomplete chunked response.
func (s *Server) ShutdownRuntimeEvents() {
	if s == nil || s.runtimeShutdown == nil {
		return
	}
	if s.services.TaskCenter != nil {
		s.services.TaskCenter.Shutdown()
	}
	s.runtimeShutdownOnce.Do(func() { close(s.runtimeShutdown) })
}

// PublishRuntimeEvent is the integration seam used by authentication, Agent
// and Host-management services when state changes.  Tests and future callers
// can publish without coupling those services to HTTP/SSE details.
func (s *Server) PublishRuntimeEvent(eventType string) {
	s.publishRuntimeEvent(eventType, "")
}

// PublishHostRuntimeEvent publishes a host-scoped event. Consumers can update
// only the affected card/context instead of invalidating every host view.
func (s *Server) PublishHostRuntimeEvent(hostID, eventType string) {
	s.publishRuntimeEvent(eventType, strings.TrimSpace(hostID))
}

// StartAgentLivenessMonitor runs the backend-owned Agent liveness loop. It
// persists heartbeat expiry through the Agent repository and publishes one
// host.offline event per online -> offline transition. A subsequent heartbeat
// is handled by the normal Agent endpoint and publishes host.online when the
// repository reports that the host was previously offline.
func (s *Server) StartAgentLivenessMonitor(ctx context.Context, interval time.Duration) {
	if s == nil || s.services.Agents == nil {
		return
	}
	if interval <= 0 {
		interval = 5 * time.Second
	}
	check := func() {
		transitions, err := s.services.Agents.MarkOffline(ctx)
		if err != nil {
			return
		}
		for _, transition := range transitions {
			s.PublishHostRuntimeEvent(transition.HostID, runtimecontract.RuntimeEventHostOffline)
		}
	}
	go func() {
		check()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				check()
			}
		}
	}()
}

func (s *Server) publishRuntimeEvent(eventType, hostID string) {
	if s.runtimeEvents == nil {
		return
	}
	meta := s.currentRuntimeMetadata()
	event := runtimecontract.Event{Type: eventType, HostID: hostID, Timestamp: time.Now().UTC().Format(time.RFC3339Nano), Meta: meta}
	s.runtimeEvents.Publish(event)
	if canonical := canonicalRuntimeEvent(eventType); canonical != "" && canonical != eventType {
		s.runtimeEvents.Publish(runtimecontract.Event{Type: canonical, HostID: hostID, Timestamp: event.Timestamp, Meta: meta})
	}
}

func canonicalRuntimeEvent(eventType string) string {
	switch strings.TrimSpace(eventType) {
	case "runtime.version_changed", "version.changed":
		return runtimecontract.RuntimeEventVersionChanged
	case "contract.changed", "runtime.contract_changed":
		return runtimecontract.RuntimeEventContractChanged
	case "features.changed", "feature.changed", "runtime.feature_changed":
		return runtimecontract.RuntimeEventFeatureChanged
	case "permissions.changed", "permission.changed", "runtime.permission_changed":
		return runtimecontract.RuntimeEventPermissionChanged
	case "agent.changed", "runtime.agent_changed":
		return runtimecontract.RuntimeEventAgentChanged
	case "host.added", "runtime.host_added":
		return runtimecontract.RuntimeEventHostAdded
	case "host.updated", "runtime.host_updated":
		return runtimecontract.RuntimeEventHostUpdated
	case "host.removed", "runtime.host_removed":
		return runtimecontract.RuntimeEventHostRemoved
	case "host.online", "runtime.host_online":
		return runtimecontract.RuntimeEventHostOnline
	case "host.offline", "runtime.host_offline":
		return runtimecontract.RuntimeEventHostOffline
	case "host.metrics_changed", "runtime.host_metrics_changed":
		return runtimecontract.RuntimeEventHostMetricsChanged
	case "host.permission_changed", "runtime.host_permission_changed":
		return runtimecontract.RuntimeEventHostPermissionChanged
	default:
		return ""
	}
}
