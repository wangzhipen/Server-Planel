package operations

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/netguard"
)

// Network diagnostics toolbox: safe, bounded, zero-shell-injection probes for
// DNS resolution, TCP port reachability, TLS certificate inspection, and
// read-only Linux ping / port-owner command builders.

var diagHostRe = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,253}$`)

type NetworkDiagInput struct {
	Kind   string `json:"kind"` // dns | tcp | tls | ping | port_owner
	Target string `json:"target"`
	Port   int    `json:"port,omitempty"`
}

type NetworkDiagResult struct {
	Kind      string            `json:"kind"`
	Target    string            `json:"target"`
	Port      int               `json:"port,omitempty"`
	OK        bool              `json:"ok"`
	LatencyMs int64             `json:"latencyMs"`
	Summary   string            `json:"summary"`
	Details   map[string]string `json:"details,omitempty"`
	RawOutput string            `json:"rawOutput,omitempty"`
}

func ValidateDiagTarget(target string) (string, error) {
	t := strings.TrimSpace(target)
	if !diagHostRe.MatchString(t) {
		return "", errors.New("invalid network diagnostic target")
	}
	return t, nil
}

// RunLocalNetworkDiag executes DNS, TCP, or TLS diagnostics directly with Go's
// standard net/crypto libraries (works identically on Linux and Windows).
// allowInternal lets the dial reach loopback and private ranges (admins only);
// link-local and metadata addresses are refused always, as for panel probes.
func RunLocalNetworkDiag(ctx context.Context, in NetworkDiagInput, allowInternal bool) (NetworkDiagResult, error) {
	kind := strings.ToLower(strings.TrimSpace(in.Kind))
	target, err := ValidateDiagTarget(in.Target)
	if err != nil && kind != "port_owner" {
		return NetworkDiagResult{}, err
	}
	started := time.Now()
	res := NetworkDiagResult{Kind: kind, Target: target, Port: in.Port, Details: map[string]string{}}

	switch kind {
	case "dns":
		resolveCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		addrs, err := net.DefaultResolver.LookupHost(resolveCtx, target)
		res.LatencyMs = time.Since(started).Milliseconds()
		if err != nil {
			res.OK = false
			res.Summary = "DNS lookup failed: " + err.Error()
			return res, nil
		}
		res.OK = true
		res.Summary = fmt.Sprintf("Resolved %d address(es) in %dms", len(addrs), res.LatencyMs)
		res.Details["addresses"] = strings.Join(addrs, ", ")
		return res, nil
	case "tcp":
		if in.Port < 1 || in.Port > 65535 {
			return res, errors.New("port must be between 1 and 65535")
		}
		dialer := netguard.Dialer(5*time.Second, allowInternal)
		conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(target, strconv.Itoa(in.Port)))
		res.LatencyMs = time.Since(started).Milliseconds()
		if err != nil {
			res.OK = false
			res.Summary = "TCP connect failed: " + err.Error()
			return res, nil
		}
		_ = conn.Close()
		res.OK = true
		res.Summary = fmt.Sprintf("TCP %s:%d reachable (%dms)", target, in.Port, res.LatencyMs)
		return res, nil
	case "tls":
		port := in.Port
		if port == 0 {
			port = 443
		}
		if port < 1 || port > 65535 {
			return res, errors.New("port must be between 1 and 65535")
		}
		dialer := netguard.Dialer(6*time.Second, allowInternal)
		conn, err := tls.DialWithDialer(dialer, "tcp", net.JoinHostPort(target, strconv.Itoa(port)), &tls.Config{
			ServerName: target,
			MinVersion: tls.VersionTLS12,
		})
		res.LatencyMs = time.Since(started).Milliseconds()
		if err != nil {
			res.OK = false
			res.Summary = "TLS handshake failed: " + err.Error()
			return res, nil
		}
		state := conn.ConnectionState()
		_ = conn.Close()
		res.OK = true
		if len(state.PeerCertificates) > 0 {
			cert := state.PeerCertificates[0]
			daysLeft := int(time.Until(cert.NotAfter).Hours() / 24)
			res.Details["subject"] = cert.Subject.CommonName
			res.Details["issuer"] = cert.Issuer.CommonName
			res.Details["notAfter"] = cert.NotAfter.UTC().Format(time.RFC3339)
			res.Details["daysLeft"] = strconv.Itoa(daysLeft)
			res.Summary = fmt.Sprintf("TLS valid, %d days remaining (%dms)", daysLeft, res.LatencyMs)
		} else {
			res.Summary = fmt.Sprintf("TLS handshake succeeded (%dms)", res.LatencyMs)
		}
		return res, nil
	default:
		return res, fmt.Errorf("unsupported diagnostic kind %q", kind)
	}
}

// BuildHostDiagCommand builds a safe read-only host command for ping or listening port ownership.
func BuildHostDiagCommand(in NetworkDiagInput) (string, error) {
	kind := strings.ToLower(strings.TrimSpace(in.Kind))
	switch kind {
	case "ping":
		target, err := ValidateDiagTarget(in.Target)
		if err != nil {
			return "", err
		}
		return "ping -c 4 -W 2 '" + target + "'", nil
	case "port_owner":
		if in.Port < 1 || in.Port > 65535 {
			return "", errors.New("port must be between 1 and 65535")
		}
		return fmt.Sprintf("ss -tulpn sport = :%d 2>/dev/null || lsof -i :%d -P -n 2>/dev/null", in.Port, in.Port), nil
	default:
		return "", fmt.Errorf("unsupported host diag kind %q", kind)
	}
}
