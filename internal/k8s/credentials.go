package k8s

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// Credential lifetimes (design §3.4): the cluster CA, the API server's
// serving certificate and the panel account's token are read once an hour;
// the panel reminds 30 and 7 days before one expires, and renews its own
// token every tokenRotation.
const (
	credentialCheckEvery = time.Hour
	tokenRotation        = 90 * 24 * time.Hour
	tokenLabel           = "server-panel.io/token"
)

// ServerCertificate reads the API server's certificate with a TLS
// handshake over the cluster's pinned dialer.
func (c *Client) ServerCertificate(ctx context.Context) (*x509.Certificate, error) {
	port := c.server.Port()
	if port == "" {
		port = "443"
	}
	conn, err := c.dial(ctx, "tcp", net.JoinHostPort(c.server.Hostname(), port))
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	config := c.tls.Clone()
	config.ServerName = c.server.Hostname()
	config.NextProtos = nil
	session := tls.Client(conn, config)
	if err := session.HandshakeContext(ctx); err != nil {
		return nil, err
	}
	certificates := session.ConnectionState().PeerCertificates
	if len(certificates) == 0 {
		return nil, errors.New("the API server sent no certificate")
	}
	return certificates[0], nil
}

// caExpiry is when the first certificate of a PEM bundle expires.
func caExpiry(bundle string) time.Time {
	var soonest time.Time
	rest := []byte(bundle)
	for {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			return soonest
		}
		if certificate, err := x509.ParseCertificate(block.Bytes); err == nil && (soonest.IsZero() || certificate.NotAfter.Before(soonest)) {
			soonest = certificate.NotAfter
		}
	}
}

// tokenExpiry reads a service account token's "exp" (zero for the
// non-expiring tokens of service-account-token Secrets).
func tokenExpiry(token string) time.Time {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return time.Time{}
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return time.Time{}
	}
	var claims struct {
		Exp int64 `json:"exp"`
	}
	if json.Unmarshal(payload, &claims) != nil || claims.Exp == 0 {
		return time.Time{}
	}
	return time.Unix(claims.Exp, 0)
}

func (c Cluster) tokenSecret() string {
	return nonEmpty(c.TokenSecret, TokenSecret)
}

// checkCredentials refreshes a cluster's credential lifetimes (hourly) and
// renews the panel's token when it is due. It reports whether the cluster
// record changed.
func (s *Service) checkCredentials(ctx context.Context, cluster *Cluster, client *Client) bool {
	if time.Since(cluster.CredentialsCheckedAt) < credentialCheckEvery {
		return false
	}
	cluster.CredentialsCheckedAt = s.now()
	cluster.CAExpires = caExpiry(cluster.CA)
	checkCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if certificate, err := client.ServerCertificate(checkCtx); err == nil {
		cluster.ServerCertExpires = certificate.NotAfter
	}
	if _, sealed, err := s.Store.Get(ctx, cluster.ID); err == nil {
		if token, err := s.open(sealed); err == nil {
			cluster.TokenExpires = tokenExpiry(token)
		}
	}
	if cluster.TokenIssued.IsZero() {
		secrets, _ := LookupResource("secrets")
		var secret map[string]any
		if client.Do(checkCtx, Request{Path: secrets.Path(SystemNamespace, cluster.tokenSecret())}, &secret) == nil {
			cluster.TokenIssued, _ = time.Parse(time.RFC3339, str(secret, "metadata", "creationTimestamp"))
		}
	}
	due := !cluster.TokenIssued.IsZero() && s.now().Sub(cluster.TokenIssued) > tokenRotation ||
		!cluster.TokenExpires.IsZero() && cluster.TokenExpires.Sub(s.now()) < 30*24*time.Hour
	if due {
		if err := s.rotateToken(ctx, cluster, client); err != nil {
			cluster.Message = "令牌续期失败 / token renewal failed: " + err.Error()
		}
	}
	return true
}

