package remote

import (
	"errors"
	"net"
	"strconv"
	"strings"
)

// DesktopProvider is deliberately small: the Panel chooses a protocol and
// target, while the Agent owns the actual RDP/VNC byte stream.
type DesktopProvider interface {
	Protocol() DesktopProtocol
	Name() string
	ValidateTarget(string) error
}

type RDPProvider struct{}

func (RDPProvider) Protocol() DesktopProtocol          { return ProtocolRDP }
func (RDPProvider) Name() string                       { return "windows-rdp" }
func (RDPProvider) ValidateTarget(target string) error { return validateLoopbackTarget(target, 3389) }

type VNCProvider struct{}

func (VNCProvider) Protocol() DesktopProtocol { return ProtocolVNC }
func (VNCProvider) Name() string              { return "vnc" }
func (VNCProvider) ValidateTarget(target string) error {
	if err := validateLoopbackTarget(target, 5900); err != nil {
		return validateLoopbackTarget(target, 5901)
	}
	return nil
}

func validateLoopbackTarget(target string, allowedPort int) error {
	host, portText, err := net.SplitHostPort(strings.TrimSpace(target))
	if err != nil || (host != "127.0.0.1" && host != "localhost" && host != "::1") {
		return errors.New("desktop target must be loopback")
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port != allowedPort {
		return errors.New("desktop target port is not allowed")
	}
	return nil
}
