package relay

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

const (
	relayCredentialVersion = 1
	// Relay credentials are deliberately short lived. A Relay restart can
	// therefore accept a still-valid token without copying Panel business
	// state, while a revoked token has a bounded lifetime after a process loss.
	defaultRelayCredentialTTL = 5 * time.Minute
	relayCredentialClockSkew  = 30 * time.Second
)

var (
	ErrCredentialExpired   = errors.New("relay credential expired")
	ErrCredentialClockSkew = errors.New("CLOCK_SKEW")
	ErrCredentialMalformed = errors.New("relay credential malformed")
)

// relayCredentialClaims is the signed, transport-only capability accepted by
// the Relay. It intentionally carries no user or host business data beyond the
// identity binding required to authorize the tunnel socket.
type relayCredentialClaims struct {
	Version    int    `json:"v"`
	AgentID    string `json:"agentId"`
	HostID     string `json:"hostId"`
	MachineID  string `json:"machineId"`
	NodeID     string `json:"nodeId"`
	Audience   string `json:"aud"`
	Scope      string `json:"scope"`
	IssuedAt   int64  `json:"iat"`
	ExpiresAt  int64  `json:"exp"`
	Generation uint64 `json:"gen"`
	Nonce      string `json:"nonce"`
}

// DeriveCredentialKey keeps the signing root outside the Relay's volatile
// broker state. Panel and Relay already share the panel credential through
// their protected process environments, so deriving a domain-separated HMAC
// key avoids introducing another long-lived secret or a business DB copy.
func DeriveCredentialKey(panelCredential string) []byte {
	mac := hmac.New(sha256.New, []byte(strings.TrimSpace(panelCredential)))
	_, _ = mac.Write([]byte("server-panel-v8-relay-agent-credential"))
	return mac.Sum(nil)
}

func signRelayCredential(key []byte, claims relayCredentialClaims) (string, error) {
	if len(key) == 0 {
		return "", ErrCredentialMalformed
	}
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	encodedPayload := base64.RawURLEncoding.EncodeToString(payload)
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(encodedPayload))
	encodedSignature := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return encodedPayload + "." + encodedSignature, nil
}

func verifyRelayCredential(key []byte, value string, now time.Time, machineID string) (relayCredentialClaims, error) {
	if len(key) == 0 {
		return relayCredentialClaims{}, ErrCredentialMalformed
	}
	parts := strings.Split(strings.TrimSpace(value), ".")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return relayCredentialClaims{}, ErrCredentialMalformed
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return relayCredentialClaims{}, ErrCredentialMalformed
	}
	var claims relayCredentialClaims
	if json.Unmarshal(payload, &claims) != nil {
		return relayCredentialClaims{}, ErrCredentialMalformed
	}
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(parts[0]))
	want, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || !hmac.Equal(want, mac.Sum(nil)) {
		return relayCredentialClaims{}, ErrCredentialRejected
	}
	if claims.Version != relayCredentialVersion || claims.AgentID == "" || claims.HostID == "" || claims.MachineID == "" || claims.NodeID == "" || claims.Nonce == "" || claims.Audience != "relay-agent" || claims.Scope != "tunnel:agent" {
		return relayCredentialClaims{}, ErrCredentialRejected
	}
	if machineID != "" && claims.MachineID != machineID {
		return relayCredentialClaims{}, ErrCredentialRejected
	}
	if claims.IssuedAt <= 0 || claims.ExpiresAt <= claims.IssuedAt {
		return relayCredentialClaims{}, ErrCredentialMalformed
	}
	stamp := now.UTC()
	issued := time.Unix(claims.IssuedAt, 0).UTC()
	expires := time.Unix(claims.ExpiresAt, 0).UTC()
	if stamp.Before(issued.Add(-relayCredentialClockSkew)) {
		return relayCredentialClaims{}, ErrCredentialClockSkew
	}
	if !stamp.Before(expires.Add(relayCredentialClockSkew)) {
		return relayCredentialClaims{}, ErrCredentialExpired
	}
	return claims, nil
}

func issueRelayCredential(key []byte, registration Registration, now time.Time, generation uint64, nonce string) (string, error) {
	if registration.AgentID == "" || registration.HostID == "" || registration.MachineID == "" || nonce == "" {
		return "", ErrInvalidRegistration
	}
	issued := now.UTC().Truncate(time.Second)
	claims := relayCredentialClaims{
		Version: relayCredentialVersion, AgentID: registration.AgentID, HostID: registration.HostID,
		MachineID: registration.MachineID, NodeID: registration.NodeID, Audience: "relay-agent", Scope: "tunnel:agent",
		IssuedAt: issued.Unix(), ExpiresAt: issued.Add(defaultRelayCredentialTTL).Unix(),
		Generation: generation, Nonce: nonce,
	}
	return signRelayCredential(key, claims)
}

// CredentialExpiry is used by the Agent supervisor for proactive rotation.
// It only reads the timestamp; Relay verification remains authoritative.
func CredentialExpiry(value string) (time.Time, bool) {
	parts := strings.Split(strings.TrimSpace(value), ".")
	if len(parts) != 2 || parts[0] == "" {
		return time.Time{}, false
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return time.Time{}, false
	}
	var claims relayCredentialClaims
	if json.Unmarshal(payload, &claims) != nil || claims.Version != relayCredentialVersion || claims.ExpiresAt <= 0 {
		return time.Time{}, false
	}
	return time.Unix(claims.ExpiresAt, 0).UTC(), true
}
