// Package agentclient implements the outbound-only HTTP client used by the Agent.
package agentclient

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
)

type Config struct {
	PanelURL     string   `json:"panelUrl"`
	AgentID      string   `json:"agentId"`
	HostID       string   `json:"hostId"`
	Credential   string   `json:"credential"`
	AgentVersion string   `json:"agentVersion"`
	AllowedRoots []string `json:"allowedRoots,omitempty"`
	// RelayEndpoints are ordered HTTPS/WSS endpoints. Relay credentials are
	// intentionally separate from Panel credentials at the protocol boundary;
	// deployments may inject them through the process environment or a secure
	// config provider without putting them in URLs.
	RelayEndpoints  []string `json:"relayEndpoints,omitempty"`
	RelayCredential string   `json:"relayCredential,omitempty"`
	// RelayOnly disables the direct Panel tunnel attempt. It is required for
	// hosts behind NAT when acceptance or production policy mandates that all
	// interactive traffic uses the Relay path.
	RelayOnly    bool     `json:"relayOnly,omitempty"`
	ProxyURL     string   `json:"proxyUrl,omitempty"`
	NoProxy      []string `json:"noProxy,omitempty"`
	TrustedCAPEM string   `json:"trustedCaPem,omitempty"`
	// Identity optionally pins the stable device identity used for relay
	// credential refresh. Production Agents leave it empty and collect the
	// local platform identity; isolated load Agents provide a unique identity
	// so reconnects cannot refresh another device's credential.
	Identity *protocol.Identity `json:"identity,omitempty"`
}

func (c Config) ValidateRegistered() error {
	if c.PanelURL == "" || c.AgentID == "" || c.HostID == "" || c.Credential == "" || c.AgentVersion == "" {
		return errors.New("agent configuration is incomplete")
	}
	u, err := url.Parse(c.PanelURL)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return errors.New("panel URL must use HTTP or HTTPS")
	}
	for _, endpoint := range c.RelayEndpoints {
		if _, err := remote.ValidateRelayEndpoint(endpoint); err != nil {
			return err
		}
	}
	return nil
}

func NewHTTPClient(c Config) (*http.Client, error) {
	transport, err := remote.NewHTTPTransport(remote.ProxyConfig{URL: c.ProxyURL, NoProxy: c.NoProxy, TrustedCAPEM: c.TrustedCAPEM})
	if err != nil {
		return nil, err
	}
	return &http.Client{Timeout: 20 * time.Second, Transport: transport}, nil
}

func Register(ctx context.Context, c Config, token string, identity protocol.Identity) (Config, error) {
	if strings.TrimSpace(token) == "" {
		return Config{}, errors.New("registration token is required")
	}
	if c.AgentID == "" {
		bytes := make([]byte, 18)
		if _, err := rand.Read(bytes); err != nil {
			return Config{}, err
		}
		c.AgentID = base64.RawURLEncoding.EncodeToString(bytes)
	}
	client, err := NewHTTPClient(c)
	if err != nil {
		return Config{}, err
	}
	payload := protocol.RegisterRequest{Envelope: envelope(c), RegistrationToken: token, Identity: identity}
	var response struct {
		Success         bool     `json:"success"`
		AgentID         string   `json:"agentId"`
		HostID          string   `json:"hostId"`
		Credential      string   `json:"credential"`
		RelayCredential string   `json:"relayCredential"`
		RelayEndpoints  []string `json:"relayEndpoints"`
		TrustedCAPEM    string   `json:"trustedCaPem"`
	}
	if err = request(ctx, client, c.PanelURL, "/agent/v8/register", "", payload, &response); err != nil {
		return Config{}, err
	}
	if !response.Success || response.AgentID == "" || response.HostID == "" || response.Credential == "" {
		return Config{}, errors.New("registration response is invalid")
	}
	c.AgentID, c.HostID = response.AgentID, response.HostID
	c.Credential = response.Credential
	if strings.TrimSpace(response.RelayCredential) != "" {
		c.RelayCredential = response.RelayCredential
		// The Panel names its Relay so the Agent has a fallback path without
		// hand-edited configuration; explicit local settings are kept.
		if len(c.RelayEndpoints) == 0 {
			c.RelayEndpoints = response.RelayEndpoints
		}
		c.TrustedCAPEM = MergePEM(c.TrustedCAPEM, response.TrustedCAPEM)
	}
	return c, nil
}

// HeartbeatAdvice is what the panel suggests in a heartbeat answer: an Agent
// still on plain HTTP is told the panel's HTTPS port and certificate.
type HeartbeatAdvice struct {
	HTTPSPort    int    `json:"httpsPort"`
	TrustedCAPEM string `json:"httpsCaPem"`
	AdviceMAC    string `json:"httpsAdviceMac"`
	TunnelOnline *bool  `json:"tunnelOnline,omitempty"`
}

