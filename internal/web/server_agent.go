package web

// Agent enrollment and the Agent-facing HTTP endpoints (register, heartbeat,
// metrics, inventory, relay credential) and the Windows installer.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/dapenginfo/server-panel-v4/internal/shellquote"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent"
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/agentclient"
	"github.com/dapenginfo/server-panel-v4/internal/agentsession"
	"github.com/dapenginfo/server-panel-v4/internal/apitoken"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/inventory"
	"github.com/dapenginfo/server-panel-v4/internal/logcenter"
	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
	"github.com/dapenginfo/server-panel-v4/internal/probe"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
	runtimecontract "github.com/dapenginfo/server-panel-v4/internal/runtimecontract"
)

func (s *Server) requestAgentInventory(ctx context.Context, user hosts.User, hostID string) ([]inventory.Item, error) {
	if s.services.AgentSessions == nil || s.services.AgentTunnel == nil {
		return nil, errors.New("agent tunnel unavailable")
	}
	session, err := s.services.AgentSessions.Open(ctx, user, hostID, agentsession.Inventory)
	if err != nil {
		return nil, err
	}
	defer s.services.AgentSessions.Close(session.ID)
	channel, err := s.services.AgentTunnel.Open(session)
	if err != nil {
		return nil, err
	}
	defer s.services.AgentTunnel.Close(session.ID)
	payload, _ := json.Marshal(protocol.InventoryCommand{Action: "collect"})
	if err = channel.Send(protocol.TunnelFrame{Type: "data", SessionID: session.ID, Purpose: string(agentsession.Inventory), Payload: payload}); err != nil {
		return nil, err
	}
	for {
		frame, receiveErr := channel.Receive(ctx)
		if receiveErr != nil {
			return nil, receiveErr
		}
		if frame.Type == "error" {
			return nil, errors.New(frame.Error)
		}
		if frame.Type != "data" {
			continue
		}
		var response protocol.InventoryResponse
		if err := json.Unmarshal(frame.Payload, &response); err != nil || !response.Success {
			if response.Error == "" {
				return nil, errors.New("agent inventory response is invalid")
			}
			return nil, errors.New(response.Error)
		}
		items := make([]inventory.Item, 0, len(response.Inventory))
		for _, item := range response.Inventory {
			items = append(items, inventory.Item{Category: item.Category, Key: item.Key, Value: item.Value})
		}
		return items, nil
	}
}

func (s *Server) persistInventory(ctx context.Context, hostID string, items []inventory.Item) error {
	previous, err := s.services.Inventory.List(ctx, hostID)
	if err != nil {
		return err
	}
	if err = s.services.Inventory.Replace(ctx, hostID, items); err != nil {
		return err
	}
	// Agents refresh their inventory every few seconds; only the first
	// discovery is an event worth keeping (refreshes were ~10k rows a day).
	if len(previous) > 0 {
		return nil
	}
	if s.services.Audit != nil {
		_ = s.services.Audit.Record(ctx, audit.Event{UserID: "agent", Username: "agent", Role: "agent", Action: "host.inventory.discover", HostID: hostID, Target: "source=agent", Outcome: "success", Message: "inventory discovered"})
	}
	if s.services.LogCenter != nil {
		_ = s.services.LogCenter.Record(ctx, logcenter.Entry{Source: "agent", Level: "info", HostID: hostID, Message: "agent inventory received"})
	}
	s.settleHostConfigBackup(ctx, hostID, items)
	return nil
}

// settleHostConfigBackup turns on (Linux) or removes (Windows) the system
// configuration backup the add-host form saved switched off, now that the
// host has said what it runs.
func (s *Server) settleHostConfigBackup(ctx context.Context, hostID string, items []inventory.Item) {
	if s.services.BackupCenter == nil {
		return
	}
	system := ""
	for _, item := range items {
		if item.Category == "system" && item.Key == "os" {
			system = item.Value
		}
	}
	did, err := s.services.BackupCenter.HostReported(ctx, hostID, system)
	if err != nil {
		log.Printf("host %s: configuration backup not settled: %v", hostID, err)
		return
	}
	if did != "" && s.services.Audit != nil {
		_ = s.services.Audit.Record(ctx, audit.Event{UserID: "agent", Username: "agent", Role: "agent", Action: "backup.policy.host_config", HostID: hostID, Target: did, Outcome: "success", Message: "system configuration backup " + did + " for " + system})
	}
}

// keepHostConfigBackupNames keeps each host's configuration backup named
// after the host as it is called now: once at start, then every interval,
// so a renamed host's policy follows within minutes.
func keepHostConfigBackupNames(ctx context.Context, services Services, every time.Duration) {
	sync := func() {
		if services.Hosts == nil || services.BackupCenter == nil {
			return
		}
		list, err := services.Hosts.ManagedHosts(hosts.User{ID: "system", Role: "admin"})
		if err != nil {
			return
		}
		for _, host := range list {
			if _, err := services.BackupCenter.SyncHostConfigName(ctx, host.ID, host.Name); err != nil {
				log.Printf("host %s: configuration backup name not updated: %v", host.ID, err)
			}
		}
	}
	sync()
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			sync()
		}
	}
}

