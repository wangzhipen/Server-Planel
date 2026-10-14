package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/feature"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	runtimecontract "github.com/dapenginfo/server-panel-v4/internal/runtimecontract"
	v8server "github.com/dapenginfo/server-panel-v4/internal/server"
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

// runtimeMetadataForRequest binds the public V8 network contract to the
// authenticated request. The Go listener stays HTTP-only; a trusted reverse
// proxy may advertise HTTPS, which maps browser sockets to WSS. Provider URLs
// are deliberately never included here.
func (s *Server) runtimeMetadataForRequest(request *http.Request) runtimecontract.Metadata {
	meta := s.currentRuntimeMetadata()
	meta.PanelScheme = "http"
	meta.WebsocketScheme = "ws"
	meta.APIBasePath = "/api/v8"
	if request == nil {
		return meta
	}
	if s.services.ProxyPolicy.IsHTTPS(request) {
		meta.PanelScheme = "https"
		meta.WebsocketScheme = "wss"
	}
	host := strings.TrimSpace(request.Host)
	// Host is request metadata, not an arbitrary URL. Reject delimiters and
	// userinfo so a malformed/proxied request cannot poison bootstrap links.
	if host == "" || strings.ContainsAny(host, "\r\n/@?#") {
		return meta
	}
	parsed, err := url.Parse(meta.PanelScheme + "://" + host)
	if err != nil || parsed.Host != host || parsed.User != nil || parsed.Path != "" {
		return meta
	}
	meta.PanelBaseURL = parsed.Scheme + "://" + parsed.Host
	meta.AgentEndpoint = meta.WebsocketScheme + "://" + parsed.Host + "/agent/v8/tunnel"
	return meta
}

func (s *Server) runtimeAPI(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writeAPIError(writer, http.StatusMethodNotAllowed, "runtime metadata is read-only")
		return
	}
	runtime := s.runtimeMetadataForRequest(request)
	manifest := runtime.Manifest()
	// Keep the nested Metadata response while exposing the flat manifest fields.
	// This gives V8 bootstrap code one canonical shape to validate.
	manifest["mcpContractHash"] = s.currentMCPContractHash()
	writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "runtime": runtime, "manifest": manifest, "version": manifest["version"], "commit": manifest["commit"], "buildTime": manifest["buildTime"], "apiContractHash": manifest["apiContractHash"], "frontendHash": manifest["frontendHash"], "featureManifestHash": manifest["featureManifestHash"], "mcpContractHash": manifest["mcpContractHash"], "providerCapabilityHash": manifest["providerCapabilityHash"], "apiVersionHash": manifest["apiVersionHash"], "schemaHash": manifest["schemaHash"], "pluginHash": manifest["pluginHash"], "v8ContractHash": manifest["v8ContractHash"], "schemaVersion": manifest["schemaVersion"], "agentProtocolVersion": manifest["agentProtocolVersion"], "featureManifest": manifest["featureManifest"], "panelScheme": manifest["panelScheme"], "panelBaseURL": manifest["panelBaseURL"], "apiBasePath": manifest["apiBasePath"], "websocketScheme": manifest["websocketScheme"], "agentEndpoint": manifest["agentEndpoint"]})
}

// moduleReadinessAPI exposes bounded readiness facts for the current
// principal. It deliberately returns reasons and capability names only; host
// command output, credentials and provider context are never included.
func (s *Server) moduleReadinessAPI(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writeAPIError(writer, http.StatusMethodNotAllowed, "module readiness is read-only")
		return
	}
	if s == nil || s.moduleReadiness == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "module readiness unavailable")
		return
	}
	principal, ok := v8server.PrincipalFromContext(request.Context())
	if !ok || strings.TrimSpace(principal.ID) == "" {
		writeAPIError(writer, http.StatusUnauthorized, "authentication required")
		return
	}
	hostID := strings.TrimSpace(request.Header.Get("X-V8-Host-ID"))
	if hostID == "" {
		hostID = strings.TrimSpace(request.URL.Query().Get("hostId"))
	}
	if hostID != "" && s.services.Hosts != nil {
		if _, err := s.services.Hosts.AuthorizeHost(hosts.User{ID: principal.ID, Role: principal.Role}, hostID); err != nil {
			writeAPIError(writer, http.StatusForbidden, "host access denied")
			return
		}
	}
	items := s.moduleReadiness.ForUser(request.Context(), principal.ID, principal.Role, hostID)
	writeHostJSON(writer, http.StatusOK, map[string]any{"success": true, "hostId": hostID, "modules": items})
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

