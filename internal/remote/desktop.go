package remote

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

type DesktopProtocol string

type DesktopTargetMode string

const (
	TargetLocal DesktopTargetMode = "local"
	TargetLAN   DesktopTargetMode = "lan"
)

// DesktopTarget is the user-visible target selector. The resolved address is
// kept only in the short-lived server session; the browser never chooses a
// socket address directly.
type DesktopTarget struct {
	Mode DesktopTargetMode `json:"mode"`
	Host string            `json:"host,omitempty"`
	Port int               `json:"port"`
}

const (
	ReasonDesktopReady       = "DESKTOP_READY"
	ReasonAgentOffline       = "AGENT_OFFLINE"
	ReasonRelayOffline       = "RELAY_OFFLINE"
	ReasonTargetInvalid      = "TARGET_INVALID"
	ReasonTargetUnreachable  = "TARGET_UNREACHABLE"
	ReasonVNCNotInstalled    = "VNC_NOT_INSTALLED"
	ReasonVNCServiceStopped  = "VNC_SERVICE_STOPPED"
	ReasonVNCListenerMissing = "VNC_LISTENER_MISSING"
	ReasonVNCRFBFailed       = "VNC_RFB_FAILED"
	ReasonVNCCredential      = "VNC_CREDENTIAL_MISSING"
	ReasonVNCAuthFailed      = "VNC_AUTH_FAILED"
	ReasonRDPUnsupported     = "RDP_UNSUPPORTED"
	ReasonNoGUI              = "NO_GUI"
)

// RemoteDesktopStatus is the single backend truth consumed by the product UI.
type RemoteDesktopStatus struct {
	HostID              string
	AgentOnline         bool
	Transport           string
	RelayOnline         bool
	RecommendedProtocol DesktopProtocol
	Target              DesktopTarget
	VNC                 ProtocolCapability
	RDP                 ProtocolCapability
	DesktopReady        bool
	State               string
	ReasonCode          string
	Reason              string
	UpdatedAt           time.Time
	Revision            int64
}

const (
	ProtocolAuto DesktopProtocol = "auto"
	ProtocolRDP  DesktopProtocol = "rdp"
	ProtocolVNC  DesktopProtocol = "vnc"
)

type Capability struct {
	Supported          bool
	PreferredProtocol  DesktopProtocol
	AvailableProtocols []DesktopProtocol
	Reason             string
	Protocols          map[DesktopProtocol]ProtocolCapability
}
type Credential struct{ Username, Password, Domain string }
type Session struct {
	ID            string          `json:"id,omitempty"`
	UserID        string          `json:"-"`
	HostID        string          `json:"hostId,omitempty"`
	Protocol      DesktopProtocol `json:"protocol"`
	Provider      string          `json:"provider,omitempty"`
	Status        string          `json:"status"`
	WebSocketPath string          `json:"websocketPath"`
	// Transport is "direct" for an SSH-tunnelled session, else the Agent.
	Transport string `json:"transport,omitempty"`
	Target        string          `json:"-"`
	TargetSpec    DesktopTarget   `json:"-"`
	Width         int             `json:"width,omitempty"`
	Height        int             `json:"height,omitempty"`
	Credential    Credential      `json:"-"`
	CreatedAt     time.Time       `json:"createdAt"`
	ExpiresAt     time.Time       `json:"expiresAt"`
}

type ProtocolCapability struct {
	Supported      bool   `json:"supported"`
	Enabled        bool   `json:"enabled"`
	ServiceRunning bool   `json:"serviceRunning"`
	Listener       bool   `json:"listener"`
	Installed      bool   `json:"installed"`
	Running        bool   `json:"running"`
	Port           int    `json:"port,omitempty"`
	Provider       string `json:"provider,omitempty"`
	Reason         string `json:"reason,omitempty"`
}

var (
	ErrUnavailable          = errors.New("desktop unavailable")
	ErrUnsupportedProtocol  = errors.New("desktop protocol unavailable")
	ErrInvalidProtocol      = errors.New("invalid desktop protocol")
	ErrSessionUnavailable   = errors.New("desktop session unavailable")
	ErrProvisionUnavailable = errors.New("desktop provisioning unavailable")
	ErrInvalidTarget        = errors.New("desktop target is invalid")
)

type Desktop struct {
	mu    sync.Mutex
	hosts interface {
		AuthorizeHost(hosts.User, string) (hosts.Host, error)
	}
	sessions map[string]Session
	now      func() time.Time
}