// SignHTTPSAdvice computes an HMAC-SHA256 tag over the HTTPS migration
// parameters using the Agent's shared credential so a plain-HTTP MITM cannot
// inject an attacker CA certificate.
func SignHTTPSAdvice(credential, hostID, agentID string, httpsPort int, caPEM string) string {
	pemHash := sha256.Sum256([]byte(strings.TrimSpace(caPEM)))
	mac := hmac.New(sha256.New, []byte(strings.TrimSpace(credential)))
	fmt.Fprintf(mac, "https-migration\n%s\n%s\n%d\n%s", strings.TrimSpace(hostID), strings.TrimSpace(agentID), httpsPort, hex.EncodeToString(pemHash[:]))
	return hex.EncodeToString(mac.Sum(nil))
}

func Heartbeat(ctx context.Context, client *http.Client, c Config, identity protocol.Identity, tunnel ...protocol.TunnelReport) (HeartbeatAdvice, error) {
	var response struct {
		Success bool `json:"success"`
		HeartbeatAdvice
	}
	payload := protocol.HeartbeatRequest{Envelope: envelope(c), Identity: identity}
	if len(tunnel) > 0 {
		report := tunnel[0]
		if len(report.LastError) > 300 {
			report.LastError = report.LastError[:300]
		}
		payload.Tunnel = &report
	}
	if err := request(ctx, client, c.PanelURL, "/agent/v8/heartbeat", c.Credential, payload, &response); err != nil {
		return HeartbeatAdvice{}, err
	}
	if !response.Success {
		return HeartbeatAdvice{}, errors.New("heartbeat rejected")
	}
	return response.HeartbeatAdvice, nil
}

// MergePEM appends the certificates of extra that base does not hold yet;
// base is returned unchanged when there is nothing to add.
func MergePEM(base, extra string) string {
	trimmed, extra := strings.TrimSpace(base), strings.TrimSpace(extra)
	if extra == "" || strings.Contains(trimmed, extra) {
		return base
	}
	if trimmed == "" {
		return extra
	}
	return trimmed + "\n" + extra
}

// HTTPSMigration returns the configuration that reaches the panel over HTTPS
// on the advised port, or false when the Agent should stay as it is: already
// on HTTPS, talking to its own machine, or not advised.
func HTTPSMigration(c Config, advice HeartbeatAdvice) (Config, bool) {
	if advice.HTTPSPort <= 0 || advice.HTTPSPort > 65535 || strings.TrimSpace(advice.TrustedCAPEM) == "" {
		return c, false
	}
	if strings.TrimSpace(c.Credential) == "" || strings.TrimSpace(advice.AdviceMAC) == "" {
		return c, false
	}
	expectedMAC := SignHTTPSAdvice(c.Credential, c.HostID, c.AgentID, advice.HTTPSPort, advice.TrustedCAPEM)
	if !hmac.Equal([]byte(strings.ToLower(strings.TrimSpace(advice.AdviceMAC))), []byte(expectedMAC)) {
		return c, false
	}
	current, err := url.Parse(c.PanelURL)
	if err != nil || current.Scheme != "http" || current.Hostname() == "" {
		return c, false
	}
	if ip := net.ParseIP(current.Hostname()); (ip != nil && ip.IsLoopback()) || current.Hostname() == "localhost" {
		return c, false
	}
	next := c
	host := current.Hostname()
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	next.PanelURL = "https://" + host + ":" + strconv.Itoa(advice.HTTPSPort) + strings.TrimRight(current.Path, "/")
	next.TrustedCAPEM = MergePEM(c.TrustedCAPEM, advice.TrustedCAPEM)
	return next, true
}

// RefreshRelayCredential asks the Panel to re-register this Agent with the
// in-memory Relay after a Relay restart. The Panel credential remains the
// authentication root; the returned secret is scoped to Relay transport only.
func RefreshRelayCredential(ctx context.Context, client *http.Client, c Config, identity protocol.Identity) (string, error) {
	var response struct {
		Success         bool   `json:"success"`
		RelayCredential string `json:"relayCredential"`
	}
	if err := request(ctx, client, c.PanelURL, "/agent/v8/relay-credential", c.Credential, protocol.HeartbeatRequest{Envelope: envelope(c), Identity: identity}, &response); err != nil {
		return "", err
	}
	if !response.Success || strings.TrimSpace(response.RelayCredential) == "" {
		return "", errors.New("relay credential refresh response is invalid")
	}
	return strings.TrimSpace(response.RelayCredential), nil
}

