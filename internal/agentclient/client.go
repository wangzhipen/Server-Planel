// Package agentclient implements the outbound-only HTTPS client used by the Linux Agent.
package agentclient

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

type Config struct {
	PanelURL          string   `json:"panelUrl"`
	AgentID           string   `json:"agentId"`
	HostID            string   `json:"hostId"`
	Credential        string   `json:"credential"`
	AgentVersion      string   `json:"agentVersion"`
	CAFile            string   `json:"caFile,omitempty"`
	SPKIPin           string   `json:"spkiPin,omitempty"`
	AllowInsecureHTTP bool     `json:"allowInsecureHTTP,omitempty"`
	AllowedRoots      []string `json:"allowedRoots,omitempty"`
}

func (c Config) ValidateRegistered() error {
	if c.PanelURL == "" || c.AgentID == "" || c.HostID == "" || c.Credential == "" || c.AgentVersion == "" {
		return errors.New("agent configuration is incomplete")
	}
	u, err := url.Parse(c.PanelURL)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return errors.New("panel URL must be HTTP or HTTPS")
	}
	if u.Scheme == "http" && !c.AllowInsecureHTTP {
		return errors.New("HTTP panel URL requires allowInsecureHTTP")
	}
	return nil
}

func NewHTTPClient(c Config) (*http.Client, error) {
	tlsConfig, err := TLSConfig(c)
	if err != nil {
		return nil, err
	}
	return &http.Client{Transport: &http.Transport{TLSClientConfig: tlsConfig}, Timeout: 20 * time.Second}, nil
}

// TLSConfig is shared by Agent HTTPS reporting and outbound WSS tunnels so
// certificate validation and optional SPKI pinning cannot drift.
func TLSConfig(c Config) (*tls.Config, error) {
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12}
	if c.CAFile != "" {
		pem, err := os.ReadFile(c.CAFile)
		if err != nil {
			return nil, fmt.Errorf("read CA file: %w", err)
		}
		pool, _ := x509.SystemCertPool()
		if pool == nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM(pem) {
			return nil, errors.New("CA file contains no certificates")
		}
		tlsConfig.RootCAs = pool
	}
	if c.SPKIPin != "" {
		want := strings.TrimPrefix(c.SPKIPin, "sha256:")
		tlsConfig.VerifyConnection = func(state tls.ConnectionState) error {
			if len(state.PeerCertificates) == 0 {
				return errors.New("panel supplied no certificate")
			}
			sum := sha256.Sum256(state.PeerCertificates[0].RawSubjectPublicKeyInfo)
			if base64.StdEncoding.EncodeToString(sum[:]) != want {
				return errors.New("panel TLS SPKI pin mismatch")
			}
			return nil
		}
	}
	return tlsConfig, nil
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
		Success    bool   `json:"success"`
		AgentID    string `json:"agentId"`
		HostID     string `json:"hostId"`
		Credential string `json:"credential"`
	}
	if err = request(ctx, client, c.PanelURL, "/agent/v4/register", "", payload, &response); err != nil {
		return Config{}, err
	}
	if !response.Success || response.AgentID == "" || response.HostID == "" || response.Credential == "" {
		return Config{}, errors.New("registration response is invalid")
	}
	c.AgentID, c.HostID = response.AgentID, response.HostID
	c.Credential = response.Credential
	return c, nil
}

func Heartbeat(ctx context.Context, client *http.Client, c Config, identity protocol.Identity) error {
	var response struct {
		Success bool `json:"success"`
	}
	if err := request(ctx, client, c.PanelURL, "/agent/v4/heartbeat", c.Credential, protocol.HeartbeatRequest{Envelope: envelope(c), Identity: identity}, &response); err != nil {
		return err
	}
	if !response.Success {
		return errors.New("heartbeat rejected")
	}
	return nil
}
func Metrics(ctx context.Context, client *http.Client, c Config, sample any) error {
	raw, err := json.Marshal(sample)
	if err != nil {
		return err
	}
	var response struct {
		Success bool `json:"success"`
	}
	if err = request(ctx, client, c.PanelURL, "/agent/v4/metrics", c.Credential, protocol.MetricsRequest{Envelope: envelope(c), Sample: raw}, &response); err != nil {
		return err
	}
	if !response.Success {
		return errors.New("metrics rejected")
	}
	return nil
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
