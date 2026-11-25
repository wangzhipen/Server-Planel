package api

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/logctx"
	"github.com/dapenginfo/server-panel-v4/internal/remote"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/ssh"
)

// SSH host-key states reported to the browser.
const (
	sshKeyTrusted     = "trusted"     // the presented key passes the panel's host-key check
	sshKeyUnknown     = "unknown"     // no trusted source knows it yet: an admin may confirm it
	sshKeyChanged     = "changed"     // differs from the trusted key: refused
	sshKeyUnreachable = "unreachable" // the SSH port did not answer
	sshKeyUnavailable = "unavailable" // the trusted-key store could not be read
)

// SSHHostKeys confirms Direct SSH host keys on first connect.
type SSHHostKeys struct {
	Store *remote.TrustedHostKeyStore
	// Check is the panel's full host-key callback (pinned sources, then the
	// configured known_hosts or fingerprints).
	Check ssh.HostKeyCallback
	// Scan reads the key a server presents; ScanHostKey when nil.
	Scan  func(ctx context.Context, address string, port int) (ssh.PublicKey, error)
	Audit func(ctx context.Context, actor hosts.User, action, target, outcome, message string)
}

func (h *HostHandler) SetSSHHostKeys(keys *SSHHostKeys) { h.sshKeys = keys }

func registerHostSSHKeyRoutes(group *gin.RouterGroup, handler *HostHandler) {
	group.GET(generated.GinPath("hosts.ssh-host-key"), handler.SSHHostKey)
	group.POST(generated.GinPath("hosts.ssh-host-key.trust"), handler.TrustSSHHostKey)
	group.DELETE(generated.GinPath("hosts.ssh-host-key.reset"), handler.ResetSSHHostKey)
}

func (k *SSHHostKeys) scan(ctx context.Context, address string, port int) (ssh.PublicKey, error) {
	if k.Scan != nil {
		return k.Scan(ctx, address, port)
	}
	return remote.ScanHostKey(ctx, address, port, 10*time.Second)
}

func (h *HostHandler) sshKeyHost(c *gin.Context) (hosts.User, hosts.Host, bool) {
	actor, ok := actorFromContext(c)
	if !ok {
		return hosts.User{}, hosts.Host{}, false
	}
	if h.sshKeys == nil || h.sshKeys.Store == nil || h.service == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "SSH host key confirmation is unavailable"})
		return hosts.User{}, hosts.Host{}, false
	}
	host, err := h.service.Get(c.Request.Context(), actor, c.Param("hostId"))
	if err != nil {
		if errors.Is(err, hosts.ErrDenied) {
			c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "host access denied"})
		} else {
			c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "host not found"})
		}
		return hosts.User{}, hosts.Host{}, false
	}
	return actor, host, true
}

func sshKeyView(keyType, fingerprint, by, at string) *generated.V8SSHHostKey {
	return &generated.V8SSHHostKey{KeyType: keyType, Fingerprint: fingerprint, TrustedBy: by, TrustedAt: at}
}

// sshKeyState scans the host and says whether its key would be accepted.
// It returns the presented key too, so Trust can store exactly what it
// checked.
func (h *HostHandler) sshKeyState(ctx context.Context, host hosts.Host) (gin.H, ssh.PublicKey) {
	state := gin.H{"success": true, "hostId": host.ID, "address": host.Address, "port": host.SSHPort, "status": sshKeyUnreachable, "source": "", "trusted": nil, "presented": nil}
	trusted, found, err := h.sshKeys.Store.Get(ctx, host.ID)
	if err != nil {
		logctx.Error(logctx.With(ctx, logctx.Fields{Host: host.ID}), "trusted host key read failed", "error", err)
		state["status"], state["error"] = sshKeyUnavailable, "trusted host keys could not be read"
		return state, nil
	}
	if found {
		state["trusted"] = sshKeyView(trusted.KeyType, trusted.Fingerprint, trusted.TrustedBy, trusted.TrustedAt)
	}
	presented, err := h.sshKeys.scan(ctx, host.Address, host.SSHPort)
	if err != nil {
		state["error"] = "the SSH port did not answer; check the address, port and firewall"
		return state, nil
	}
	fingerprint := ssh.FingerprintSHA256(presented)
	state["presented"] = sshKeyView(presented.Type(), fingerprint, "", "")
	if h.sshKeys.Check == nil {
		state["status"] = sshKeyUnknown
		return state, presented
	}
	hostname := net.JoinHostPort(host.Address, strconv.Itoa(host.SSHPort))
	checkErr := h.sshKeys.Check(hostname, &net.TCPAddr{}, presented)
	switch hostKeyErr, ok := remote.AsHostKeyError(checkErr); {
	case checkErr == nil:
		state["status"] = sshKeyTrusted
		// Keys pinned in the panel win over the server configuration, so a
		// matching panel key is the reason this one passed.
		if found && trusted.Fingerprint == fingerprint && trusted.Address == host.Address && trusted.Port == host.SSHPort {
			state["source"] = "panel"
		} else {
			state["source"] = "config"
		}
	case ok && hostKeyErr.Reason == remote.HostKeyChanged:
		state["status"] = sshKeyChanged
	case ok && hostKeyErr.Reason == remote.HostKeyLookup:
		state["status"], state["error"] = sshKeyUnavailable, "trusted host keys could not be read"
	default:
		state["status"] = sshKeyUnknown
	}
	return state, presented
}

