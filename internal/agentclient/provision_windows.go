//go:build windows

package agentclient

import (
	"context"
	"errors"
	"net"
	"os/exec"
	"strings"
	"time"

	"golang.org/x/sys/windows/registry"
)

type ProvisionResult struct {
	State          string
	ManagedByPanel bool
}
type RemoteDesktopProvisioner struct{}

func (RemoteDesktopProvisioner) Provision(ctx context.Context) ProvisionResult {
	return ProvisionRemoteDesktop(ctx)
}

// ProvisionRemoteDesktop is intentionally side-effect free. Installing a
// desktop server or changing the host firewall requires an explicit,
// audited operation from the Panel; the Agent heartbeat must never trigger
// that work implicitly.
func ProvisionRemoteDesktop(context.Context) ProvisionResult {
	return ProvisionResult{State: "requires_confirmation"}
}

// ProvisionRemoteDesktopConfirmed is the privileged operation seam. Callers
// must perform the user permission/confirmation and audit checks before
// invoking it. Keeping the mutating implementation behind this explicit name
// prevents accidental use from bootstrap and reporting paths.
func ProvisionRemoteDesktopConfirmed(ctx context.Context) ProvisionResult {
	identity, err := Identity()
	if err != nil {
		return ProvisionResult{State: "failed"}
	}
	if !strings.Contains(strings.ToLower(identity.OS), "home") {
		return ProvisionResult{State: "ready"}
	}
	if localPort("127.0.0.1:5900") {
		if vncPolicyReady() {
			return ProvisionResult{State: "ready", ManagedByPanel: true}
		}
		if err := configureVNC(ctx); err != nil {
			return ProvisionResult{State: "failed", ManagedByPanel: true}
		}
		return ProvisionResult{State: "ready", ManagedByPanel: true}
	}
	if _, err := exec.LookPath("winget.exe"); err != nil {
		return ProvisionResult{State: "failed", ManagedByPanel: true}
	}
	installCtx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	if output, runErr := exec.CommandContext(installCtx, "winget.exe", "install", "--id", "GlavSoft.TightVNC", "--exact", "--source", "winget", "--silent", "--accept-source-agreements", "--accept-package-agreements").CombinedOutput(); runErr != nil {
		_ = output
		return ProvisionResult{State: "failed", ManagedByPanel: true}
	}
	if err := configureVNC(installCtx); err != nil || !localPort("127.0.0.1:5900") {
		return ProvisionResult{State: "failed", ManagedByPanel: true}
	}
	return ProvisionResult{State: "ready", ManagedByPanel: true}
}

func localPort(address string) bool {
	conn, err := net.DialTimeout("tcp", address, time.Second)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// vncPolicyReady makes repeated service reports idempotent. The Agent only
// skips provisioning after it has verified the managed loopback, authentication
// and password policy in the machine-wide TightVNC configuration.
func vncPolicyReady() bool {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\TightVNC\Server`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer key.Close()
	port, _, portErr := key.GetIntegerValue("RfbPort")
	loopback, _, loopbackErr := key.GetIntegerValue("LoopbackOnly")
	allowLoopback, _, allowLoopbackErr := key.GetIntegerValue("AllowLoopback")
	auth, _, authErr := key.GetIntegerValue("UseVncAuthentication")
	password, _, passwordErr := key.GetBinaryValue("Password")
	return portErr == nil && loopbackErr == nil && allowLoopbackErr == nil && authErr == nil && passwordErr == nil && vncPolicyValuesReady(int(port), int(loopback), int(allowLoopback), int(auth), len(password))
}

func vncPolicyValuesReady(port, loopback, allowLoopback, authentication, passwordLength int) bool {
	return port == 5900 && loopback == 1 && allowLoopback == 1 && authentication == 1 && passwordLength > 0
}

func configureVNC(ctx context.Context) error {
	// TightVNC's VncPassCrypt consumes DES key bits least-significant-bit
	// first. Standard .NET DES therefore needs the per-byte bit reversal of
	// VncPassCrypt::m_key (17 52 6b 06 23 4e 58 07).
	script := "$p='HKLM:\\SOFTWARE\\TightVNC\\Server'; if(!(Test-Path $p)){New-Item $p -Force|Out-Null}; $secret=$env:SERVER_PANEL_VNC_PASSWORD; if($secret){$key=[byte[]](0xe8,0x4a,0xd6,0x60,0xc4,0x72,0x1a,0xe0); $plain=[Text.Encoding]::ASCII.GetBytes($secret.PadRight(8,[char]0).Substring(0,8)); $des=[Security.Cryptography.DES]::Create(); $des.Mode='ECB'; $des.Padding='None'; $des.Key=$key; $encrypted=$des.CreateEncryptor().TransformFinalBlock($plain,0,8); New-ItemProperty $p Password -PropertyType Binary -Value $encrypted -Force|Out-Null}; New-ItemProperty $p LoopbackOnly -PropertyType DWord -Value 1 -Force|Out-Null; New-ItemProperty $p AllowLoopback -PropertyType DWord -Value 1 -Force|Out-Null; New-ItemProperty $p RfbPort -PropertyType DWord -Value 5900 -Force|Out-Null; New-ItemProperty $p UseVncAuthentication -PropertyType DWord -Value 1 -Force|Out-Null; if(!(Get-NetFirewallRule -DisplayName 'ServerPanel VNC public block' -ErrorAction SilentlyContinue)){New-NetFirewallRule -DisplayName 'ServerPanel VNC public block' -Direction Inbound -Action Block -Protocol TCP -LocalPort 5900 -Profile Any|Out-Null}; Restart-Service tvnserver -ErrorAction Stop"
	if output, err := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script).CombinedOutput(); err != nil {
		return errors.New(string(output))
	}
	return nil
}