func NewDesktop(authorizer interface {
	AuthorizeHost(hosts.User, string) (hosts.Host, error)
}) *Desktop {
	return &Desktop{hosts: authorizer, sessions: map[string]Session{}, now: time.Now}
}
func SelectCapability(osName string, rdp, vnc bool) Capability {
	lower := strings.ToLower(osName)
	if strings.Contains(lower, "server core") || strings.Contains(lower, "linux") && !strings.Contains(lower, "desktop") {
		return Capability{Reason: "desktop is not available"}
	}
	if strings.Contains(lower, "windows") && strings.Contains(lower, "home") {
		if vnc {
			return Capability{Supported: true, PreferredProtocol: ProtocolVNC, AvailableProtocols: []DesktopProtocol{ProtocolVNC}}
		}
		return Capability{Reason: "VNC is not available"}
	}
	if rdp {
		c := Capability{Supported: true, PreferredProtocol: ProtocolRDP, AvailableProtocols: []DesktopProtocol{ProtocolRDP}}
		if vnc {
			c.AvailableProtocols = append(c.AvailableProtocols, ProtocolVNC)
		}
		return c
	}
	if vnc {
		return Capability{Supported: true, PreferredProtocol: ProtocolVNC, AvailableProtocols: []DesktopProtocol{ProtocolVNC}}
	}
	return Capability{Reason: "no local desktop service"}
}
func (d *Desktop) Open(ctx context.Context, user hosts.User, hostID string, requested DesktopProtocol, cap Capability, cred Credential) (Session, error) {
	return d.OpenWithTarget(ctx, user, hostID, requested, cap, cred, DesktopTarget{Mode: TargetLocal})
}

func (d *Desktop) OpenWithTarget(ctx context.Context, user hosts.User, hostID string, requested DesktopProtocol, cap Capability, cred Credential, target DesktopTarget) (Session, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return Session{}, err
		}
	}
	if d.hosts == nil {
		return Session{}, errors.New("host access unavailable")
	}
	if _, err := d.hosts.AuthorizeHost(user, hostID); err != nil {
		return Session{}, err
	}
	if requested != ProtocolAuto && requested != ProtocolRDP && requested != ProtocolVNC {
		return Session{}, ErrInvalidProtocol
	}
	protocol := cap.PreferredProtocol
	if requested != ProtocolAuto {
		protocol = requested
	}
	allowed := false
	if target.Mode == TargetLAN {
		allowed = protocol == ProtocolRDP || protocol == ProtocolVNC
	} else {
		for _, p := range cap.AvailableProtocols {
			if p == protocol {
				allowed = true
			}
		}
	}
	if (!cap.Supported && target.Mode != TargetLAN) || !allowed || protocol == ProtocolAuto {
		return Session{}, ErrUnsupportedProtocol
	}
	provider := providerFor(protocol)
	resolved, targetErr := ResolveDesktopTarget(ctx, target, protocol, cap)
	if provider == nil {
		return Session{}, ErrUnavailable
	}
	if targetErr != nil {
		return Session{}, targetErr
	}
	b := make([]byte, 18)
	if _, err := rand.Read(b); err != nil {
		return Session{}, err
	}
	now := d.now().UTC()
	d.mu.Lock()
	d.cleanupExpiredLocked(now)
	// The browser performs VNC authentication on the RFB stream, so a VNC
	// credential is never retained. Browser RDP authenticates inside guacd:
	// the credential is held only until the bridge takes it, once.
	keep := Credential{}
	if protocol == ProtocolRDP {
		keep = cred
	}
	if target.Mode == "" {
		target.Mode = TargetLocal
	}
	s := Session{ID: base64.RawURLEncoding.EncodeToString(b), UserID: user.ID, HostID: hostID, Protocol: protocol, Provider: provider.Name(), Status: "connecting", WebSocketPath: "/ws/v8/desktop/" + base64.RawURLEncoding.EncodeToString(b), Target: resolved, TargetSpec: target, Width: 1280, Height: 720, Credential: keep, CreatedAt: now, ExpiresAt: now.Add(15 * time.Minute)}
	d.sessions[s.ID] = s
	d.mu.Unlock()
	return s, nil
}