// rotateToken issues a new token in a new Secret, checks it works, stores
// it, and only then deletes the old Secret (which revokes the old token).
func (s *Service) rotateToken(ctx context.Context, cluster *Cluster, client *Client) error {
	name := TokenSecret + "-" + s.now().UTC().Format("20060102-150405")
	secret := map[string]any{"apiVersion": "v1", "kind": "Secret", "type": "kubernetes.io/service-account-token",
		"metadata": map[string]any{"name": name, "namespace": SystemNamespace,
			"labels":      map[string]any{"app.kubernetes.io/managed-by": "server-panel", tokenLabel: "true"},
			"annotations": map[string]any{"kubernetes.io/service-account.name": ServiceAccount}}}
	if err := ApplyAs(ctx, client, panelIdentity, secret, false); err != nil {
		return translate(err)
	}
	secrets, _ := LookupResource("secrets")
	token := ""
	if err := waitFor(ctx, 30*time.Second, func() (bool, error) {
		var created map[string]any
		if client.Do(ctx, Request{Path: secrets.Path(SystemNamespace, name)}, &created) == nil {
			if decoded, err := base64.StdEncoding.DecodeString(str(created, "data", "token")); err == nil {
				token = string(decoded)
			}
		}
		return token != "", nil
	}, "the cluster did not issue the new token"); err != nil {
		return err
	}
	fresh, err := s.newClient(*cluster, token)
	if err != nil {
		return err
	}
	checkCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if allowed, err := s.review(checkCtx, fresh, IdentityFor("bootstrap-check", RoleReadOnly), "list", "", "namespaces", ""); err != nil || !allowed {
		fresh.Close()
		return fmt.Errorf("the new token does not work: %v", err)
	}
	sealed, err := s.seal(token)
	if err != nil {
		fresh.Close()
		return err
	}
	old := cluster.tokenSecret()
	cluster.TokenSecret, cluster.TokenIssued, cluster.TokenExpires = name, s.now(), tokenExpiry(token)
	if err := s.Store.Save(ctx, *cluster, sealed); err != nil {
		fresh.Close()
		return err
	}
	s.mu.Lock()
	previous := s.clients[cluster.ID]
	s.clients[cluster.ID] = fresh
	s.mu.Unlock()
	if previous != nil {
		previous.Close()
	}
	// Revoke the old token, and any earlier renewal left behind.
	var leftovers list
	_ = fresh.Do(ctx, Request{Path: secrets.Path(SystemNamespace, ""), Query: url.Values{"labelSelector": {tokenLabel + "=true"}}}, &leftovers)
	stale := []string{old}
	for _, item := range leftovers.Items {
		stale = append(stale, str(item, "metadata", "name"))
	}
	for _, secretName := range stale {
		if secretName != name {
			_ = fresh.Do(ctx, Request{Method: "DELETE", Path: secrets.Path(SystemNamespace, secretName), As: panelIdentity}, nil)
		}
	}
	s.audit(ctx, systemUser, "k8s.token.rotate", *cluster, "success", "panel token renewed ("+name+")")
	return nil
}

// Credential is one expiring credential, as the cluster page lists it.
type Credential struct {
	Kind     string    `json:"kind"` // ca | server | token
	Zh       string    `json:"zh"`
	En       string    `json:"en"`
	NotAfter time.Time `json:"notAfter"`
}

// Credentials lists what expires (a token without expiry is left out).
func (c Cluster) Credentials() []Credential {
	var out []Credential
	if !c.CAExpires.IsZero() {
		out = append(out, Credential{"ca", "集群 CA 证书", "Cluster CA certificate", c.CAExpires})
	}
	if !c.ServerCertExpires.IsZero() {
		out = append(out, Credential{"server", "集群接口证书", "API server certificate", c.ServerCertExpires})
	}
	if !c.TokenExpires.IsZero() {
		out = append(out, Credential{"token", "面板账号令牌", "Panel account token", c.TokenExpires})
	}
	return out
}

// RenewCertificates restarts K3s on its node: K3s renews certificates that
// expire within 90 days when it starts. The API server is away for a
// moment; workloads keep running.
func (s *Service) RenewCertificates(ctx context.Context, user hosts.User, id string) error {
	if user.Role != RoleAdmin {
		return ErrDenied
	}
	cluster, err := s.Cluster(ctx, user, id)
	if err != nil {
		return err
	}
	if cluster.Mode != "agent" || cluster.Platform != "K3s" || s.Exec == nil {
		return fmt.Errorf("%w: only K3s clusters reached through the Agent renew their certificates here; for other clusters use the distribution's own tool (kubeadm certs renew)", ErrInvalid)
	}
	runCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	result, err := s.Exec.Run(runCtx, user, cluster.HostID, "systemctl restart k3s && echo @@RESTARTED", 150*time.Second)
	outcome := "success"
	if err != nil || !strings.Contains(result.Output, "@@RESTARTED") {
		outcome = "failed"
	}
	s.audit(ctx, user, "k8s.certificates.renew", cluster, outcome, "systemctl restart k3s")
	if outcome == "failed" {
		if err == nil {
			err = fmt.Errorf("%s", lastLines(result.Output, 3))
		}
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	// Read the new expiry on the next health check.
	cluster.CredentialsCheckedAt = time.Time{}
	_ = s.Store.Save(ctx, cluster, "")
	return nil
}
