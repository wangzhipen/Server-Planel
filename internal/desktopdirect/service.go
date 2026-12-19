// Package desktopdirect provides remote desktop for Direct SSH hosts: it
// probes for a VNC server over SSH, can install a localhost-only VNC server,
// and tunnels the RFB stream through the host's SSH connection so VNC never
// has to listen on a public interface.
package desktopdirect

import (
	"context"
	"errors"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
	"golang.org/x/crypto/ssh"
)

type Service struct {
	Direct  *remote.DirectResolver
	SSH     remote.Connector
	HostKey ssh.HostKeyCallback

	mu         sync.Mutex
	provisions map[string]*provision
}

type provision struct {
	state   string
	message string
	started time.Time
}

func (s *Service) connect(ctx context.Context, user hosts.User, hostID string) (*remote.SSHConnection, error) {
	if s == nil || s.Direct == nil || s.SSH == nil || s.HostKey == nil {
		return nil, remote.ErrUnavailable
	}
	connection, err := s.Direct.Resolve(ctx, user, hostID)
	if err != nil {
		return nil, err
	}
	return s.SSH.Connect(ctx, connection, s.HostKey)
}

const probeScript = `LC_ALL=C
listeners=$( (ss -lnt 2>/dev/null || netstat -lnt 2>/dev/null) | awk '{print $4}')
for p in 5901 5900; do
  if printf '%s\n' "$listeners" | grep -Eq "[:.]$p$"; then echo "listen=$p"; break; fi
done
for b in Xvnc x11vnc vncserver x0vncserver; do command -v "$b" >/dev/null 2>&1 && echo "bin=$b"; done
systemctl is-active server-panel-vnc.service 2>/dev/null | sed 's/^/unit=/'
for d in startxfce4 gnome-session mate-session startlxde startplasma-x11; do command -v "$d" >/dev/null 2>&1 && echo "desktop=$d"; done
true`

// Probe reports whether a VNC server listens on the host's loopback.
func (s *Service) Probe(ctx context.Context, user hosts.User, hostID string) (remote.Capability, error) {
	client, err := s.connect(ctx, user, hostID)
	if err != nil {
		return remote.Capability{}, err
	}
	defer client.Close()
	output, err := client.Run(ctx, probeScript)
	if err != nil && strings.TrimSpace(output) == "" {
		return remote.Capability{}, err
	}
	item := remote.ProtocolCapability{Provider: "vnc"}
	desktops := []string{}
	for _, line := range strings.Split(output, "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		switch key {
		case "listen":
			port, _ := strconv.Atoi(value)
			item.Port, item.Listener, item.ServiceRunning, item.Running, item.Enabled = port, true, true, true, true
		case "bin":
			item.Installed = true
		case "unit":
			if value == "active" {
				item.Running = true
			}
		case "desktop":
			desktops = append(desktops, value)
		}
	}
	item.Supported = item.Listener || item.Installed
	if !item.Listener {
		item.Reason = "no VNC listener on 127.0.0.1:5900/5901"
	}
	capability := remote.Capability{Supported: item.Listener, PreferredProtocol: remote.ProtocolVNC, Protocols: map[remote.DesktopProtocol]remote.ProtocolCapability{remote.ProtocolVNC: item}}
	if item.Listener {
		capability.AvailableProtocols = []remote.DesktopProtocol{remote.ProtocolVNC}
	}
	if len(desktops) > 0 {
		capability.Reason = "desktop=" + strings.Join(desktops, ",")
	}
	return capability, nil
}

// Dial opens the RFB stream to the host's loopback VNC port over SSH. The
// returned connection closes the SSH session when closed.
func (s *Service) Dial(ctx context.Context, user hosts.User, hostID string, port int) (net.Conn, error) {
	if port != 5900 && port != 5901 {
		return nil, remote.ErrInvalidTarget
	}
	client, err := s.connect(ctx, user, hostID)
	if err != nil {
		return nil, err
	}
	conn, err := client.DialLocal(net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		_ = client.Close()
		return nil, err
	}
	return &tunnelConn{Conn: conn, release: client.Close}, nil
}