// credentialAPI is intentionally write-only from the browser's perspective:
// secrets are encrypted by the server and only the public reference is
// returned. Host records store the reference, never the credential material.

func (s *Server) authenticateAgentAdmin(request *http.Request) (hosts.User, int, string) {
	if cookie, err := request.Cookie(sessionCookie); err == nil && s.services.Auth != nil {
		if user, authErr := s.services.Auth.CurrentUser(request.Context(), cookie.Value); authErr == nil {
			if user.Role != "admin" {
				return hosts.User{}, http.StatusForbidden, "admin access required"
			}
			return hosts.User{ID: user.ID, Role: user.Role}, http.StatusOK, ""
		}
	}
	if bearer := strings.TrimSpace(strings.TrimPrefix(request.Header.Get("Authorization"), "Bearer ")); strings.HasPrefix(bearer, apitoken.Prefix) && s.services.APITokens != nil && s.services.Auth != nil {
		token, err := s.services.APITokens.Verify(request.Context(), bearer)
		if err == nil {
			if token.ReadOnly {
				return hosts.User{}, http.StatusForbidden, "admin access required"
			}
			// A token limited to some hosts or modules reaches only
			// /api/v8 pages it can be checked against; these agent admin
			// routes are outside them.
			if len(token.Hosts) > 0 || len(token.Modules) > 0 {
				return hosts.User{}, http.StatusForbidden, "this API token is limited to some hosts or modules"
			}
			user, userErr := s.services.Auth.User(request.Context(), token.UserID)
			if userErr == nil {
				if user.Role != "admin" {
					return hosts.User{}, http.StatusForbidden, "admin access required"
				}
				return hosts.User{ID: user.ID, Role: user.Role}, http.StatusOK, ""
			}
		}
	}
	return hosts.User{}, http.StatusUnauthorized, "authentication required"
}

func (s *Server) agentRegistrationToken(writer http.ResponseWriter, request *http.Request, hostID string) {
	if request.Method != http.MethodPost || strings.Trim(hostID, "/") == "" {
		writer.WriteHeader(http.StatusNotFound)
		return
	}
	user, status, msg := s.authenticateAgentAdmin(request)
	if status != http.StatusOK {
		writeAPIError(writer, status, msg)
		return
	}
	host, err := s.services.Hosts.AuthorizeHost(user, strings.Trim(hostID, "/"))
	if err != nil || s.services.Agents == nil {
		writeAPIError(writer, http.StatusBadRequest, "agent host is unavailable")
		return
	}
	record, id, token, err := s.services.Agents.Issue(request.Context(), host, 15*time.Minute)
	if err != nil {
		writeAPIError(writer, http.StatusBadGateway, "could not issue registration token")
		return
	}
	_ = record
	writer.Header().Set("Cache-Control", "no-store")
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	network := s.runtimeMetadataForRequest(request)
	_ = json.NewEncoder(writer).Encode(map[string]any{"success": true, "agentId": id, "hostId": host.ID, "registrationToken": token, "expiresInSeconds": 900, "installCommand": s.windowsInstallCommand(request, token, host.ID, id), "linuxInstallCommand": s.linuxInstallCommand(request, token, host.ID, id), "panelScheme": network.PanelScheme, "panelBaseURL": network.PanelBaseURL, "websocketScheme": network.WebsocketScheme, "agentEndpoint": network.AgentEndpoint})
}

// agentEnrollmentToken issues a one-time capability without requiring a pre-created Host.
func (s *Server) agentEnrollmentToken(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost || s.services.Agents == nil {
		writer.WriteHeader(http.StatusNotFound)
		return
	}
	user, status, msg := s.authenticateAgentAdmin(request)
	if status != http.StatusOK {
		writeAPIError(writer, status, msg)
		return
	}
	token, enrollment, err := s.services.Agents.IssueEnrollment(request.Context(), user.ID, enrollmentTTL(request))
	if err != nil {
		writeAPIError(writer, http.StatusInternalServerError, "could not issue enrollment token")
		return
	}
	writer.Header().Set("Cache-Control", "no-store")
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	network := s.runtimeMetadataForRequest(request)
	_ = json.NewEncoder(writer).Encode(map[string]any{"success": true, "registrationToken": token, "expiresAt": enrollment.ExpiresAt, "installCommand": s.windowsInstallCommand(request, token, "", ""), "linuxInstallCommand": s.linuxInstallCommand(request, token, "", ""), "panelScheme": network.PanelScheme, "panelBaseURL": network.PanelBaseURL, "websocketScheme": network.WebsocketScheme, "agentEndpoint": network.AgentEndpoint})
}

