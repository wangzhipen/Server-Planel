package remote

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type GatewayRequest struct {
	HostID   string `json:"hostId"`
	Protocol string `json:"protocol"`
	Width    int    `json:"width,omitempty"`
	Height   int    `json:"height,omitempty"`
}
type GatewaySession struct {
	ID        string    `json:"id"`
	Protocol  string    `json:"protocol"`
	Status    string    `json:"status"`
	ExpiresAt time.Time `json:"expiresAt,omitempty"`
}

// DesktopGateway isolates Guacamole/FreeRDP from Panel and Agent transport.
// Credentials are sent only in the Authorization header by the adapter and
// are never part of URLs, browser state or returned session metadata.
type DesktopGateway interface {
	Open(context.Context, GatewayRequest) (GatewaySession, error)
	Close(context.Context, string) error
}

type HTTPDesktopGateway struct {
	BaseURL           string
	Token             string
	Client            *http.Client
	AllowInsecureTest bool
}

func (g *HTTPDesktopGateway) validate() (*url.URL, error) {
	if g == nil || strings.TrimSpace(g.BaseURL) == "" || strings.TrimSpace(g.Token) == "" {
		return nil, errors.New("desktop gateway configuration is incomplete")
	}
	u, err := url.Parse(strings.TrimSpace(g.BaseURL))
	if err != nil || u.Host == "" || u.User != nil || u.Fragment != "" {
		return nil, errors.New("desktop gateway URL is invalid")
	}
	if u.Scheme != "https" && !(g.AllowInsecureTest && u.Scheme == "http") {
		return nil, errors.New("desktop gateway requires HTTPS")
	}
	return u, nil
}
func (g *HTTPDesktopGateway) Open(ctx context.Context, request GatewayRequest) (GatewaySession, error) {
	u, err := g.validate()
	if err != nil {
		return GatewaySession{}, err
	}
	if request.HostID == "" || (request.Protocol != "rdp" && request.Protocol != "vnc") {
		return GatewaySession{}, errors.New("desktop gateway request is invalid")
	}
	body, _ := json.Marshal(request)
	endpoint := strings.TrimRight(u.String(), "/") + "/v8/gateway/sessions"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return GatewaySession{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+g.Token)
	client := g.Client
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}}}
	}
	response, err := client.Do(req)
	if err != nil {
		return GatewaySession{}, WithNetworkCode(TCPFailed, err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return GatewaySession{}, fmt.Errorf("desktop gateway rejected: %s", response.Status)
	}
	var session GatewaySession
	if err := json.NewDecoder(response.Body).Decode(&session); err != nil {
		return GatewaySession{}, err
	}
	if session.ID == "" {
		return GatewaySession{}, errors.New("desktop gateway returned no session")
	}
	return session, nil
}
func (g *HTTPDesktopGateway) Close(ctx context.Context, id string) error {
	u, err := g.validate()
	if err != nil {
		return err
	}
	if id == "" {
		return errors.New("desktop gateway session id is required")
	}
	endpoint := strings.TrimRight(u.String(), "/") + "/v8/gateway/sessions/" + url.PathEscape(id)
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+g.Token)
	client := g.Client
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}}}
	}
	response, err := client.Do(req)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("desktop gateway close rejected: %s", response.Status)
	}
	return nil
}