func Metrics(ctx context.Context, client *http.Client, c Config, sample any) error {
	raw, err := json.Marshal(sample)
	if err != nil {
		return err
	}
	var response struct {
		Success bool `json:"success"`
	}
	if err = request(ctx, client, c.PanelURL, "/agent/v8/metrics", c.Credential, protocol.MetricsRequest{Envelope: envelope(c), Sample: raw}, &response); err != nil {
		return err
	}
	if !response.Success {
		return errors.New("metrics rejected")
	}
	return nil
}

// Inventory publishes one bounded Agent-owned snapshot. The panel stores the
// response as host_inventory; it never runs discovery commands on this path.
func Inventory(ctx context.Context, client *http.Client, c Config, items []protocol.InventoryItem) error {
	var response protocol.InventoryResponse
	if err := request(ctx, client, c.PanelURL, "/agent/v8/inventory", c.Credential, protocol.InventoryRequest{Envelope: envelope(c), Inventory: items}, &response); err != nil {
		return err
	}
	if !response.Success {
		if response.Error != "" {
			return errors.New(response.Error)
		}
		return errors.New("agent inventory rejected")
	}
	return nil
}

// Logs ships one batch of host events and source states (log audit LA1).
func Logs(ctx context.Context, client *http.Client, c Config, sources []protocol.LogSourceState, events []protocol.LogEvent) (map[string]int64, error) {
	var response protocol.LogsResponse
	if err := request(ctx, client, c.PanelURL, "/agent/v8/logs", c.Credential, protocol.LogsRequest{Envelope: envelope(c), Sources: sources, Events: events}, &response); err != nil {
		return nil, err
	}
	if !response.Success {
		if response.Error != "" {
			return nil, errors.New(response.Error)
		}
		return nil, errors.New("agent logs rejected")
	}
	return response.Accepted, nil
}

// OpsLogs ships operational log lines (log audit LA3) and returns what the
// panel stored and the sources it wants from now on.
func OpsLogs(ctx context.Context, client *http.Client, c Config, sources []protocol.LogSourceState, events []protocol.LogEvent) (map[string]int64, []protocol.OpsLogSource, error) {
	var response protocol.LogsResponse
	if err := request(ctx, client, c.PanelURL, "/agent/v8/oplogs", c.Credential, protocol.LogsRequest{Envelope: envelope(c), Sources: sources, Events: events}, &response); err != nil {
		return nil, nil, err
	}
	if !response.Success {
		if response.Error != "" {
			return nil, nil, errors.New(response.Error)
		}
		return nil, nil, errors.New("agent operational logs rejected")
	}
	return response.Accepted, response.Collect, nil
}

func envelope(c Config) protocol.Envelope {
	return protocol.Envelope{ProtocolVersion: protocol.Version, AgentVersion: c.AgentVersion, AgentID: c.AgentID, HostID: c.HostID, Timestamp: time.Now().UTC().Format(time.RFC3339Nano)}
}
func request(ctx context.Context, client *http.Client, base, path, credential string, payload, destination any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(base, "/")+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	if agentID := strings.TrimSpace(payloadAgentID(payload)); agentID != "" {
		request.Header.Set("X-V8-Agent-ID", agentID)
	}
	if credential != "" {
		request.Header.Set("Authorization", "Agent "+credential)
	}
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
		return fmt.Errorf("panel request rejected: %s", response.Status)
	}
	return json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(destination)
}

// payloadAgentID extracts the protocol envelope identity without coupling the
// transport helper to one concrete request type. The header is used solely
// for per-Agent rate-limit partitioning; the handler still validates the full
// envelope and credential before accepting the operation.
func payloadAgentID(payload any) string {
	switch value := payload.(type) {
	case protocol.RegisterRequest:
		return value.Envelope.AgentID
	case protocol.HeartbeatRequest:
		return value.AgentID
	case protocol.MetricsRequest:
		return value.AgentID
	case protocol.InventoryRequest:
		return value.Envelope.AgentID
	case protocol.LogsRequest:
		return value.Envelope.AgentID
	default:
		return ""
	}
}

// Blackbox sends one black box check-in (O2).
func Blackbox(ctx context.Context, client *http.Client, c Config, payload protocol.BlackboxRequest) (protocol.BlackboxResponse, error) {
	var response protocol.BlackboxResponse
	payload.Envelope = envelope(c)
	if err := request(ctx, client, c.PanelURL, "/agent/v8/blackbox", c.Credential, payload, &response); err != nil {
		return response, err
	}
	if !response.Success && response.Error != "" {
		return response, errors.New(response.Error)
	}
	return response, nil
}