// windowsInstallCommand is the PowerShell one-liner shown with a token. A
// host-bound token (re-registration) must be presented with its Host and
// Agent IDs; without them the panel treats it as a generic enrollment.
func (s *Server) windowsInstallCommand(request *http.Request, token, hostID, agentID string) string {
	network := s.runtimeMetadataForRequest(request)
	panelURL := network.PanelBaseURL
	if panelURL == "" {
		return ""
	}
	agentURI, agentSHA := strings.TrimSpace(os.Getenv("PANEL_V4_WINDOWS_AGENT_URI")), strings.TrimSpace(os.Getenv("PANEL_V4_WINDOWS_AGENT_SHA256"))
	if agentURI == "" && agentSHA == "" {
		// The release carries a Windows Agent built from the same commit.
		agentURI, agentSHA = panelURL+"/agent/windows/server-panel-agent.exe", artifactSHA256(filepath.Join(releaseRoot(), "server-panel-agent.exe"))
	}
	if !validArtifactURL(agentURI) || !validSHA256(agentSHA) {
		return ""
	}
	bootstrapURL := panelURL + "/agent/windows/bootstrap.ps1"
	ids := ""
	if hostID != "" {
		ids += " -HostId " + powerShellSingleQuote(hostID)
	}
	if agentID != "" {
		ids += " -AgentId " + powerShellSingleQuote(agentID)
	}
	// A self-signed HTTPS panel: Windows PowerShell 5.1 pins its certificate
	// for the download; PowerShell 7 ignores that callback, so it skips the
	// check and the bootstrap's SHA-256 below vouches for the file instead.
	// The bootstrap itself always runs in Windows PowerShell and pins again.
	pin, skip := "", ""
	if pem := s.selfSignedPanelPEM(panelURL); pem != "" {
		if thumbprint := certificateSHA1(pem); thumbprint != "" {
			pin = windowsCertPin(thumbprint)
			skip = " -SkipCertificateCheck"
			// The installer fetches the certificate itself over the pinned
			// connection, so the command carries the thumbprint only.
			ids += " -PanelCaThumbprint " + thumbprint
		}
	}
	verify := ""
	if digest := bootstrapSHA256(); digest != "" {
		verify = "if ((Get-FileHash -Algorithm SHA256 -LiteralPath $p).Hash -ne '" + digest + "') { throw 'The downloaded installer does not match this panel (SHA-256); check proxies between this machine and the panel.' }; "
	}
	// Run from an administrator PowerShell (5.1 or 7); -ExecutionPolicy
	// Bypass covers machines whose policy blocks downloaded scripts. The
	// administrator check comes first: a self-elevated window closes with
	// its errors when it fails.
	return "& { $ErrorActionPreference='Stop'; $ProgressPreference='SilentlyContinue'; " +
		"if (-not ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) { throw 'Open PowerShell as administrator (right-click, Run as administrator) and run this command again.' }; " +
		"[Net.ServicePointManager]::SecurityProtocol=[Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12; " +
		"$p=Join-Path $env:TEMP ('server-panel-agent-install-'+[guid]::NewGuid().ToString('N')+'.ps1'); $u=" + powerShellSingleQuote(bootstrapURL) + "; " +
		"$dp=[Net.WebRequest]::DefaultWebProxy; " +
		"try { if ($PSVersionTable.PSVersion.Major -ge 6) { try { Invoke-WebRequest -UseBasicParsing" + skip + " -Uri $u -OutFile $p } catch { Invoke-WebRequest -UseBasicParsing" + skip + " -NoProxy -Uri $u -OutFile $p } } else { " + pin + "try { Invoke-WebRequest -UseBasicParsing -Uri $u -OutFile $p } catch { [Net.WebRequest]::DefaultWebProxy=New-Object Net.WebProxy; Invoke-WebRequest -UseBasicParsing -Uri $u -OutFile $p } }; " + verify +
		"& powershell.exe -NoProfile -ExecutionPolicy Bypass -File $p -PanelUrl " + powerShellSingleQuote(panelURL) + " -AgentUri " + powerShellSingleQuote(agentURI) + " -AgentSha256 " + powerShellSingleQuote(agentSHA) + " -RegistrationToken " + powerShellSingleQuote(token) + ids + "; if ($LASTEXITCODE -ne 0) { throw ('Agent installer failed with exit code '+$LASTEXITCODE) } } " +
		"finally { Remove-Item -LiteralPath $p -Force -ErrorAction SilentlyContinue; if ($PSVersionTable.PSVersion.Major -lt 6) { [Net.ServicePointManager]::ServerCertificateValidationCallback=$null; [Net.WebRequest]::DefaultWebProxy=$dp } } }"
}

// windowsCertPinType checks the panel's certificate by its SHA-1 thumbprint.
// It is compiled C#, not a script block: .NET may validate on a thread with
// no PowerShell runspace, where a script block cannot run and the handshake
// then fails with "the underlying connection was closed".
const windowsCertPinType = "public static class ServerPanelCertPin { public static string Thumbprint; " +
	"static bool Check(object s, System.Security.Cryptography.X509Certificates.X509Certificate c, System.Security.Cryptography.X509Certificates.X509Chain ch, System.Net.Security.SslPolicyErrors e) { return c != null && string.Equals(c.GetCertHashString(), Thumbprint, System.StringComparison.OrdinalIgnoreCase); } " +
	"public static System.Net.Security.RemoteCertificateValidationCallback Callback { get { return Check; } } }"

