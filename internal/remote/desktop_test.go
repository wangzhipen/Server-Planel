package remote

import (
	"context"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"testing"
	"time"
)

func TestResolveDesktopTargetLocalAndLAN(t *testing.T) {
	local, err := ResolveDesktopTarget(context.Background(), DesktopTarget{Mode: TargetLocal}, ProtocolVNC, Capability{})
	if err != nil || local != "127.0.0.1:5900" {
		t.Fatalf("local target=%q err=%v", local, err)
	}
	lan, err := ResolveDesktopTarget(context.Background(), DesktopTarget{Mode: TargetLAN, Host: "10.20.30.40", Port: 5900}, ProtocolVNC, Capability{})
	if err != nil || lan != "10.20.30.40:5900" {
		t.Fatalf("LAN target=%q err=%v", lan, err)
	}
	if _, err := ResolveDesktopTarget(context.Background(), DesktopTarget{Mode: DesktopTargetMode("public"), Host: "10.20.30.40", Port: 5900}, ProtocolVNC, Capability{}); err == nil {
		t.Fatal("unknown target mode accepted")
	}
	if _, err := ResolveDesktopTarget(context.Background(), DesktopTarget{Mode: TargetLAN, Host: "169.254.169.254", Port: 5900}, ProtocolVNC, Capability{}); err == nil {
		t.Fatal("metadata target accepted")
	}
}

type desktopHosts struct{}

func (desktopHosts) AuthorizeHost(hosts.User, string) (hosts.Host, error) {
	return hosts.Host{ID: "h"}, nil
}

func TestDesktopGetDeniedPreservesOwnerSession(t *testing.T) {
	d := NewDesktop(desktopHosts{})
	session, err := d.Open(context.Background(), hosts.User{ID: "owner"}, "h", ProtocolVNC,
		Capability{Supported: true, PreferredProtocol: ProtocolVNC, AvailableProtocols: []DesktopProtocol{ProtocolVNC}},
		Credential{Username: "desktop-user", Password: "session-secret"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Get("another-user", session.ID); err != ErrSessionUnavailable {
		t.Fatalf("non-owner lookup error = %v", err)
	}
	got, err := d.Get("owner", session.ID)
	if err != nil {
		t.Fatalf("non-owner lookup destroyed the owner's valid session: %v", err)
	}
	if got.ID != session.ID || got.Target != session.Target || got.Credential != session.Credential {
		t.Fatal("non-owner lookup changed the owner's session")
	}
}
func TestSelectCapability(t *testing.T) {
	if c := SelectCapability("Microsoft Windows 10 Home", false, true); c.PreferredProtocol != ProtocolVNC {
		t.Fatal(c)
	}
	if c := SelectCapability("Windows Server Core", true, true); c.Supported {
		t.Fatal(c)
	}
	if c := SelectCapability("Ubuntu Desktop", false, true); c.PreferredProtocol != ProtocolVNC {
		t.Fatal(c)
	}
}
func TestDesktopSessionExpiresAndClosesInMemory(t *testing.T) {
	d := NewDesktop(desktopHosts{})
	now := time.Now()
	d.now = func() time.Time { return now }
	s, err := d.Open(nil, hosts.User{ID: "u"}, "h", ProtocolAuto, Capability{Supported: true, PreferredProtocol: ProtocolVNC, AvailableProtocols: []DesktopProtocol{ProtocolVNC}}, Credential{Username: "u", Password: "secret"})
	if err != nil || s.ID == "" {
		t.Fatal(err)
	}
	d.Close(s.ID)
	if _, err := d.Get("u", s.ID); err != ErrSessionUnavailable {
		t.Fatalf("closed session err=%v", err)
	}
}

func TestWindowsHomeSelectsVNC(t *testing.T) {
	c := SelectCapability("Microsoft Windows 10 Home", false, true)
	if !c.Supported || c.PreferredProtocol != ProtocolVNC || len(c.AvailableProtocols) != 1 || c.AvailableProtocols[0] != ProtocolVNC {
		t.Fatalf("home capability=%#v", c)
	}
}

func TestDesktopCredentialCleanup(t *testing.T) {
	d := NewDesktop(desktopHosts{})
	now := time.Now().UTC()
	d.now = func() time.Time { return now }
	s, err := d.Open(nil, hosts.User{ID: "u"}, "h", ProtocolVNC, Capability{Supported: true, PreferredProtocol: ProtocolVNC, AvailableProtocols: []DesktopProtocol{ProtocolVNC}}, Credential{Username: "vnc-user", Password: "vnc-secret"})
	if err != nil {
		t.Fatal(err)
	}
	stored := d.sessions[s.ID]
	if stored.Credential != (Credential{}) {
		t.Fatalf("credential retained in session map: %#v", stored.Credential)
	}
	d.Close(s.ID)
	if _, ok := d.sessions[s.ID]; ok {
		t.Fatal("closed session retained")
	}
}

func TestDesktopSessionTTL(t *testing.T) {
	now := time.Now().UTC()
	d := NewDesktop(desktopHosts{})
	d.now = func() time.Time { return now }
	s, err := d.Open(nil, hosts.User{ID: "u"}, "h", ProtocolVNC, Capability{Supported: true, PreferredProtocol: ProtocolVNC, AvailableProtocols: []DesktopProtocol{ProtocolVNC}}, Credential{})
	if err != nil {
		t.Fatal(err)
	}
	now = s.ExpiresAt.Add(time.Nanosecond)
	if removed := d.SweepExpired(); removed != 1 {
		t.Fatalf("removed=%d", removed)
	}
	if _, err := d.Get("u", s.ID); err != ErrSessionUnavailable {
		t.Fatalf("expired session err=%v", err)
	}
}

func TestDesktopProtocolPortIsolation(t *testing.T) {
	if err := (VNCProvider{}).ValidateTarget("127.0.0.1:3389"); err == nil {
		t.Fatal("VNC accepted RDP port")
	}
	if err := (VNCProvider{}).ValidateTarget("127.0.0.1:22"); err == nil {
		t.Fatal("VNC accepted SSH port")
	}
	if err := (VNCProvider{}).ValidateTarget("127.0.0.1:5900"); err != nil {
		t.Fatalf("VNC loopback rejected: %v", err)
	}
}

func TestRDPCredentialIsTakenOnce(t *testing.T) {
	d := NewDesktop(desktopHosts{})
	s, err := d.Open(nil, hosts.User{ID: "u"}, "h", ProtocolRDP, Capability{Supported: true, PreferredProtocol: ProtocolRDP, AvailableProtocols: []DesktopProtocol{ProtocolRDP}}, Credential{Username: "alice", Password: "rdp-pass"})
	if err != nil {
		t.Fatal(err)
	}
	if got := d.TakeCredential("other", s.ID); got != (Credential{}) {
		t.Fatal("another user must not take the credential")
	}
	if got := d.TakeCredential("u", s.ID); got.Username != "alice" || got.Password != "rdp-pass" {
		t.Fatalf("first take=%#v", got)
	}
	if got := d.TakeCredential("u", s.ID); got != (Credential{}) {
		t.Fatalf("credential must be cleared after the first take: %#v", got)
	}
}
