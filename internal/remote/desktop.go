package remote

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

type DesktopProtocol string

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
	Target        string          `json:"-"`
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
	for _, p := range cap.AvailableProtocols {
		if p == protocol {
			allowed = true
		}
	}
	if !cap.Supported || !allowed || protocol == ProtocolAuto {
		return Session{}, ErrUnsupportedProtocol
	}
	provider := providerFor(protocol)
	target := targetFor(protocol, cap)
	if provider == nil || provider.ValidateTarget(target) != nil {
		return Session{}, ErrUnavailable
	}
	b := make([]byte, 18)
	if _, err := rand.Read(b); err != nil {
		return Session{}, err
	}
	now := d.now().UTC()
	d.mu.Lock()
	d.cleanupExpiredLocked(now)
	// The browser performs VNC authentication on the RFB stream. The panel
	// only needs the credential long enough to create the request and must not
	// retain it in the server-side session map.
	_ = cred
	s := Session{ID: base64.RawURLEncoding.EncodeToString(b), UserID: user.ID, HostID: hostID, Protocol: protocol, Provider: provider.Name(), Status: "connecting", WebSocketPath: "/ws/v8/desktop/" + base64.RawURLEncoding.EncodeToString(b), Target: target, Width: 1280, Height: 720, CreatedAt: now, ExpiresAt: now.Add(15 * time.Minute)}
	d.sessions[s.ID] = s
	d.mu.Unlock()
	return s, nil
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
