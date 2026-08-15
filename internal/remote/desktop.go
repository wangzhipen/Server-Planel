package remote

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"strings"
	"sync"
	"time"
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
}
type Credential struct{ Username, Password, Domain string }
type Session struct {
	ID, UserID, HostID string
	Protocol           DesktopProtocol
	Credential         Credential
	CreatedAt          time.Time
	ExpiresAt          time.Time
}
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
}) *Desktop { return &Desktop{hosts: authorizer, sessions: map[string]Session{}, now: time.Now} }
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
	if d.hosts == nil {
		return Session{}, errors.New("host access unavailable")
	}
	if _, err := d.hosts.AuthorizeHost(user, hostID); err != nil {
		return Session{}, err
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
	if !cap.Supported || !allowed {
		return Session{}, errors.New("desktop protocol unavailable")
	}
	b := make([]byte, 18)
	if _, err := rand.Read(b); err != nil {
		return Session{}, err
	}
	now := d.now().UTC()
	s := Session{ID: base64.RawURLEncoding.EncodeToString(b), UserID: user.ID, HostID: hostID, Protocol: protocol, Credential: cred, CreatedAt: now, ExpiresAt: now.Add(15 * time.Minute)}
	d.mu.Lock()
	d.sessions[s.ID] = s
	d.mu.Unlock()
	return s, nil
}
func (d *Desktop) Close(id string) { d.mu.Lock(); delete(d.sessions, id); d.mu.Unlock() }
func (d *Desktop) Get(userID, id string) (Session, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	s, ok := d.sessions[id]
	if !ok || s.UserID != userID || !d.now().Before(s.ExpiresAt) {
		delete(d.sessions, id)
		return Session{}, errors.New("desktop session unavailable")
	}
	return s, nil
}