// ResolveDesktopTarget applies the protocol port policy and network ACL
// before a session is created. LAN mode resolves DNS once and stores the
// concrete address for the short-lived session, preventing a later DNS
// rebinding from changing the destination.
func ResolveDesktopTarget(ctx context.Context, target DesktopTarget, protocol DesktopProtocol, cap Capability) (string, error) {
	if target.Mode == "" {
		target.Mode = TargetLocal
	}
	port := target.Port
	if port == 0 {
		if protocol == ProtocolRDP {
			port = 3389
		} else {
			port = 5900
			if item, ok := cap.Protocols[ProtocolVNC]; ok && item.Port > 0 {
				port = item.Port
			}
		}
	}
	switch protocol {
	case ProtocolRDP:
		if port != 3389 {
			return "", ErrInvalidTarget
		}
	case ProtocolVNC:
		if port != 5900 && port != 5901 {
			return "", ErrInvalidTarget
		}
	default:
		return "", ErrInvalidTarget
	}
	if target.Mode == TargetLocal {
		return net.JoinHostPort("127.0.0.1", fmt.Sprint(port)), nil
	}
	if target.Mode != TargetLAN || strings.TrimSpace(target.Host) == "" {
		return "", ErrInvalidTarget
	}
	policy := DefaultTargetPolicy()
	policy.AllowPrivate = true
	policy.AllowedPorts = []PortRange{{Min: port, Max: port}}
	resolved, err := policy.ValidateTarget(ctx, net.JoinHostPort(strings.TrimSpace(target.Host), fmt.Sprint(port)))
	if err != nil || !resolved.Address.IsPrivate() || resolved.Address.IsLoopback() {
		return "", ErrInvalidTarget
	}
	return FormatTarget(resolved), nil
}

// SweepExpired removes expired sessions and their sensitive in-memory
// references. It is intentionally explicit so callers can run it from their
// existing request/task lifecycle without introducing an unbounded goroutine.
func (d *Desktop) SweepExpired() int {
	if d == nil {
		return 0
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.cleanupExpiredLocked(d.now())
}

func (d *Desktop) cleanupExpiredLocked(now time.Time) int {
	removed := 0
	for id, session := range d.sessions {
		if !now.Before(session.ExpiresAt) {
			// Zero sensitive fields before deleting the value so a future map
			// reuse cannot retain credentials or an agent target.
			session.Credential = Credential{}
			session.Target = ""
			d.sessions[id] = session
			delete(d.sessions, id)
			removed++
		}
	}
	return removed
}

func (d *Desktop) Close(id string) {
	if d == nil {
		return
	}
	d.mu.Lock()
	if session, ok := d.sessions[id]; ok {
		session.Credential = Credential{}
		session.Target = ""
		d.sessions[id] = session
		delete(d.sessions, id)
	}
	d.mu.Unlock()
}
func (d *Desktop) Get(userID, id string) (Session, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.cleanupExpiredLocked(d.now())
	s, ok := d.sessions[id]
	if !ok || s.UserID != userID || !d.now().Before(s.ExpiresAt) {
		if ok {
			s.Credential = Credential{}
			s.Target = ""
		}
		delete(d.sessions, id)
		return Session{}, ErrSessionUnavailable
	}
	if s.Status == "connecting" {
		// The agent tunnel promotes the session once it has accepted the
		// protocol stream. Keeping the initial state observable avoids fake
		// success while the browser is still negotiating.
	}
	return s, nil
}

func providerFor(protocol DesktopProtocol) DesktopProvider {
	switch protocol {
	case ProtocolRDP:
		return RDPProvider{}
	case ProtocolVNC:
		return VNCProvider{}
	default:
		return nil
	}
}

func targetFor(protocol DesktopProtocol, cap Capability) string {
	port := 0
	if item, ok := cap.Protocols[protocol]; ok {
		port = item.Port
	}
	if port == 0 {
		if protocol == ProtocolRDP {
			port = 3389
		} else {
			port = 5900
		}
	}
	return fmt.Sprintf("127.0.0.1:%d", port)
}

func (d *Desktop) markDirect(id string) Session {
	d.mu.Lock()
	defer d.mu.Unlock()
	session := d.sessions[id]
	session.Transport = "direct"
	d.sessions[id] = session
	return session
}

// TakeCredential returns an RDP session's credential and clears it, so it is
// handed to guacd at most once.
func (d *Desktop) TakeCredential(userID, id string) Credential {
	d.mu.Lock()
	defer d.mu.Unlock()
	session, ok := d.sessions[id]
	if !ok || session.UserID != userID {
		return Credential{}
	}
	credential := session.Credential
	session.Credential = Credential{}
	d.sessions[id] = session
	return credential
}

// Activate marks a session connected once its stream is established.
func (d *Desktop) Activate(userID, id string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if session, ok := d.sessions[id]; ok && session.UserID == userID {
		session.Status = "connected"
		d.sessions[id] = session
	}
}