// SSHHostKey shows the trusted key and the key the host presents now.
func (h *HostHandler) SSHHostKey(c *gin.Context) {
	_, host, ok := h.sshKeyHost(c)
	if !ok {
		return
	}
	state, _ := h.sshKeyState(c.Request.Context(), host)
	c.JSON(http.StatusOK, state)
}

// TrustSSHHostKey stores the key the host presents, but only when it is the
// one the admin saw: the fingerprint in the request must match a fresh scan.
func (h *HostHandler) TrustSSHHostKey(c *gin.Context) {
	actor, host, ok := h.sshKeyHost(c)
	if !ok {
		return
	}
	if actor.Role != "admin" && actor.Role != "member" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "host manage access required"})
		return
	}
	var input generated.V8HostSSHKeyTrust
	if err := c.ShouldBindJSON(&input); err != nil || !input.Confirm || strings.TrimSpace(input.Fingerprint) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "confirm the host key fingerprint to trust it"})
		return
	}
	ctx := c.Request.Context()
	presented, err := h.sshKeys.scan(ctx, host.Address, host.SSHPort)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": "the SSH port did not answer; check the address, port and firewall"})
		return
	}
	fingerprint := ssh.FingerprintSHA256(presented)
	if fingerprint != strings.TrimSpace(input.Fingerprint) {
		h.auditSSHKey(ctx, actor, "host.ssh_host_key.trust", host.ID, "failure", "presented key "+fingerprint+" does not match the confirmed "+strings.TrimSpace(input.Fingerprint))
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": "the host now presents a different key than the one you confirmed; check it again"})
		return
	}
	by := actor.ID
	if principal, ok := server.CurrentPrincipal(c); ok && principal.Username != "" {
		by = principal.Username
	}
	if _, err := h.sshKeys.Store.Trust(ctx, host.ID, host.Address, host.SSHPort, presented, by); err != nil {
		logctx.Error(logctx.With(ctx, logctx.Fields{Host: host.ID}), "trusting host key failed", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "the host key could not be saved"})
		return
	}
	h.auditSSHKey(ctx, actor, "host.ssh_host_key.trust", host.ID, "success", presented.Type()+" "+fingerprint)
	state, _ := h.sshKeyState(ctx, host)
	c.JSON(http.StatusOK, state)
}

// ResetSSHHostKey forgets the trusted key; the next connection asks again.
func (h *HostHandler) ResetSSHHostKey(c *gin.Context) {
	actor, host, ok := h.sshKeyHost(c)
	if !ok {
		return
	}
	if actor.Role != "admin" && actor.Role != "member" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "host manage access required"})
		return
	}
	ctx := c.Request.Context()
	previous, _, _ := h.sshKeys.Store.Get(ctx, host.ID)
	removed, err := h.sshKeys.Store.Reset(ctx, host.ID)
	if err != nil {
		logctx.Error(logctx.With(ctx, logctx.Fields{Host: host.ID}), "resetting host key failed", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "the trusted host key could not be removed"})
		return
	}
	if removed {
		h.auditSSHKey(ctx, actor, "host.ssh_host_key.reset", host.ID, "success", previous.KeyType+" "+previous.Fingerprint)
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *HostHandler) auditSSHKey(ctx context.Context, actor hosts.User, action, target, outcome, message string) {
	if h.sshKeys != nil && h.sshKeys.Audit != nil {
		h.sshKeys.Audit(ctx, actor, action, target, outcome, message)
	}
}

// hostKeyErrorBody describes a refused host key for API error responses.
func hostKeyErrorBody(err error) (string, gin.H) {
	hostKeyErr, ok := remote.AsHostKeyError(err)
	if !ok {
		return "SSH host key verification failed; verify the target fingerprint and trust it", nil
	}
	detail := gin.H{"status": sshKeyUnknown, "keyType": hostKeyErr.KeyType, "fingerprint": hostKeyErr.Fingerprint}
	switch hostKeyErr.Reason {
	case remote.HostKeyChanged:
		detail["status"] = sshKeyChanged
		return "SSH host key changed since it was trusted; the connection was refused", detail
	case remote.HostKeyLookup:
		detail["status"] = sshKeyUnavailable
		return "SSH host key verification failed; trusted host keys could not be read", detail
	}
	return "SSH host key is not trusted yet; an admin can check its fingerprint and trust it", detail
}