// windowsCertPin pins Windows PowerShell 5.1's downloads to one certificate.
func windowsCertPin(thumbprint string) string {
	return "if (-not ('ServerPanelCertPin' -as [type])) { Add-Type -TypeDefinition '" + windowsCertPinType + "' }; " +
		"[ServerPanelCertPin]::Thumbprint='" + thumbprint + "'; [Net.ServicePointManager]::ServerCertificateValidationCallback=[ServerPanelCertPin]::Callback; "
}

// windowsBootstrapPath is the install-windows.ps1 the panel serves.
func windowsBootstrapPath() string {
	path := filepath.Join(releaseRoot(), "deploy", "agent", "install-windows.ps1")
	if _, err := os.Stat(path); err == nil {
		return path
	}
	return filepath.Join("deploy", "agent", "install-windows.ps1")
}

// bootstrapSHA256 is the upper-case digest Get-FileHash prints.
func bootstrapSHA256() string {
	return strings.ToUpper(artifactSHA256(windowsBootstrapPath()))
}

// windowsAgentArtifact serves the release's Windows Agent executable.
func (s *Server) windowsAgentArtifact(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet && request.Method != http.MethodHead {
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	path := filepath.Join(releaseRoot(), "server-panel-agent.exe")
	if _, err := os.Stat(path); err != nil {
		writeAPIError(writer, http.StatusNotFound, "the Windows Agent is not part of this release")
		return
	}
	writer.Header().Set("Content-Type", "application/octet-stream")
	writer.Header().Set("Cache-Control", "no-store")
	if digest := artifactSHA256(path); digest != "" {
		writer.Header().Set("X-Checksum-Sha256", digest)
	}
	http.ServeFile(writer, request, path)
}

var powerShellSingleQuote = shellquote.PowerShell

func validArtifactURL(raw string) bool {
	value, err := url.Parse(raw)
	return err == nil && (value.Scheme == "http" || value.Scheme == "https") && value.Host != "" && value.User == nil && value.Fragment == ""
}

func validSHA256(value string) bool {
	if len(value) != 64 {
		return false
	}
	for _, character := range value {
		if !(character >= '0' && character <= '9') && !(character >= 'a' && character <= 'f') && !(character >= 'A' && character <= 'F') {
			return false
		}
	}
	return true
}

func (s *Server) windowsBootstrapScript(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	body, err := os.ReadFile(windowsBootstrapPath())
	if err != nil {
		writeAPIError(writer, http.StatusNotFound, "Windows bootstrap is unavailable")
		return
	}
	writer.Header().Set("Content-Type", "text/plain; charset=utf-8")
	writer.Header().Set("Cache-Control", "no-store")
	_, _ = writer.Write(body)
}

func decodeAgentRequest(writer http.ResponseWriter, request *http.Request, destination any) bool {
	request.Body = http.MaxBytesReader(writer, request.Body, 1<<20)
	if request.Header.Get("Content-Type") != "" && !strings.Contains(request.Header.Get("Content-Type"), "application/json") {
		writeAPIError(writer, http.StatusUnsupportedMediaType, "JSON is required")
		return false
	}
	if json.NewDecoder(request.Body).Decode(destination) != nil {
		writeAPIError(writer, http.StatusBadRequest, "invalid agent payload")
		return false
	}
	return true
}

func validEnvelope(value protocol.Envelope) bool {
	if value.ProtocolVersion != protocol.Version || value.AgentID == "" || value.HostID == "" || value.AgentVersion == "" || value.Timestamp == "" {
		return false
	}
	_, err := time.Parse(time.RFC3339Nano, value.Timestamp)
	return err == nil
}

func validEnrollmentEnvelope(value protocol.Envelope) bool {
	if value.ProtocolVersion != protocol.Version || value.AgentID == "" || value.AgentVersion == "" || value.HostID != "" || value.Timestamp == "" {
		return false
	}
	_, err := time.Parse(time.RFC3339Nano, value.Timestamp)
	return err == nil
}

func observedRemoteAddress(request *http.Request) string {
	host, _, err := net.SplitHostPort(request.RemoteAddr)
	if err == nil {
		return host
	}
	return strings.TrimSpace(request.RemoteAddr)
}

func agentCredential(request *http.Request) string {
	value := request.Header.Get("Authorization")
	if !strings.HasPrefix(value, "Agent ") {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(value, "Agent "))
}

func (s *Server) agentRegister(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost || s.services.Agents == nil {
		writer.WriteHeader(http.StatusNotFound)
		return
	}
	var payload protocol.RegisterRequest
	if !decodeAgentRequest(writer, request, &payload) {
		return
	}
	if !validEnvelope(payload.Envelope) && !validEnrollmentEnvelope(payload.Envelope) {
		writeAPIError(writer, http.StatusBadRequest, "invalid registration envelope")
		return
	}
	if s.services.Database != nil {
		// Drill machines take no seat (design V): they are left out of the
		// count, and the one a running drill is making may go over it.
		if agentCount, countErr := s.licensedAgents(request.Context()); countErr == nil {
			if licenseErr := s.validateLicenseCapacity(request.Context(), agentCount+1, 0); licenseErr != nil && !drillHosts.takeSeat() {
				writeAPIError(writer, http.StatusForbidden, "license agent limit exceeded")
				return
			}
		}
	}
	if payload.HostID == "" {
		result, host, err := s.services.Agents.RegisterEnrollment(request.Context(), payload, s.services.ProxyPolicy.ClientAddress(request))
		if err != nil {
			writeAPIError(writer, http.StatusUnauthorized, "agent enrollment rejected")
			return
		}
		relayCredential, relayErr := s.registerRelayAgent(request.Context(), result, payload.Identity)
		if relayErr != nil {
			writeAPIError(writer, http.StatusBadGateway, "relay registration failed")
			return
		}
		writer.Header().Set("Cache-Control", "no-store")
		writer.Header().Set("Content-Type", "application/json; charset=utf-8")
		response := map[string]any{"success": true, "agentId": result.AgentID, "hostId": result.HostID, "credential": result.Credential, "host": map[string]any{"name": host.Name, "address": host.Address, "connectionMode": "agent"}}
		if relayCredential != "" {
			s.addRelayEnrollment(response, relayCredential)
		}
		_ = json.NewEncoder(writer).Encode(response)
		return
	}
	host, err := s.services.Hosts.AuthorizeHost(hosts.User{ID: "agent", Role: "admin"}, payload.HostID)
	if err != nil {
		writeAPIError(writer, http.StatusForbidden, "agent host is unavailable")
		return
	}
	result, err := s.services.Agents.Register(request.Context(), payload, host)
	if err != nil {
		writeAPIError(writer, http.StatusUnauthorized, "agent registration rejected")
		return
	}
	relayCredential, relayErr := s.registerRelayAgent(request.Context(), result, payload.Identity)
	if relayErr != nil {
		writeAPIError(writer, http.StatusBadGateway, "relay registration failed")
		return
	}
	writer.Header().Set("Cache-Control", "no-store")
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	response := map[string]any{"success": true, "agentId": result.AgentID, "hostId": result.HostID, "credential": result.Credential}
	if relayCredential != "" {
		s.addRelayEnrollment(response, relayCredential)
	}
	_ = json.NewEncoder(writer).Encode(response)
}

func (s *Server) registerRelayAgent(ctx context.Context, result protocol.RegisterResponse, identity protocol.Identity) (string, error) {
	if s == nil || strings.TrimSpace(s.services.RelayRegisterURL) == "" || strings.TrimSpace(s.services.RelayPanelCredential) == "" || result.AgentID == "" || result.HostID == "" || identity.MachineID == "" {
		if s != nil && (strings.TrimSpace(s.services.RelayRegisterURL) != "" || strings.TrimSpace(s.services.RelayPanelCredential) != "") {
			return "", errors.New("relay registration configuration is incomplete")
		}
		return "", nil
	}
	body, err := json.Marshal(map[string]string{"agentId": result.AgentID, "hostId": result.HostID, "machineId": identity.MachineID})
	if err != nil {
		return "", err
	}
	relayEndpoint, err := remote.ValidateRelayEndpoint(strings.TrimSpace(s.services.RelayRegisterURL))
	if err != nil {
		return "", err
	}
	// Registration is an HTTPS request even when the same Relay endpoint is
	// advertised as WSS for tunnel upgrades.
	relayEndpoint.Scheme = "https"
	relayEndpoint.Path = strings.TrimRight(relayEndpoint.Path, "/") + "/relay/v8/agent/register"
	relayEndpoint.RawQuery = ""
	relayEndpoint.Fragment = ""
	return s.requestRelayRegistration(ctx, relayEndpoint.String(), body, true)
}

func (s *Server) requestRelayRegistration(ctx context.Context, endpoint string, body []byte, allowRebind bool) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+s.services.RelayPanelCredential)
	req.Header.Set("X-V8-Actor", "panel")
	req.Header.Set("X-V8-Audience", "relay-panel")
	req.Header.Set("X-V8-Scope", "tunnel:panel")
	transport, err := remote.NewHTTPTransport(remote.ProxyConfig{TrustedCAPEM: s.services.RelayTrustedCAPEM})
	if err != nil {
		return "", err
	}
	client := &http.Client{Timeout: 15 * time.Second, Transport: transport}
	response, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusConflict && allowRebind && s.services.Hosts != nil {
		var conflict struct {
			Error   string `json:"error"`
			AgentID string `json:"previousAgentId"`
			HostID  string `json:"previousHostId"`
		}
		if json.NewDecoder(io.LimitReader(response.Body, 4096)).Decode(&conflict) == nil && conflict.Error == "DUPLICATE_DEVICE_IDENTITY" && conflict.AgentID != "" && conflict.HostID != "" {
			// An offline or disabled host is still owned. Only deletion permits
			// moving this physical machine's relay registration to a new host.
			managed, lookupErr := s.services.Hosts.ManagedHosts(hosts.User{ID: "agent", Role: "admin"})
			exists := false
			for _, host := range managed {
				if host.ID == conflict.HostID {
					exists = true
					break
				}
			}
			if lookupErr == nil && !exists {
				var payload map[string]string
				if json.Unmarshal(body, &payload) != nil {
					return "", errors.New("invalid relay registration payload")
				}
				payload["previousAgentId"], payload["previousHostId"] = conflict.AgentID, conflict.HostID
				next, marshalErr := json.Marshal(payload)
				if marshalErr != nil {
					return "", marshalErr
				}
				return s.requestRelayRegistration(ctx, endpoint, next, false)
			}
		}
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return "", fmt.Errorf("relay registration rejected: %s", response.Status)
	}
	var decoded struct {
		RelayCredential string `json:"relayCredential"`
	}
	if json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&decoded) != nil {
		return "", errors.New("relay registration response is invalid")
	}
	if strings.TrimSpace(decoded.RelayCredential) == "" {
		return "", errors.New("relay registration returned no credential")
	}
	return strings.TrimSpace(decoded.RelayCredential), nil
}