// DialAddress opens a direct-tcpip stream from the host to address (used by
// port forwarding). Callers enforce the target policy.
func (s *Service) DialAddress(ctx context.Context, user hosts.User, hostID, address string) (net.Conn, error) {
	client, err := s.connect(ctx, user, hostID)
	if err != nil {
		return nil, err
	}
	conn, err := client.DialLocal(address)
	if err != nil {
		_ = client.Close()
		return nil, err
	}
	return &tunnelConn{Conn: conn, release: client.Close}, nil
}

type tunnelConn struct {
	net.Conn
	once    sync.Once
	release func() error
}

func (c *tunnelConn) Close() error {
	err := c.Conn.Close()
	c.once.Do(func() { _ = c.release() })
	return err
}

func (s *Service) ProvisionStatus(hostID string) (string, string) {
	if s == nil {
		return "", ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	item := s.provisions[hostID]
	if item == nil {
		return "", ""
	}
	return item.state, item.message
}

func (s *Service) setProvision(hostID, state, message string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.provisions == nil {
		s.provisions = map[string]*provision{}
	}
	item := s.provisions[hostID]
	if item == nil {
		item = &provision{started: time.Now()}
		s.provisions[hostID] = item
	}
	item.state, item.message = state, message
}

// provisionScript installs TigerVNC bound to localhost:5901 (display :1) and
// runs a desktop session under systemd. The password arrives on stdin.
const provisionScript = `set -eu
export LC_ALL=C
read -r VNC_PASSWORD
DESKTOP_KIND="$1"
[ "$(id -u)" -eq 0 ] || { echo "root (or a sudo-free root SSH login) is required to install a VNC server" >&2; exit 1; }
if command -v dnf >/dev/null 2>&1; then PM="dnf -y"; elif command -v yum >/dev/null 2>&1; then PM="yum -y"; elif command -v apt-get >/dev/null 2>&1; then PM="apt-get -y"; export DEBIAN_FRONTEND=noninteractive; apt-get update -q >/dev/null; else echo "unsupported package manager" >&2; exit 1; fi
case "$PM" in
  apt-get*) $PM install tigervnc-standalone-server tigervnc-common xterm dbus-x11 >/dev/null ;;
  *) $PM install tigervnc-server xterm dbus-x11 >/dev/null 2>&1 || $PM install tigervnc-server xterm >/dev/null ;;
esac
if [ "$DESKTOP_KIND" = "xfce" ] && ! command -v startxfce4 >/dev/null 2>&1; then
  case "$PM" in
    apt-get*) $PM install xfce4 xfce4-terminal >/dev/null ;;
    *) $PM install epel-release >/dev/null 2>&1 || true; $PM groupinstall Xfce >/dev/null 2>&1 || $PM install xfce4-session xfwm4 xfdesktop xfce4-panel xfce4-terminal Thunar >/dev/null ;;
  esac
fi
XVNC=$(command -v Xvnc || true)
[ -n "$XVNC" ] || { echo "Xvnc was not installed" >&2; exit 1; }
install -d -m 0700 /etc/server-panel-vnc
printf '%s\n' "$VNC_PASSWORD" | vncpasswd -f > /etc/server-panel-vnc/passwd
chmod 0600 /etc/server-panel-vnc/passwd
cat > /etc/server-panel-vnc/session.sh <<'SESSION'
#!/bin/sh
export DISPLAY=:1 HOME=/root XDG_SESSION_TYPE=x11
for i in 1 2 3 4 5 6 7 8 9 10; do [ -S /tmp/.X11-unix/X1 ] && break; sleep 1; done
command -v dbus-launch >/dev/null 2>&1 && DBUS="dbus-launch --exit-with-session" || DBUS=""
for desktop in startxfce4 mate-session startlxde gnome-session; do
  if command -v "$desktop" >/dev/null 2>&1; then exec $DBUS "$desktop"; fi
done
command -v twm >/dev/null 2>&1 && twm &
while true; do xterm -geometry 140x40+10+10 -fa Monospace -fs 11 || sleep 2; done
SESSION
chmod 0755 /etc/server-panel-vnc/session.sh
cat > /etc/systemd/system/server-panel-vnc.service <<UNIT
[Unit]
Description=Server Panel VNC display :1 (localhost only, reached through SSH)
After=network.target
[Service]
Type=simple
ExecStartPre=-/bin/rm -f /tmp/.X1-lock /tmp/.X11-unix/X1
ExecStart=$XVNC :1 -localhost -rfbport 5901 -rfbauth /etc/server-panel-vnc/passwd -SecurityTypes VncAuth -geometry 1920x1080 -depth 24 -desktop server-panel -AlwaysShared
Restart=always
RestartSec=3
[Install]
WantedBy=multi-user.target
UNIT
cat > /etc/systemd/system/server-panel-vnc-session.service <<'UNIT'
[Unit]
Description=Server Panel VNC desktop session on :1
After=server-panel-vnc.service
BindsTo=server-panel-vnc.service
[Service]
Type=simple
ExecStart=/etc/server-panel-vnc/session.sh
Restart=always
RestartSec=3
[Install]
WantedBy=server-panel-vnc.service
UNIT
systemctl daemon-reload
systemctl enable server-panel-vnc.service server-panel-vnc-session.service >/dev/null 2>&1
systemctl restart server-panel-vnc.service
sleep 2
systemctl restart server-panel-vnc-session.service
for i in 1 2 3 4 5 6 7 8 9 10; do
  if (ss -lnt 2>/dev/null || netstat -lnt) | awk '{print $4}' | grep -Eq '127.0.0.1:5901$|[:.]5901$'; then echo "VNC ready on 127.0.0.1:5901"; exit 0; fi
  sleep 1
done
echo "VNC did not start; see journalctl -u server-panel-vnc" >&2
exit 1`

// Provision installs the VNC server in the background.
func (s *Service) Provision(ctx context.Context, user hosts.User, hostID string, request remote.DirectProvisionRequest) error {
	if state, _ := s.ProvisionStatus(hostID); state == "running" {
		return errors.New("VNC installation is already running on this host")
	}
	if strings.ContainsAny(request.Password, "\n\r") {
		return remote.ErrProvisionPassword
	}
	kind := "light"
	if request.Desktop == "xfce" {
		kind = "xfce"
	}
	// Authorize and connect while the request is still in scope.
	client, err := s.connect(ctx, user, hostID)
	if err != nil {
		return err
	}
	s.setProvision(hostID, "running", "正在安装 VNC 服务（"+map[string]string{"light": "轻量终端会话", "xfce": "Xfce 桌面"}[kind]+"），通常需要 1–10 分钟")
	go func() {
		defer client.Close()
		runCtx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
		defer cancel()
		// The script is written to a file first so that stdin stays free
		// for the password.
		command := "f=$(mktemp) && cat > \"$f\" <<'SPVNC'\n" + provisionScript + "\nSPVNC\nsh \"$f\" " + kind + "; rc=$?; rm -f \"$f\"; exit $rc"
		output, runErr := client.RunInputWithTimeout(runCtx, command, []byte(request.Password+"\n"), 20*time.Minute)
		if runErr != nil {
			s.setProvision(hostID, "failed", "VNC 安装失败："+tail(output, 300))
			return
		}
		s.setProvision(hostID, "succeeded", tail(output, 200))
	}()
	return nil
}

func tail(value string, limit int) string {
	value = strings.TrimSpace(value)
	if len(value) <= limit {
		return value
	}
	return "…" + value[len(value)-limit:]
}