// releaseAgentVersion matches this product line's release builds
// ("v1.1.0-<commit>-r<N>", optionally "+<fingerprint>"); they speak the
// current protocol, which every envelope checks anyway. The numeric minimum
// below is for the older 7.x numbering.
var releaseAgentVersion = regexp.MustCompile(`^v?\d+\.\d+\.\d+-[0-9a-f]{7,40}-r\d+(\+[0-9a-f]+)?$`)

func agentVersionCompatible(value string) bool {
	if releaseAgentVersion.MatchString(strings.TrimSpace(value)) {
		return true
	}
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
	principal, _ := v8server.PrincipalFromContext(request.Context())
	var channel <-chan runtimecontract.Event
	var cancel func()
	if principal.Role == "admin" || principal.ID == "" {
		channel, cancel = s.runtimeEvents.Subscribe()
	} else {
		channel, cancel = s.runtimeEvents.SubscribeFor(principal.ID)
	}
	defer cancel()
	network := s.runtimeMetadataForRequest(request)
	write := func(event runtimecontract.Event) bool {
		// Backend publishers do not have an HTTP request to derive transport
		// fields from. Bind those fields at the SSE boundary so every event keeps
		// the same explicit V8 network contract as the initial keepalive.
		event.Meta.PanelScheme = network.PanelScheme
		event.Meta.PanelBaseURL = network.PanelBaseURL
		event.Meta.APIBasePath = network.APIBasePath
		event.Meta.WebsocketScheme = network.WebsocketScheme
		event.Meta.AgentEndpoint = network.AgentEndpoint
		if principal.Role != "admin" && event.UserID == "" && event.HostID != "" && s.services.Hosts != nil {
			if _, err := s.services.Hosts.AuthorizeHost(hosts.User{ID: principal.ID, Role: principal.Role}, event.HostID); err != nil {
				return true
			}
		}
		if _, err := fmt.Fprintf(writer, "event: %s\ndata: %s\n\n", event.Type, runtimecontract.EncodeEvent(event)); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}
	if !write(runtimecontract.Event{Type: runtimecontract.RuntimeEventKeepalive, Timestamp: time.Now().UTC().Format(time.RFC3339Nano), Meta: s.runtimeMetadataForRequest(request)}) {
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
			if !write(runtimecontract.Event{Type: runtimecontract.RuntimeEventKeepalive, Timestamp: time.Now().UTC().Format(time.RFC3339Nano), Meta: s.runtimeMetadataForRequest(request)}) {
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
	s.publishRuntimeEventDetailed(runtimecontract.Event{Type: eventType})
}

// PublishHostRuntimeEvent publishes a host-scoped event. Consumers can update
// only the affected card/context instead of invalidating every host view.
func (s *Server) PublishHostRuntimeEvent(hostID, eventType string) {
	s.publishRuntimeEventDetailed(runtimecontract.Event{Type: eventType, HostID: strings.TrimSpace(hostID), Resource: "host"})
}

// PublishResourceEvent is the single backend-to-browser event seam for task,
// host and module changes. Callers provide identifiers only for resources they
// already authorized; the SSE stream never carries secrets or full records.
func (s *Server) PublishResourceEvent(eventType, resource, hostID, taskID, conversationID, requestID string, data map[string]any) {
	s.publishRuntimeEventDetailed(runtimecontract.Event{Type: eventType, Resource: strings.TrimSpace(resource), HostID: strings.TrimSpace(hostID), TaskID: strings.TrimSpace(taskID), ConversationID: strings.TrimSpace(conversationID), RequestID: strings.TrimSpace(requestID), Data: data})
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
			if s.services.HostConnections != nil {
				if record, lookupErr := s.services.Agents.ByHost(ctx, transition.HostID); lookupErr == nil {
					s.services.HostConnections.ObserveAgent(transition.HostID, record.AgentID, false, 0, errors.New("agent heartbeat expired"))
				}
			}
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
	s.publishRuntimeEventDetailed(runtimecontract.Event{Type: eventType, HostID: hostID})
}

func (s *Server) publishRuntimeEventDetailed(event runtimecontract.Event) {
	if s.runtimeEvents == nil {
		return
	}
	meta := s.currentRuntimeMetadata()
	event.Timestamp = time.Now().UTC().Format(time.RFC3339Nano)
	event.Meta = meta
	s.runtimeEvents.Publish(event)
	if canonical := canonicalRuntimeEvent(event.Type); canonical != "" && canonical != event.Type {
		event.Type = canonical
		s.runtimeEvents.Publish(event)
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