func (s *Server) authenticatedAgent(request *http.Request, envelope protocol.Envelope) (hosts.Host, bool) {
	host, _, ok := s.authenticatedAgentRecord(request, envelope)
	return host, ok
}

func (s *Server) authenticatedAgentRecord(request *http.Request, envelope protocol.Envelope) (hosts.Host, agent.Record, bool) {
	if !validEnvelope(envelope) || s.services.Agents == nil {
		return hosts.Host{}, agent.Record{}, false
	}
	record, err := s.services.Agents.Authenticate(request.Context(), envelope.AgentID, agentCredential(request), envelope.HostID)
	if err != nil || record.HostID != envelope.HostID {
		return hosts.Host{}, agent.Record{}, false
	}
	host, err := s.services.Hosts.AuthorizeHost(hosts.User{ID: "agent", Role: "admin"}, envelope.HostID)
	if err != nil || host.ConnectionMode != "agent" || !host.Enabled {
		return hosts.Host{}, agent.Record{}, false
	}
	return host, record, true
}

func hasAgentCapability(capabilities []string, wanted string) bool {
	for _, capability := range capabilities {
		if strings.EqualFold(strings.TrimSpace(capability), wanted) {
			return true
		}
	}
	return false
}

func (s *Server) agentHeartbeat(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var payload protocol.HeartbeatRequest
	if !decodeAgentRequest(writer, request, &payload) {
		return
	}
	if !validEnvelope(payload.Envelope) {
		writeAPIError(writer, http.StatusBadRequest, "invalid heartbeat envelope")
		return
	}
	if _, ok := s.authenticatedAgent(request, payload.Envelope); !ok {
		writeAPIError(writer, http.StatusUnauthorized, "agent credential rejected")
		return
	}
	previousStatus := ""
	if previous, readErr := s.services.Agents.ByHost(request.Context(), payload.HostID); readErr == nil {
		previousStatus = previous.Status
	}
	record, err := s.services.Agents.Heartbeat(request.Context(), payload)
	if err != nil {
		writeAPIError(writer, http.StatusBadGateway, "heartbeat failed")
		return
	}
	if payload.Tunnel != nil {
		rememberTunnelReport(payload.HostID, payload.Tunnel.Status, payload.Tunnel.LastError, time.Now())
	}
	// The probe map places hosts behind NAT where their heartbeats come from.
	clientAddress := s.services.ProxyPolicy.ClientAddress(request)
	probe.ObserveNodeAddress(payload.HostID, clientAddress)
	secure := s.services.ProxyPolicy.IsHTTPS(request)
	if ip := net.ParseIP(clientAddress); ip != nil && ip.IsLoopback() {
		secure = true // the panel's own server
	}
	if s.services.AgentTransports != nil {
		s.services.AgentTransports.Observe(payload.HostID, secure)
	}
	if s.services.HostConnections != nil {
		s.services.HostConnections.ObserveAgent(payload.HostID, payload.AgentID, true, 0, nil)
	}
	if s.services.Alerts != nil {
		// A successful authenticated heartbeat is the authoritative recovery
		// signal for Agent-offline rules; no browser timer is involved.
		_ = s.services.Alerts.EvaluateAvailability(request.Context(), hosts.User{ID: "agent", Role: "admin"}, payload.HostID, "agent_offline", true)
	}
	s.PublishRuntimeEvent("agent.changed")
	if previousStatus != "online" {
		s.PublishHostRuntimeEvent(payload.HostID, runtimecontract.RuntimeEventHostOnline)
	}
	tunnelOnline := s.services.AgentTunnel != nil && s.services.AgentTunnel.Online(payload.AgentID)
	answer := map[string]any{"success": true, "status": record.Status, "agentVersion": record.Version, "protocolVersion": protocol.Version, "protocolCompatible": agentVersionCompatible(record.Version), "tunnelOnline": tunnelOnline}
	// An Agent on plain HTTP is told where the HTTPS panel is and which
	// certificate it presents; current Agents verify it and switch.
	if !secure && s.services.PanelTLS != nil {
		// The certificate served at the address this Agent already uses.
		pemText, _ := s.services.PanelTLS.PinFor(s.services.PanelTLS.HTTPSURL(request.Host))
		answer["httpsPort"], answer["httpsCaPem"] = s.services.PanelTLS.Port, pemText
		if token := strings.TrimSpace(strings.TrimPrefix(request.Header.Get("Authorization"), "Agent ")); token != "" && pemText != "" {
			answer["httpsAdviceMac"] = agentclient.SignHTTPSAdvice(token, payload.HostID, payload.AgentID, s.services.PanelTLS.Port, pemText)
		}
	}
	_ = json.NewEncoder(writer).Encode(answer)
}

// agentRelayCredential lets an already authenticated Agent recover a volatile
// Relay credential after the Relay process restarts. Relay registration is
// intentionally in-memory, so the Agent must be able to refresh this
// transport-only secret without consuming a new enrollment token or changing
// its durable Panel credential/identity.
func (s *Server) agentRelayCredential(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var payload protocol.HeartbeatRequest
	if !decodeAgentRequest(writer, request, &payload) {
		return
	}
	if !validEnvelope(payload.Envelope) {
		writeAPIError(writer, http.StatusBadRequest, "invalid relay credential envelope")
		return
	}
	host, record, ok := s.authenticatedAgentRecord(request, payload.Envelope)
	if !ok {
		writeAPIError(writer, http.StatusUnauthorized, "agent credential rejected")
		return
	}
	credential, err := s.registerRelayAgent(request.Context(), protocol.RegisterResponse{AgentID: record.AgentID, HostID: host.ID}, payload.Identity)
	if err != nil {
		writeAPIError(writer, http.StatusBadGateway, "relay credential refresh failed")
		return
	}
	if strings.TrimSpace(credential) == "" {
		writeAPIError(writer, http.StatusServiceUnavailable, "relay is not configured")
		return
	}
	writer.Header().Set("Cache-Control", "no-store")
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(writer).Encode(map[string]any{"success": true, "relayCredential": credential, "agentId": record.AgentID, "hostId": host.ID})
}

func (s *Server) agentMetrics(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		writer.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var payload protocol.MetricsRequest
	if !decodeAgentRequest(writer, request, &payload) {
		return
	}
	if !validEnvelope(payload.Envelope) {
		writeAPIError(writer, http.StatusBadRequest, "invalid metrics envelope")
		return
	}
	if _, ok := s.authenticatedAgent(request, payload.Envelope); !ok {
		writeAPIError(writer, http.StatusUnauthorized, "agent credential rejected")
		return
	}
	var normalizedSample monitoring.Sample
	if err := json.Unmarshal(payload.Sample, &normalizedSample); err != nil {
		writeAPIError(writer, http.StatusBadRequest, "metrics sample is invalid")
		return
	}
	if err := monitoring.ValidateSample(normalizedSample); err != nil {
		writeAPIError(writer, http.StatusBadRequest, "metrics sample is invalid")
		return
	}
	hostName := ""
	if s.services.Hosts != nil {
		if host, hostErr := s.services.Hosts.AuthorizeHost(hosts.User{ID: "agent", Role: "admin"}, payload.HostID); hostErr == nil {
			hostName = host.Name
		}
	}
	changed := false
	if skew, ok := agentClockSkew(payload.Timestamp, time.Now()); ok {
		agentClocks.observe(s.services.AlertHub, payload.HostID, hostName, skew)
		if corrected := correctedSampleTime(normalizedSample.CapturedAt, skew); !corrected.Equal(normalizedSample.CapturedAt) {
			normalizedSample.CapturedAt, changed = corrected, true
		}
	}
	agentClocks.observeSync(s.services.AlertHub, payload.HostID, hostName, normalizedSample.ClockSynced, time.Now())
	if len(normalizedSample.FailedServices) > 0 {
		kept := monitoring.HostFailedServices(normalizedSample.FailedServices, ignoredFailures.of(request.Context(), s.services.Settings, payload.HostID))
		if len(kept) != len(normalizedSample.FailedServices) {
			normalizedSample.FailedServices, changed = kept, true
		}
	}
	previousStatus := ""
	if previous, readErr := s.services.Agents.ByHost(request.Context(), payload.HostID); readErr == nil {
		previousStatus = previous.Status
		// Agents that send only counters (Windows up to r426) get their
		// network and disk rates from the previous sample, like Linux reports them.
		var earlier monitoring.Sample
		if len(previous.LatestSample) > 0 && json.Unmarshal(previous.LatestSample, &earlier) == nil {
			before, _ := json.Marshal(normalizedSample.Network)
			beforeDisk, _ := json.Marshal(normalizedSample.DiskIO)
			monitoring.FillMissingRates(&earlier, &normalizedSample)
			after, _ := json.Marshal(normalizedSample.Network)
			afterDisk, _ := json.Marshal(normalizedSample.DiskIO)
			if string(before) != string(after) || string(beforeDisk) != string(afterDisk) {
				changed = true
			}
		}
	}
	if changed {
		if raw, marshalErr := json.Marshal(normalizedSample); marshalErr == nil {
			payload.Sample = raw
		}
	}
	record, err := s.services.Agents.SaveMetrics(request.Context(), payload)
	if err != nil {
		writeAPIError(writer, http.StatusBadGateway, "metrics failed")
		return
	}
	// The Agent payload is the V8 telemetry ingress. Normalize it into the
	// bounded Prometheus registry after durable Agent liveness is updated;
	// monitoring_samples remains migration-only and is never written here.
	if s.services.Metrics != nil {
		normalizedSample.Source = "agent"
		normalizedSample.ConnectionStatus = record.Status
		if ingestErr := s.services.Metrics.RecordSample(payload.HostID, hostName, normalizedSample); ingestErr != nil {
			writeAPIError(writer, http.StatusBadGateway, "metrics normalization failed")
			return
		}
	}
	if s.services.HostConnections != nil {
		s.services.HostConnections.ObserveAgent(payload.HostID, payload.AgentID, true, 0, nil)
	}
	s.PublishRuntimeEvent("agent.changed")
	s.PublishHostRuntimeEvent(payload.HostID, runtimecontract.RuntimeEventHostMetricsChanged)
	if previousStatus != "online" {
		s.PublishHostRuntimeEvent(payload.HostID, runtimecontract.RuntimeEventHostOnline)
	}
	_ = json.NewEncoder(writer).Encode(map[string]any{"success": true, "status": record.Status, "agentVersion": record.Version, "protocolVersion": protocol.Version, "protocolCompatible": agentVersionCompatible(record.Version)})
}

func (s *Server) agentInventory(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost || s.services.Inventory == nil {
		writeAPIError(writer, http.StatusServiceUnavailable, "host inventory unavailable")
		return
	}
	var payload protocol.InventoryRequest
	if !decodeAgentRequest(writer, request, &payload) {
		return
	}
	if !validEnvelope(payload.Envelope) {
		writeAPIError(writer, http.StatusBadRequest, "invalid inventory envelope")
		return
	}
	if _, record, ok := s.authenticatedAgentRecord(request, payload.Envelope); !ok {
		writeAPIError(writer, http.StatusUnauthorized, "agent credential rejected")
		return
	} else if !hasAgentCapability(record.Identity.Capabilities, "inventory") {
		writeAPIError(writer, http.StatusForbidden, "agent inventory capability is not registered")
		return
	}
	items := make([]inventory.Item, 0, len(payload.Inventory))
	for _, item := range payload.Inventory {
		items = append(items, inventory.Item{Category: item.Category, Key: item.Key, Value: item.Value})
	}
	if err := s.persistInventory(request.Context(), payload.HostID, items); err != nil {
		writeAPIError(writer, http.StatusBadRequest, "agent inventory is invalid")
		return
	}
	s.PublishRuntimeEvent("host.capabilities_changed")
	_ = json.NewEncoder(writer).Encode(protocol.InventoryResponse{Success: true, Accepted: len(items)})
}

// addRelayEnrollment tells a newly registered Agent which Relay to fall back
// to and which CA signs it, alongside its Relay-only credential.
func (s *Server) addRelayEnrollment(response map[string]any, relayCredential string) {
	response["relayCredential"] = relayCredential
	if endpoints := splitList(os.Getenv("PANEL_V8_RELAY_ENDPOINTS")); len(endpoints) > 0 {
		response["relayEndpoints"] = endpoints
	}
	if pem := strings.TrimSpace(s.services.RelayTrustedCAPEM); pem != "" {
		response["trustedCaPem"] = s.services.RelayTrustedCAPEM
	}
}

// enrollmentTTL is how long a one-time enrollment token stays valid: 15
// minutes, or up to 4 hours when asked ({"ttlMinutes": n}). The client's VM
// lab asks for longer because a new machine may first download its image
// and boot before its first-boot script uses the token.
func enrollmentTTL(request *http.Request) time.Duration {
	var body struct {
		TTLMinutes int `json:"ttlMinutes"`
	}
	if request.Body != nil {
		_ = json.NewDecoder(io.LimitReader(request.Body, 4096)).Decode(&body)
	}
	switch {
	case body.TTLMinutes <= 15:
		return 15 * time.Minute
	case body.TTLMinutes >= 240:
		return 240 * time.Minute
	default:
		return time.Duration(body.TTLMinutes) * time.Minute
	}
}
